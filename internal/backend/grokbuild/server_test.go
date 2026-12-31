package grokbuild

import (
	"encoding/json"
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
	if len(os.Args) > 1 && os.Args[1] == "--no-auto-update" {
		fakeACP(os.Args[1:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeACP(args []string) {
	home, _ := os.UserHomeDir()
	dir, _ := os.Getwd()
	profile := os.Getenv("GROK_HOME")
	authOnly := slices.Equal(args, []string{"--no-auto-update", "agent", "stdio"})
	if (!authOnly && !slices.Equal(args, []string{"--no-auto-update", "--sandbox", "read-only", "agent", "stdio"})) || profile == filepath.Join(home, ".grok") || !filepath.IsAbs(profile) {
		os.Exit(42)
	}
	config, err := os.ReadFile(filepath.Join(profile, "config.toml"))
	agentPath := filepath.Join(profile, "agent.md")
	path, _ := json.Marshal(agentPath)
	if err != nil || !strings.Contains(string(config), "definition = "+string(path)) {
		os.Exit(43)
	}
	data, err := os.ReadFile(agentPath)
	if err != nil || !strings.HasPrefix(string(data), inferenceAgent) {
		os.Exit(44)
	}
	mode := filepath.Base(os.Getenv("GROK_AUTH_PATH"))
	var authenticated bool
	var effort string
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
			ProtocolVersion                           int
			ClientCapabilities                        map[string]any
			SessionID, Cwd, ConfigID, Value, MethodID string
			Meta                                      struct {
				Verbatim, Headless bool
				OutputSchema       json.RawMessage
			} `json:"_meta"`
			MCPServers []any
			Prompt     []acp.Block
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
			if mode == "signedout" {
				result(json.RawMessage(`{"protocolVersion":1,"_meta":{"grokShell":false},"agentCapabilities":{"sessionCapabilities":{"close":{}}}}`))
				continue
			}
			result(json.RawMessage(`{"protocolVersion":1,"_meta":{"grokShell":false,"defaultAuthMethodId":"cached_token"},"agentCapabilities":{"promptCapabilities":{"image":true},"sessionCapabilities":{"close":{}}}}`))
		case "authenticate":
			if p.MethodID != "cached_token" || !p.Meta.Headless {
				return
			}
			if mode == "expired" {
				fail(-32000, "login")
				return
			}
			authenticated = true
			result(struct{}{})
		case "session/new":
			if authOnly {
				os.Exit(60)
			}
			if !authenticated || p.MCPServers == nil || len(p.MCPServers) != 0 || p.Cwd == dir || !filepath.IsAbs(p.Cwd) || p.Cwd == cwd {
				return
			}
			seq++
			current, cwd, model, effort = fmt.Sprint(seq), p.Cwd, "second", "default"
			fmt.Println(`{"jsonrpc":"2.0","method":"_x.ai/session/setup","params":{}}`)
			result(map[string]any{"sessionId": current, "models": json.RawMessage(`{"currentModelId":"second","availableModels":[{"modelId":"m","_meta":{"supportsReasoningEffort":true,"reasoningEffort":"high","reasoningEfforts":[{"value":"low"},{"value":"medium"},{"value":"high","default":true},{"value":"xhigh"}]}},{"modelId":"second","_meta":{"supportsReasoningEffort":false}}]}`)})
			x := wire{session: current}
			switch mode {
			case "exposed":
				x.Exposed(os.Stdout)
			case "missing":
				x.inventory(os.Stdout, nil)
			case "silent":
			default:
				x.inventory(os.Stdout, []string{})
			}
		case "session/set_config_option":
			if mode == "ignored" {
				result(struct{}{})
				continue
			}
			switch p.ConfigID {
			case "model":
				model = p.Value
			case "reasoning_effort":
				effort = p.Value
			default:
				return
			}
			result(map[string]any{"configOptions": []configOption{{ID: p.ConfigID, CurrentValue: p.Value}}})
		case "session/close":
			previous, current = current, ""
			result(struct{}{})
			if exitOnClose {
				return
			}
		case "session/prompt":
			if mode != "auth.json" {
				_ = os.WriteFile(filepath.Join(home, "unexpected"), nil, 0600)
				return
			}
			if current == "" || !p.Meta.Verbatim || model != "m" || len(p.Prompt) == 0 || p.Prompt[0].Type != "text" {
				return
			}
			prompt := p.Prompt[0].Text
			x := wire{session: current, id: req.ID}
			if d, ok := clitest.Find(prompt); ok {
				os.Exit(clitest.Play(d, os.Stdout, x))
			}
			if strings.Contains(prompt, "expect-max-out=") && (!strings.Contains(string(config), `[model."m"]`+"\nmax_completion_tokens = 3000") || !strings.Contains(string(config), `[model."second"]`+"\nmax_completion_tokens = 3000")) {
				return
			}
			if _, want, ok := strings.Cut(prompt, "expect-effort="); ok && effort != strings.TrimSpace(want) {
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
				playClientTools(x, []byte(prompt), string(p.Meta.OutputSchema))
			default:
				if p.Meta.OutputSchema != nil {
					return
				}
				x.Text(os.Stdout, "hello ")
				x.Text(os.Stdout, "world")
				x.End(os.Stdout, "end_turn", 6, 4)
			}
		default:
			return
		}
	}
}
