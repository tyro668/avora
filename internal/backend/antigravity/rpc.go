package antigravity

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/cliruntime"
	"github.com/tyro668/avora/internal/backend/jsonrpc"
	"github.com/tyro668/avora/internal/i18n"
)

// Exactly one lease reads frames. Only session/cancel can write concurrently.
type server struct {
	proc    *cliruntime.Process
	cleanup func()
	input   io.WriteCloser
	writeMu sync.Mutex
	lines   *bufio.Scanner
	nextID  int
	images  bool
}

func (a *Adapter) start(ctx context.Context) (*server, error) {
	w, cleanup, err := a.prepareWorkspace()
	if err != nil {
		return nil, err
	}
	if err := writeInferenceAgent(w.Dir); err != nil {
		cleanup()
		return nil, err
	}
	cmd := w.command("acp", "--stdio", "--agent", agentName, "--sandbox", "--disable-telemetry")
	proc := cliruntime.Command(context.Background(), cmd)
	in, err := proc.Cmd.StdinPipe()
	if err != nil {
		cleanup()
		return nil, err
	}
	stdout, err := proc.Cmd.StdoutPipe()
	if err != nil {
		in.Close()
		cleanup()
		return nil, err
	}
	if err = proc.Start(); err != nil {
		in.Close()
		stdout.Close()
		cleanup()
		return nil, err
	}
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, 64<<10), cliruntime.MaxLine)
	s := &server{proc: proc, input: in, lines: lines, cleanup: cleanup}
	if err := s.initialize(ctx); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *server) close() {
	s.proc.Kill()
	_ = s.input.Close()
	_ = s.proc.Wait()
	s.cleanup()
}

func (s *server) initialize(ctx context.Context) error {
	var hello struct {
		ProtocolVersion   int
		AgentInfo         struct{ Name string }
		AgentCapabilities struct {
			PromptCapabilities  struct{ Image bool }
			SessionCapabilities struct{ Close *struct{} }
		}
	}
	err := s.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]string{"name": "avora", "version": "1.0.0"},
		"clientCapabilities": struct{}{},
	}, &hello, nil)
	if err != nil {
		return err
	}
	if hello.ProtocolVersion != 1 || hello.AgentInfo.Name != "Antigravity ACP Server" || hello.AgentCapabilities.SessionCapabilities.Close == nil {
		return backend.Failure("CAPABILITY_UNSUPPORTED")
	}
	s.images = hello.AgentCapabilities.PromptCapabilities.Image
	return nil
}

func (s *server) write(line []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.input.Write(line); err != nil {
		return io.ErrClosedPipe
	}
	return nil
}

func (s *server) interrupt(t *turn) {
	if t == nil {
		s.proc.Kill()
		return
	}
	// A stalled server may no longer be reading stdin, including a large
	// image request. Bound both the write and the cancellation response.
	time.AfterFunc(300*time.Millisecond, s.proc.Kill)
	line, err := jsonrpc.Notify("2.0", "session/cancel", map[string]string{"sessionId": t.id})
	if err == nil {
		_ = s.write(line)
	}
}

func (s *server) call(ctx context.Context, method string, params, result any, t *turn) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.nextID++
	limit := jsonrpc.MaxMessage
	if t != nil {
		limit += t.imageBytes
	}
	line, err := jsonrpc.RequestWithLimit("2.0", s.nextID, method, params, limit)
	if err != nil {
		return backend.Failure("PAYLOAD_TOO_LARGE")
	}
	stop := context.AfterFunc(ctx, func() { s.interrupt(t) })
	err = s.write(line)
	if err == nil {
		err = s.read(result, t)
	}
	stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

var peerRequestBlocked = i18n.Message{
	ZH: "Avora 已拒绝 Antigravity ACP 对本机权限或资源的请求。",
	EN: "Avora denied an Antigravity ACP request for local permissions or resources.",
}

func (s *server) read(result any, t *turn) error {
	for s.lines.Scan() {
		msg, err := jsonrpc.Parse(s.lines.Bytes())
		if err != nil || msg.Version != "2.0" {
			return backend.Failure("PROTOCOL_MISMATCH")
		}
		switch {
		case msg.IsRequest():
			line, _ := jsonrpc.Refuse("2.0", msg.ID, "POLICY_DENIED")
			_ = s.write(line)
			return backend.Failure("POLICY_DENIED: " + peerRequestBlocked.Text())
		case msg.IsNotification():
			if msg.Method != "session/update" || msg.Error != nil || msg.Result != nil {
				return backend.Failure("PROTOCOL_MISMATCH")
			}
			if err := t.update(msg.Params); err != nil {
				return err
			}
		default:
			id, ok := msg.IntID()
			if !ok || id != s.nextID || (msg.Error != nil && msg.Result != nil) {
				return backend.Failure("PROTOCOL_MISMATCH")
			}
			if msg.Error != nil {
				return rpcFailure(msg.Error)
			}
			if len(msg.Result) == 0 || msg.Result[0] != '{' || json.Unmarshal(msg.Result, result) != nil {
				return backend.Failure("PROTOCOL_MISMATCH")
			}
			return nil
		}
	}
	if s.lines.Err() != nil {
		return backend.Failure("PROTOCOL_MISMATCH")
	}
	return io.ErrUnexpectedEOF
}

func rpcFailure(e *jsonrpc.Error) error {
	switch e.Code {
	case -32000:
		return backend.Failure("AUTH_REQUIRED")
	case -32601:
		return backend.Failure("CAPABILITY_UNSUPPORTED")
	}
	// Provider messages may contain prompts, account names and private paths.
	code, _, _ := strings.Cut(backend.CLIFailure("Antigravity", e.Message).Error(), ":")
	return backend.Failure(code)
}
