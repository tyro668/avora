package antigravity

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tyro668/avora/internal/backend/acp"
	"github.com/tyro668/avora/internal/backend/clitest"
	"github.com/tyro668/avora/internal/backend/jsonrpc"
)

func TestMain(m *testing.M) {
	clitest.RunGrandchild()
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "--gemini_dir=") {
		fakeACP(os.Args[1:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func hasPrivateAgent(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, ".agents", "agents", agentName+".md"))
	return err == nil && (string(data) == agentHeader+agentInstructions.EN+"\n" || string(data) == agentHeader+agentInstructions.ZH+"\n")
}

func fakeACP(args []string) {
	home, _ := os.UserHomeDir()
	profile := strings.TrimPrefix(args[0], "--gemini_dir=")
	if !filepath.IsAbs(profile) || profile == filepath.Join(home, ".gemini") ||
		!slices.Equal(args[1:], []string{"acp", "--stdio", "--agent", agentName, "--sandbox", "--disable-telemetry"}) {
		os.Exit(41)
	}
	if _, err := os.Stat(filepath.Join(profile, "config", "mcp_config.json")); !errors.Is(err, os.ErrNotExist) {
		os.Exit(42)
	}
	tmp, _ := filepath.EvalSymlinks(os.TempDir())
	dir, _ := os.Getwd()
	real, _ := filepath.EvalSymlinks(dir)
	if !hasPrivateAgent(dir) || !strings.HasPrefix(tmp, real+string(os.PathSeparator)) {
		os.Exit(43)
	}
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	var seq int
	var current, previous, model, cwd string
	var exitOnClose bool
	for {
		var req jsonrpc.Message
		if in.Decode(&req) != nil || req.Version != "2.0" {
			return
		}
		var p struct {
			ProtocolVersion         int
			ClientCapabilities      map[string]any
			SessionID, Cwd, ModelID string
			MCPServers              []any
			Prompt                  []acp.Block
		}
		if json.Unmarshal(req.Params, &p) != nil {
			return
		}
		if p.SessionID != current {
			return
		}
		result := func(v any) { _ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": v}) }
		fail := func(code int, msg string) {
			_ = out.Encode(jsonrpc.Message{Version: "2.0", ID: req.ID, Error: &jsonrpc.Error{Code: code, Message: msg + " fixture-private-detail"}})
		}
		switch req.Method {
		case "initialize":
			if p.ProtocolVersion != 1 || p.ClientCapabilities == nil || len(p.ClientCapabilities) != 0 {
				return
			}
			result(json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server"},"agentCapabilities":{"promptCapabilities":{"image":true},"sessionCapabilities":{"close":{}}}}`))
		case "session/new":
			if _, err := os.Stat(filepath.Join(home, "fixture-agy-login")); err != nil {
				fail(-32000, "login")
				return
			}
			if p.MCPServers == nil || len(p.MCPServers) != 0 || p.Cwd == dir || !filepath.IsAbs(p.Cwd) || !hasPrivateAgent(p.Cwd) {
				return
			}
			seq++
			current, cwd, model = fmt.Sprint(seq), p.Cwd, "m"
			result(map[string]any{"sessionId": current, "models": map[string]any{"currentModelId": model, "availableModels": []acpModel{
				{"m", "Model"}, {"second", "Second Model"}, {"flash-high", "Flash (High)"}, {"flash-medium", "Flash (Medium)"}, {"flash-low", "Flash (Low)"},
			}}})
		case "session/set_model":
			model = p.ModelID
			result(struct{}{})
		case "session/close":
			previous, current = current, ""
			result(struct{}{})
			if exitOnClose {
				return
			}
		case "session/prompt":
			if current == "" || len(p.Prompt) == 0 || p.Prompt[0].Type != "text" {
				return
			}
			prompt := p.Prompt[0].Text
			x := wire{session: current, id: req.ID}
			if d, ok := clitest.Find(prompt); ok {
				os.Exit(clitest.Play(d, os.Stdout, x))
			}
			if _, want, ok := strings.Cut(prompt, "expect-model="); ok && model != strings.TrimSpace(want) {
				return
			}
			if previous != "" {
				wire{session: previous}.Text(os.Stdout, "late message")
			}
			switch {
			case strings.Contains(prompt, "rate-limited"):
				fail(-32603, "429 Too Many Requests")
			case strings.Contains(prompt, "quota"):
				fail(-32603, "RESOURCE_EXHAUSTED")
			case strings.Contains(prompt, "refuse-permission"):
				fmt.Println(`{"jsonrpc":"2.0","id":"req","method":"session/request_permission","params":{}}`)
			case strings.Contains(prompt, "wrong-id"):
				resultID := wire{session: current, id: json.RawMessage("999")}
				resultID.End(os.Stdout, "end_turn", 1, 1)
			case strings.Contains(prompt, "cancel-me"):
				x.Text(os.Stdout, "started")
				var cancel jsonrpc.Message
				if in.Decode(&cancel) == nil && cancel.Method == "session/cancel" && cancel.IsNotification() && json.Unmarshal(cancel.Params, &p) == nil && p.SessionID == current {
					_ = os.WriteFile(filepath.Join(home, "cancelled"), []byte(current), 0600)
					x.End(os.Stdout, "cancelled", 0, 0)
				}
				return
			case strings.Contains(prompt, "inspect-session"):
				exitOnClose = strings.Contains(prompt, "exit-after-close")
				x.update(os.Stdout, "usage_update", "")
				x.update(os.Stdout, "agent_thought_chunk", "preview")
				x.Text(os.Stdout, fmt.Sprintf("%d|%s|%s", os.Getpid(), current, cwd))
				x.End(os.Stdout, "end_turn", 3, 4)
			case strings.Contains(prompt, "check-image"):
				if len(p.Prompt) != 2 || !strings.Contains(prompt, "[Image 1]") || p.Prompt[1].Type != "image" || p.Prompt[1].MIME != "image/png" || p.Prompt[1].Data == "" {
					return
				}
				x.Text(os.Stdout, "image")
				x.End(os.Stdout, "end_turn", 1, 2)
			case strings.Contains(prompt, `"client_tools"`):
				if !fakeStructured(x, prompt) {
					return
				}
			default:
				x.Text(os.Stdout, "hello")
				x.Text(os.Stdout, " world")
				x.End(os.Stdout, "end_turn", 3, 4)
			}
		default:
			return
		}
	}
}

// agy 1.6.6 reports finish as a tool call before sending its actual answer.
func emitFinish(x wire) {
	for _, step := range []struct{ event, status string }{
		{"tool_call", "in_progress"}, {"tool_call_update", "completed"},
	} {
		update := map[string]any{
			"sessionUpdate": step.event, "toolCallId": "call_finish", "status": step.status,
			"name": "finish", "kind": "other", "title": "Run finish", "args": struct{}{}, "rawInput": struct{}{},
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"jsonrpc": "2.0", "method": "session/update",
			"params": map[string]any{"sessionId": x.session, "update": update},
		})
	}
}

func fakeStructured(x wire, prompt string) bool {
	if !strings.Contains(prompt, `"output_schema"`) || !strings.Contains(prompt, "read_sheet") {
		return false
	}
	reply := `{"text":"Reading the sheet.","tool_calls":[{"name":"read_sheet","arguments":{"sheet":"Payroll"}}]}`
	stop := "end_turn"
	switch {
	case strings.Contains(prompt, "finish-svg"):
		emitFinish(x)
		reply = `{"text":"<svg><circle r='8'/></svg>","tool_calls":[]}`
	case strings.Contains(prompt, "Payroll total 821"):
		if !strings.Contains(prompt, `"tool_call_id":"call_`) {
			return false
		}
		reply = `{"text":"Payroll total 821","tool_calls":[]}`
	case strings.Contains(prompt, "extra-field"):
		reply = `{"text":"bad","tool_calls":[],"extra":true}`
	case strings.Contains(prompt, "missing-structured"):
		reply = "text"
	case strings.Contains(prompt, "wrong-session"):
		wire{session: "other"}.Text(os.Stdout, reply)
		reply = ""
	case strings.Contains(prompt, "cancelled"):
		stop = "cancelled"
	case strings.Contains(prompt, "partial"):
		reply = reply[:16]
	case strings.Contains(prompt, "missing-terminal"):
		x.Text(os.Stdout, reply)
		emitFinish(x)
		return false
	}
	x.Text(os.Stdout, reply[:len(reply)/2])
	x.Text(os.Stdout, reply[len(reply)/2:])
	x.End(os.Stdout, stop, 11, 5)
	return true
}
