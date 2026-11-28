package antigravity

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/backend/clitest"
	"github.com/tyro668/avora/internal/lmbp"
)

func TestMain(m *testing.M) {
	clitest.RunGrandchild()
	if len(os.Args) > 1 && (strings.HasPrefix(os.Args[1], "--gemini_dir=") || os.Args[1] == "--help" || os.Args[1] == "models" || os.Args[1] == "--agent") {
		fakeCLI(os.Args[1:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func fakeCLI(args []string) {
	if args[0] == "--help" {
		help := "--agent --disable-slash-commands --sandbox --input-format --output-format"
		if !strings.HasPrefix(filepath.Base(os.Args[0]), "without-schema-") {
			help += " --json-schema"
		}
		fmt.Fprintln(os.Stderr, help)
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		os.Exit(61)
	}
	profile, ok := strings.CutPrefix(args[0], "--gemini_dir=")
	if !ok || !filepath.IsAbs(profile) || profile == filepath.Join(home, ".gemini") || len(args) < 2 {
		fmt.Fprintln(os.Stderr, "expected isolated --gemini_dir before the command")
		os.Exit(62)
	}
	if _, err := os.Stat(filepath.Join(profile, "config", "mcp_config.json")); !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "personal MCP configuration visible to child")
		os.Exit(62)
	}
	if _, err := os.Stat(filepath.Join(home, "fixture-agy-login")); err != nil {
		fmt.Fprintln(os.Stderr, "Error: Please sign in to view available models. fixture-private-detail")
		os.Exit(1)
	}
	args = args[1:]
	if args[0] == "models" {
		fmt.Fprintln(os.Stderr, "progress\tThis is not a model")
		fmt.Println("m\tModel\nsecond\tSecond Model\nflash-high\tFlash (High)\nflash-medium\tFlash (Medium)\nflash-low\tFlash (Low)")
		return
	}
	has := func(s string) bool {
		for _, a := range args {
			if a == s {
				return true
			}
		}
		return false
	}
	value := func(s string) string {
		for i, a := range args {
			if a == s && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	dir, _ := os.Getwd()
	data, err := os.ReadFile(filepath.Join(dir, ".agents", "agents", agentName+".md"))
	if err != nil || string(data) != agentDefinition {
		os.Exit(41)
	}
	tmp, _ := filepath.EvalSymlinks(os.TempDir())
	real, _ := filepath.EvalSymlinks(dir)
	if !has("--sandbox") || !strings.HasPrefix(tmp, real+string(os.PathSeparator)) {
		os.Exit(47)
	}
	model := value("--model")
	out := json.NewEncoder(os.Stdout)
	if name, ok := strings.CutPrefix(model, "sample-"); ok {
		data, err := samples.ReadFile("testdata/" + name + ".jsonl")
		if err != nil {
			os.Exit(48)
		}
		cwd, _ := json.Marshal(dir)
		first, rest, _ := strings.Cut(strings.Replace(string(data), `"/home/user/project"`, string(cwd), 1), "\n")
		fmt.Println(first)
		if !bufio.NewScanner(os.Stdin).Scan() {
			os.Exit(42)
		}
		fmt.Print(rest)
		return
	}
	switch model {
	case "early-step":
		fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"session","step_type":"agent_response","text_delta":"leaked"}}`)
		return
	case "wrong-agent":
		out.Encode(map[string]any{"event": "init", "conversation_id": "session", "init": map[string]any{"agent": "default", "cwd": dir}})
		return
	}
	out.Encode(map[string]any{"event": "init", "conversation_id": "session", "init": map[string]any{"agent": agentName, "cwd": dir, "tools": []string{"run_command", "finish"}}})
	sc := bufio.NewScanner(os.Stdin)
	if !sc.Scan() {
		os.Exit(42)
	}
	var input struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(sc.Bytes(), &input) == nil {
		if d, ok := clitest.Find(input.Message.Content); ok {
			os.Exit(clitest.Play(d, os.Stdout, &wire{}))
		}
	}
	if input.Event != "user" {
		os.Exit(43)
	}
	if sc.Scan() {
		os.Exit(44)
	} // EOF is required after exactly one request
	if value("--effort") != "" {
		os.Exit(45)
	} // pinned variants need no override
	if schemaPath := value("--json-schema"); schemaPath != "" {
		playStructuredTurn(input.Message.Content, schemaPath, model)
		return
	}
	if !strings.HasPrefix(input.Message.Content, "[user]\nhello") {
		os.Exit(43)
	}
	if _, expected, ok := strings.Cut(input.Message.Content, "expect-model="); ok {
		if model != strings.Fields(expected)[0] {
			os.Exit(46)
		}
	}
	if model == "rate-limited" || model == "quota" {
		msg := map[string]string{"rate-limited": "429 Too Many Requests: rate limit reached", "quota": "RESOURCE_EXHAUSTED: You have exhausted your quota"}[model]
		out.Encode(map[string]any{"event": "result", "result": map[string]any{"conversation_id": "session", "status": "ERROR", "error": msg}})
		return
	}
	if model == "hang" {
		time.Sleep(time.Hour)
	}
	if model == "truncated" {
		return
	}
	fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"session","step_type":"agent_response","text_delta":"hello world"}}`)
	response := "hello world"
	if model == "conflict" {
		response = "different"
	}
	out.Encode(map[string]any{"event": "result", "result": map[string]any{"conversation_id": "session", "status": "SUCCESS", "response": response, "usage": map[string]int{"input_tokens": 3, "output_tokens": 4}}})
	if model == "exit-failure" {
		os.Exit(2)
	}
}
func fixture(t *testing.T) backend.Backend {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.WriteFile(filepath.Join(home, "fixture-agy-login"), []byte("signed in"), 0600); err != nil {
		t.Fatal(err)
	}
	return Definition().New(backend.Config{Type: "antigravity_cli", Executable: os.Args[0], Models: []string{"m"}, Enabled: true}, backend.Dependencies{})
}
func TestProcessContract(t *testing.T) {
	a := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if ids, err := a.Models(ctx); err != nil || len(ids) != 5 {
		t.Fatalf("models %v %v", ids, err)
	}
	var text strings.Builder
	done, err := a.Execute(ctx, lmbp.TaskRun{Model: "m", Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello")}}}, &backend.Emitter{Emit: func(d lmbp.TaskDelta) error { text.WriteString(d.Text); return nil }})
	if err != nil || done.FinishReason != "stop" || text.String() != "hello world" || done.Usage.PromptTokens != 3 || done.Usage.CompletionTokens != 4 {
		t.Fatalf("result %v %v %q", done, err, text.String())
	}
}
func TestProcessFailures(t *testing.T) {
	for _, mode := range []string{"truncated", "conflict", "exit-failure", "hang", "emit-error"} {
		t.Run(mode, func(t *testing.T) {
			a := fixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			sinkErr := errors.New("sink closed")
			_, err := a.Execute(ctx, lmbp.TaskRun{Model: mode, Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello")}}}, &backend.Emitter{Emit: func(lmbp.TaskDelta) error {
				if mode == "emit-error" {
					return sinkErr
				}
				return nil
			}})
			if err == nil {
				t.Fatal("expected failure")
			}
			if mode == "hang" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			if mode == "emit-error" && !errors.Is(err, sinkErr) {
				t.Fatal(err)
			}
		})
	}
}
func TestStreamRejectsInvalidOrderingAndActions(t *testing.T) {
	for _, line := range []string{`{"event":"step_update","step_update":{"conversation_id":"wrong","step_type":"agent_response","text_delta":"leaked"}}`, `{"event":"step_update","step_update":{"conversation_id":"session","step_type":"tool","tool_name":"run_command"}}`, `{"event":"result","result":{"status":"RUNNING"}}`, `garbage`} {
		s := &stream{initialized: true, session: "session", out: &backend.Emitter{Emit: func(lmbp.TaskDelta) error { t.Fatal("unexpected output"); return nil }}}
		if s.consume([]byte(line)) == nil {
			t.Fatalf("accepted %s", line)
		}
	}
	s := &stream{initialized: true, session: "session", out: &backend.Emitter{Emit: func(lmbp.TaskDelta) error { return nil }}}
	line := []byte(`{"event":"result","result":{"conversation_id":"session","status":"SUCCESS","response":"fallback"}}`)
	if err := s.consume(line); err != nil {
		t.Fatal(err)
	}
	if s.consume(line) == nil {
		t.Fatal("accepted duplicate result")
	}
}

func TestFinishDoesNotAuthorizeLocalActions(t *testing.T) {
	s := &stream{initialized: true, session: "session"}
	for _, fields := range []string{
		`"step_type":"finish","tool_name":"run_command"`,
		`"step_type":"finish","tool_info":{"name":"run_command"}`,
		`"step_type":"finish","subagent_info":{"subagents":[]}`,
		`"step_type":"tool","tool_name":"finish","tool_info":{"name":"run_command"}`,
		`"step_type":"tool"`,
	} {
		line := []byte(`{"event":"step_update","step_update":{"conversation_id":"session",` + fields + `}}`)
		if failure := backend.ErrorBody(s.consume(line)); failure == nil || failure.Code != lmbp.ErrForbidden {
			t.Fatalf("expected local action rejection for %s: %+v", fields, failure)
		}
	}
	line := []byte(`{"event":"step_update","step_update":{"conversation_id":"session","step_type":"future_step"}}`)
	if err := s.consume(line); err == nil || !strings.Contains(err.Error(), `unknown Antigravity step type "future_step"`) {
		t.Fatalf("expected an identifiable protocol mismatch, got %v", err)
	}
}
func TestDiscoveryAndInferenceWithGlobalMCP(t *testing.T) {
	a := fixture(t).(*Adapter)
	home, err := a.userHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const config = `{"mcpServers":{"docs":{"command":"fixture-mcp"}}}`
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	models, err := a.Catalog(ctx)
	if err != nil || !backend.Has(backend.ModelIDs(models), "flash-high") {
		t.Fatalf("catalog with MCP configured: %+v, %v", models, err)
	}
	if login := a.LoginStatus(ctx); login.State != "ready" {
		t.Fatalf("login with MCP configured: %+v", login)
	}
	a.config.Models = []string{"flash-high"}
	if health := a.Probe(ctx); health.Health != "ready" || !backend.Has(health.Models, "flash-high") {
		t.Fatalf("inference readiness with MCP configured: %+v", health)
	}
	a.config.ReasoningEffort = "low"
	run := lmbp.TaskRun{Model: "flash-high", Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello\nexpect-model=flash-low")}}}
	var response strings.Builder
	done, err := a.Execute(ctx, run, &backend.Emitter{Emit: func(d lmbp.TaskDelta) error {
		response.WriteString(d.Text)
		return nil
	}})
	if err != nil || done == nil || done.FinishReason != "stop" || response.String() != "hello world" {
		t.Fatalf("inference with MCP configured: %+v %q %v", done, response.String(), err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != config {
		t.Fatalf("MCP configuration changed: %v", err)
	}
}

func TestDiscoveryDoesNotRequireToolFlags(t *testing.T) {
	a := fixture(t).(*Adapter)
	// Give this fake CLI its own path because flag detection is cached per executable.
	a.config.Executable = filepath.Join(t.TempDir(), "without-schema-"+filepath.Base(os.Args[0]))
	binary, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.config.Executable, binary, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if ids, err := a.Models(ctx); err != nil || !backend.Has(ids, "m") {
		t.Fatalf("model discovery without --json-schema: %v, %v", ids, err)
	}
	if h := a.Probe(ctx); h.Health != "unavailable" || !strings.Contains(h.Error, "--json-schema") {
		t.Fatalf("inference readiness without --json-schema: %+v", h)
	}
}

func TestCatalogReportsSignedOutAccount(t *testing.T) {
	a := fixture(t).(*Adapter)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, "fixture-agy-login")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := a.Catalog(ctx); err == nil || !strings.HasPrefix(err.Error(), "AUTH_REQUIRED:") || strings.Contains(err.Error(), "fixture-private-detail") {
		t.Fatalf("unexpected catalog error: %v", err)
	}
	if login := a.LoginStatus(ctx); login.State != "required" {
		t.Fatalf("login: %+v", login)
	}
	if health := a.Probe(ctx); health.AuthState != "required" || health.Health != "unavailable" {
		t.Fatalf("health: %+v", health)
	}
}

func TestCatalogErrorsKeepDiagnosticsPrivate(t *testing.T) {
	exitErr := errors.New("exit status 1")
	for _, tc := range []struct{ diagnostic, want string }{
		{"flags provided but not defined: -gemini_dir", "CAPABILITY_UNSUPPORTED:"},
		{"fixture-private-detail", "run agy models"},
	} {
		err := catalogError(tc.diagnostic, exitErr)
		if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "fixture-private-detail") {
			t.Fatalf("unexpected catalog error: %v", err)
		}
	}
}

func TestEffortUsesAvailableVariants(t *testing.T) {
	text := "flash-high\tFlash (High)\nflash-low\tFlash (Low)\ngpt-oss-120b-medium\tGPT-OSS 120B (Medium)\ngpt-oss-120b-medium\tGPT-OSS 120B (Medium)\nclaude-thinking\tClaude (Thinking)\nother-high\tDifferent\nother-low\tUnrelated"
	models, err := parseCatalog(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(models[0].ReasoningEfforts) != 2 || models[0].DefaultReasoningEffort != "high" || models[0].ReasoningEfforts[0].Model != "flash-low" {
		t.Fatalf("%+v", models[0])
	}
	for _, m := range models[2:] {
		if len(m.ReasoningEfforts) != 0 {
			t.Fatalf("invented capability: %+v", m)
		}
	}
}

func TestReasoningVariantWireModel(t *testing.T) {
	for _, tc := range []struct{ model, effort, want string }{
		{"flash-high", "", "flash-high"}, {"flash-high", "default", "flash-high"}, {"flash-high", "off", "flash-high"},
		{"flash-high", "low", "flash-low"}, {"flash-low", "medium", "flash-medium"}, {"flash-low", "high", "flash-high"},
		{"flash-high", "none", ""}, {"flash-high", "xhigh", ""}, {"m", "low", ""}, {"custom", "low", ""},
	} {
		t.Run(tc.model+"/"+tc.effort, func(t *testing.T) {
			a := fixture(t).(*Adapter)
			a.config.ReasoningEffort = tc.effort
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			_, err := a.Execute(ctx, lmbp.TaskRun{Model: tc.model, Messages: []lmbp.Message{{Role: "user", Content: lmbp.Text("hello\nexpect-model=" + tc.want)}}}, &backend.Emitter{Emit: func(lmbp.TaskDelta) error { return nil }})
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "CAPABILITY_UNSUPPORTED") {
					t.Fatalf("expected capability error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
