// Package acp implements the single-tenant ACP stdio client shared by local agents.
package acp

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
type Server struct {
	proc    *cliruntime.Process
	cleanup func()
	input   io.WriteCloser
	writeMu sync.Mutex
	lines   *bufio.Scanner
	nextID  int
	Images  bool
	Notify  Notify
}

type Notify func(method string, params json.RawMessage) error

type Hello struct {
	ProtocolVersion   int
	AgentInfo         struct{ Name string }
	AgentCapabilities struct {
		PromptCapabilities  struct{ Image bool }
		SessionCapabilities struct{ Close *struct{} }
	}
	Meta json.RawMessage `json:"_meta"`
}

func Start(ctx context.Context, cmd cliruntime.Options, cleanup func(), valid func(Hello) bool) (*Server, error) {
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
	s := &Server{proc: proc, input: in, lines: lines, cleanup: cleanup}
	if err := s.initialize(ctx, valid); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Server) Process() *cliruntime.Process { return s.proc }

func (s *Server) Close() {
	s.proc.Kill()
	_ = s.input.Close()
	_ = s.proc.Wait()
	s.cleanup()
}

func (s *Server) initialize(ctx context.Context, valid func(Hello) bool) error {
	var hello Hello
	err := s.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]string{"name": "avora", "version": "1.0.0"},
		"clientCapabilities": struct{}{},
	}, &hello, "", 0)
	if err != nil {
		return err
	}
	if hello.ProtocolVersion != 1 || !valid(hello) || hello.AgentCapabilities.SessionCapabilities.Close == nil {
		return backend.Failure("CAPABILITY_UNSUPPORTED")
	}
	s.Images = hello.AgentCapabilities.PromptCapabilities.Image
	return nil
}

func (s *Server) write(line []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.input.Write(line); err != nil {
		return io.ErrClosedPipe
	}
	return nil
}

func (s *Server) interrupt(sessionID string) {
	if sessionID == "" {
		s.proc.Kill()
		return
	}
	// A stalled server may no longer be reading stdin, including a large
	// image request. Bound both the write and the cancellation response.
	time.AfterFunc(300*time.Millisecond, s.proc.Kill)
	line, err := jsonrpc.Notify("2.0", "session/cancel", map[string]string{"sessionId": sessionID})
	if err == nil {
		_ = s.write(line)
	}
}

func (s *Server) Call(ctx context.Context, method string, params, result any) error {
	return s.call(ctx, method, params, result, "", 0)
}

func (s *Server) Prompt(ctx context.Context, id string, blocks []Block, imageBytes int, meta map[string]any, result any) error {
	params := map[string]any{"sessionId": id, "prompt": blocks}
	if meta != nil {
		params["_meta"] = meta
	}
	return s.call(ctx, "session/prompt", params, result, id, imageBytes)
}

func (s *Server) call(ctx context.Context, method string, params, result any, sessionID string, imageBytes int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.nextID++
	limit := jsonrpc.MaxMessage + imageBytes
	line, err := jsonrpc.RequestWithLimit("2.0", s.nextID, method, params, limit)
	if err != nil {
		return backend.Failure("PAYLOAD_TOO_LARGE")
	}
	stop := context.AfterFunc(ctx, func() { s.interrupt(sessionID) })
	err = s.write(line)
	if err == nil {
		err = s.read(result, nil)
	}
	stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

var PeerRequestBlocked = i18n.Message{
	ZH: "Avora 已拒绝 ACP 对本机权限或资源的请求。",
	EN: "Avora denied an ACP request for local permissions or resources.",
}

// Await consumes notifications between request/response pairs. In particular,
// Grok sends its tool inventory asynchronously after session/new.
func (s *Server) Await(ctx context.Context, ready func() bool) error {
	if ready() {
		return nil
	}
	stop := context.AfterFunc(ctx, s.proc.Kill)
	err := s.read(nil, ready)
	stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (s *Server) read(result any, ready func() bool) error {
	for s.lines.Scan() {
		msg, err := jsonrpc.Parse(s.lines.Bytes())
		if err != nil || msg.Version != "2.0" {
			return backend.Failure("PROTOCOL_MISMATCH")
		}
		switch {
		case msg.IsRequest():
			line, _ := jsonrpc.Refuse("2.0", msg.ID, "POLICY_DENIED")
			_ = s.write(line)
			return backend.Failure("POLICY_DENIED: " + PeerRequestBlocked.Text())
		case msg.IsNotification():
			if s.Notify == nil || msg.Error != nil || msg.Result != nil {
				return backend.Failure("PROTOCOL_MISMATCH")
			}
			if err := s.Notify(msg.Method, msg.Params); err != nil {
				return err
			}
			if ready != nil && ready() {
				return nil
			}
		default:
			id, ok := msg.IntID()
			if result == nil || !ok || id != s.nextID || (msg.Error != nil && msg.Result != nil) {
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
	return ProviderFailure(e.Message)
}

// ProviderFailure drops provider details that may contain prompts, account names or private paths.
func ProviderFailure(message string) error {
	code, _, _ := strings.Cut(backend.CLIFailure("ACP", message).Error(), ":")
	return backend.Failure(code)
}
