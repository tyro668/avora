// Package control is the local-only control channel of `avora
// serve`: newline-delimited JSON requests, each one a native API action
// (the same payload as AVORA_Call), answered with the native reply envelope.
//
// The channel is a unix socket (mode 0600) in the data directory on Linux
// and macOS, and a named pipe that only the current user may open on
// Windows. Nothing listens on TCP.
package control

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// MaxRequest bounds one request line.
const MaxRequest = 1 << 20
const maxReply = 16 << 20
const operationTimeout = 2 * time.Minute

// Handler answers one request (raw JSON) with a reply (raw JSON).
type Handler func(req string) string

// refused lists actions the channel never forwards, with the reason.
var refused = map[string]string{
	"prepare_update":     "update_local_only",
	"update_readiness":   "update_local_only",
	"cancel_update":      "update_local_only",
	"commit_update_stop": "update_local_only",
	"stop":               `stopping the kernel over the control channel is not supported; stop "avora serve" itself (Ctrl-C, SIGTERM or the service manager)`,
}

func reply(err error) string {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
	return string(b)
}

// Serve accepts connections on l until ctx ends. Each connection may send
// several requests; they are handled one at a time in order.
func Serve(ctx context.Context, l net.Listener, h Handler) error {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	slots := make(chan struct{}, 64)
	var wg sync.WaitGroup
	defer func() { stop(); cancel(); wg.Wait() }()
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = c.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer func() { <-slots }()
			defer wg.Done()
			serveConn(ctx, c, h)
		}()
	}
}

func serveConn(ctx context.Context, c net.Conn, h Handler) {
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 64<<10), MaxRequest)
	for {
		if c.SetReadDeadline(time.Now().Add(operationTimeout)) != nil || !sc.Scan() {
			break
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		out := handle(line, h)
		if len(out) >= maxReply {
			out = reply(errors.New("response too large; request a smaller page"))
		}
		if c.SetWriteDeadline(time.Now().Add(operationTimeout)) != nil {
			return
		}
		if _, err := io.WriteString(c, out+"\n"); err != nil {
			return
		}
	}
	if errors.Is(sc.Err(), bufio.ErrTooLong) {
		if c.SetWriteDeadline(time.Now().Add(operationTimeout)) == nil {
			_, _ = io.WriteString(c, reply(fmt.Errorf("request larger than %d bytes", MaxRequest))+"\n")
		}
	}
}

func handle(line string, h Handler) string {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		return reply(fmt.Errorf("invalid request: %w", err))
	}
	if req.Action == "" {
		return reply(errors.New("action required"))
	}
	if why, ok := refused[req.Action]; ok {
		return reply(errors.New(why))
	}
	return h(line)
}

// Client sends requests to a running serve.
type Client struct {
	c  net.Conn
	rd *bufio.Reader
}

// ErrNotRunning means nothing listens on the data directory's channel.
var ErrNotRunning = errors.New(`"avora serve" is not running for this data directory`)

// Connect opens the control channel of the serve that owns dataDir.
func Connect(dataDir string) (*Client, error) {
	c, err := dial(dataDir, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("%w (%s): %v", ErrNotRunning, Address(dataDir), err)
	}
	return &Client{c: c, rd: bufio.NewReaderSize(c, 64<<10)}, nil
}

// Do sends one request and returns the raw reply.
func (cl *Client) Do(req any) (json.RawMessage, error) {
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(b) >= MaxRequest {
		return nil, errors.New("request too large")
	}
	if err := cl.c.SetDeadline(time.Now().Add(operationTimeout)); err != nil {
		return nil, err
	}
	if _, err := cl.c.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	var line []byte
	for {
		part, readErr := cl.rd.ReadSlice('\n')
		if len(line)+len(part) > maxReply {
			_ = cl.Close()
			return nil, errors.New("control reply too large")
		}
		line = append(line, part...)
		if readErr == bufio.ErrBufferFull {
			continue
		}
		err = readErr
		break
	}
	if err != nil {
		return nil, fmt.Errorf("control channel: %w", err)
	}
	return json.RawMessage(line), nil
}

// Close closes the connection.
func (cl *Client) Close() error { return cl.c.Close() }
