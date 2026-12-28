package cliruntime

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Options only contains a structured argv, never a shell command string.
type Options struct {
	Executable, Dir string
	Args, Env       []string
}

// Lines drains stdout with bounded framing. The callback may write a prompt
// after a handshake; returning an error terminates and reaps the whole process.
func Lines(ctx context.Context, o Options, consume func([]byte, io.WriteCloser) error) error {
	return Exchange(ctx, o, nil, consume)
}

// MaxLine bounds one protocol line from a CLI.
const MaxLine = 1 << 20

// Exchange sends an initial protocol request before consuming stdout. It retains
// Lines' cancellation, bounded framing, and process-tree cleanup guarantees.
func Exchange(ctx context.Context, o Options, initial []byte, consume func([]byte, io.WriteCloser) error) error {
	p := Command(ctx, o)
	in, err := p.Cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := p.Cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err = p.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	defer in.Close()
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 64<<10), MaxLine)
	var readErr error
	if len(initial) > 0 {
		_, readErr = in.Write(initial)
	}
	for readErr == nil && scan.Scan() {
		if readErr = consume(scan.Bytes(), in); readErr != nil {
			break
		}
	}
	if readErr == nil {
		readErr = scan.Err()
	}
	if readErr != nil {
		p.Kill()
	}
	_ = in.Close()
	waitErr := p.Finish()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if readErr != nil {
		return readErr
	}
	return waitErr
}

type boundedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.limit {
		return 0, errors.New("CLI output limit exceeded")
	}
	return b.buf.Write(p)
}

func Output(ctx context.Context, o Options) ([]byte, error) {
	return runOutput(ctx, o, &boundedBuffer{limit: MaxLine}, io.Discard)
}

// OutputWithDiagnostics keeps model listings on stdout separate from CLI
// progress on stderr. Use the diagnostic tail only to classify known errors.
func OutputWithDiagnostics(ctx context.Context, o Options) ([]byte, string, error) {
	var diagnostics diagnosticTail
	out, err := runOutput(ctx, o, &boundedBuffer{limit: MaxLine}, &diagnostics)
	if err != nil {
		return out, diagnostics.buf.String(), err
	}
	return out, "", nil
}

type diagnosticTail struct{ buf bytes.Buffer }

func (d *diagnosticTail) Write(p []byte) (int, error) {
	const limit = 8192
	n := len(p)
	p = p[max(0, n-limit):]
	d.buf.Next(max(0, d.buf.Len()+len(p)-limit))
	d.buf.Write(p)
	return n, nil
}

func runOutput(ctx context.Context, o Options, stdout *boundedBuffer, stderr io.Writer) ([]byte, error) {
	p := Command(ctx, o)
	p.Cmd.Stdout = stdout
	p.Cmd.Stderr = stderr
	err := p.Start()
	if err == nil {
		err = p.Wait()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return stdout.buf.Bytes(), err
}
func Environment(extra ...string) []string {
	return EnvironmentFor(runtime.GOOS, os.Environ(), extra...)
}
func SetEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, v := range env {
		k, _, _ := strings.Cut(v, "=")
		if !strings.EqualFold(k, key) {
			out = append(out, v)
		}
	}
	return append(out, key+"="+value)
}

// Workspace creates a private, empty repository so CLI discovery stops here.
// No user repository, instruction file, hooks, or git executable is involved.
func Workspace(prefix string) (string, error) {
	dir, err := os.MkdirTemp("", "avora-"+prefix+"-*")
	if err != nil {
		return "", err
	}
	for _, rel := range []string{".git/objects", ".git/refs/heads"} {
		if err = os.MkdirAll(filepath.Join(dir, rel), 0700); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
	}
	if err = os.WriteFile(filepath.Join(dir, ".git/HEAD"), []byte("ref: refs/heads/avora\n"), 0600); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

var flagCache sync.Map // executable path + size + mtime + base args -> help text

// CheckFlags verifies that the CLI's --help lists every flag. The help text is
// cached per executable path, size and modification time, so an upgraded CLI
// is checked again.
func CheckFlags(ctx context.Context, o Options, flags ...string) error {
	key := ""
	if info, err := os.Stat(o.Executable); err == nil {
		key = fmt.Sprintf("%s\x00%d\x00%d\x00%s", o.Executable, info.Size(), info.ModTime().UnixNano(), strings.Join(o.Args, "\x00"))
	}
	var help string
	if cached, ok := flagCache.Load(key); ok && key != "" {
		help = cached.(string)
	} else {
		text, err := helpText(ctx, o)
		if err != nil {
			return err
		}
		help = text
		if key != "" {
			flagCache.Store(key, help)
		}
	}
	for _, flag := range flags {
		if !strings.Contains(help, flag) {
			return fmt.Errorf("CLI version does not support required %s option", flag)
		}
	}
	return nil
}

func helpText(ctx context.Context, o Options) (string, error) {
	o.Args = append(append([]string(nil), o.Args...), "--help")
	// Go-based CLIs commonly print --help to stderr. Only capture it for
	// capability discovery, before a prompt or credential is supplied.
	help := &boundedBuffer{limit: MaxLine}
	data, err := runOutput(ctx, o, help, help)
	if err != nil {
		return "", fmt.Errorf("CLI capability check failed: %w", err)
	}
	return string(data), nil
}
