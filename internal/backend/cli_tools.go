package backend

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/tyro668/avora/internal/lmbp"
)

// ClientToolInstructions describe the client-executed tools to a schema-capable CLI.
const ClientToolInstructions = "The calling application executes the tools listed in client_tools. Follow the supplied conversation. When an action or fresh data is needed, put the next calls in tool_calls now, with arguments matching their definitions. The client will send the results back with their call IDs. Continue from those results until you can answer. Use text for the user-facing answer in their language and an empty tool_calls array when finished."

type ToolArgumentFormat uint8

const (
	ObjectToolArguments ToolArgumentFormat = iota
	// Represent arbitrary object keys as fields in vendors' closed output schemas.
	FieldListToolArguments
)

// ClientTools is the subset of a request's functions allowed by tool_choice.
type ClientTools struct {
	definitions    []lmbp.FunctionDef
	byName         map[string]lmbp.FunctionDef
	required       bool
	argumentFormat ToolArgumentFormat
}

// SelectClientTools applies tool_choice to both the prompt and the allowed response.
func SelectClientTools(r lmbp.TaskRun, argumentFormat ToolArgumentFormat) (*ClientTools, error) {
	choice, named := "auto", ""
	raw := bytes.TrimSpace(r.ToolChoice)
	if len(raw) > 0 && string(raw) != "null" {
		if raw[0] == '{' {
			var selected lmbp.Tool
			if err := json.Unmarshal(raw, &selected); err != nil || selected.Type != "function" || selected.Function.Name == "" {
				return nil, Failure("BAD_REQUEST: invalid named tool_choice")
			}
			choice, named = "required", selected.Function.Name
		} else if err := json.Unmarshal(raw, &choice); err != nil {
			return nil, Failure("BAD_REQUEST: invalid tool_choice")
		}
	}
	switch choice {
	case "none":
		return nil, nil
	case "auto":
		if len(r.Tools) == 0 {
			return nil, nil
		}
	case "required":
	default:
		return nil, Failure("BAD_REQUEST: unsupported tool_choice")
	}
	t := &ClientTools{byName: make(map[string]lmbp.FunctionDef), required: choice == "required", argumentFormat: argumentFormat}
	for _, tool := range r.Tools {
		f := tool.Function
		if tool.Type != "function" || f.Name == "" {
			return nil, Failure("BAD_REQUEST: expected a named function tool")
		}
		if named == "" || f.Name == named {
			if _, exists := t.byName[f.Name]; exists {
				return nil, Failure("BAD_REQUEST: duplicate function name")
			}
			t.definitions = append(t.definitions, f)
			t.byName[f.Name] = f
		}
	}
	if len(t.definitions) == 0 {
		return nil, Failure("BAD_REQUEST: tool_choice requires an offered function")
	}
	return t, nil
}

// Prompt preserves message roles and call IDs when tools are offered. With
// no tools (including tool_choice=none), it uses the usual CLI text format.
func (t *ClientTools) Prompt(messages []lmbp.Message) (string, error) {
	return t.PromptWithInstructions(messages, ClientToolInstructions)
}

// RequiresCall covers both tool_choice=required and a named function.
func (t *ClientTools) RequiresCall() bool { return t != nil && t.required }

// PromptWithInstructions uses the same allowed functions and history for
// agents that need their own output framing instructions.
func (t *ClientTools) PromptWithInstructions(messages []lmbp.Message, instructions string) (string, error) {
	if t == nil {
		return TextInput(messages), nil
	}
	data, err := json.Marshal(struct {
		Tools    []lmbp.FunctionDef `json:"client_tools"`
		Messages []lmbp.Message     `json:"messages"`
	}{t.definitions, messages})
	if err != nil {
		return "", fmt.Errorf("encode client tool prompt: %w", err)
	}
	return instructions + "\n\n" + string(data), nil
}

// ResponseSchema constrains the vendor's terminal answer to client functions.
func (t *ClientTools) ResponseSchema() string {
	names := make([]string, 0, len(t.definitions))
	for _, f := range t.definitions {
		names = append(names, f.Name)
	}
	enum, _ := json.Marshal(names)
	minCalls := 0
	if t.required {
		minCalls = 1
	}
	definitions := ""
	arguments := `{"type":"object","additionalProperties":true}`
	if t.argumentFormat == FieldListToolArguments {
		definitions = `"$defs":` + argumentFieldDefinitions + ","
		arguments = `{"$ref":"#/$defs/argumentObject"}`
	}
	return fmt.Sprintf(`{"type":"object",%s"required":["text","tool_calls"],"additionalProperties":false,"properties":{"text":{"type":"string"},"tool_calls":{"type":"array","minItems":%d,"maxItems":%d,"items":{"type":"object","required":["name","arguments"],"additionalProperties":false,"properties":{"name":{"type":"string","enum":%s},"arguments":%s}}}}}`, definitions, minCalls, lmbp.MaxToolCallIndex+1, enum, arguments)
}

type clientToolCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Finish converts only a vendor's successful, structured result. Callers must
// first confirm the terminal event and successful completion of this request.
func (t *ClientTools) Finish(vendor string, result json.RawMessage, done *lmbp.TaskDone, out *Emitter) (*lmbp.TaskDone, error) {
	if done.FinishReason == "length" {
		// A truncated schema response carries no complete, executable calls.
		return done, nil
	}
	var reply struct {
		Text  *string          `json:"text"`
		Calls []clientToolCall `json:"tool_calls"`
	}
	if err := json.Unmarshal(result, &reply); err != nil || reply.Text == nil || reply.Calls == nil {
		return nil, Failure("PROTOCOL_MISMATCH: missing or invalid " + vendor + " structured tool response")
	}
	if len(reply.Calls) == 0 && (t.required || *reply.Text == "") {
		return nil, Failure("PROTOCOL_MISMATCH: " + vendor + " omitted the requested tool call or answer")
	}
	if len(reply.Calls) > lmbp.MaxToolCallIndex+1 {
		return nil, Failure("PROTOCOL_MISMATCH: too many " + vendor + " tool calls")
	}
	// Validate the entire batch before emitting its text or any executable call.
	calls := make([]lmbp.ToolCall, 0, len(reply.Calls))
	for i, call := range reply.Calls {
		f, ok := t.byName[call.Name]
		if !ok {
			return nil, Failure("PROTOCOL_MISMATCH: " + vendor + " requested a tool outside the offered set")
		}
		args := bytes.TrimSpace(call.Arguments)
		if t.argumentFormat == FieldListToolArguments {
			var err error
			args, err = decodeFieldArguments(args)
			if err != nil {
				return nil, Failure("PROTOCOL_MISMATCH: invalid arguments for " + vendor + " tool " + call.Name + ": " + err.Error())
			}
		}
		if len(args) == 0 || args[0] != '{' {
			return nil, Failure("PROTOCOL_MISMATCH: " + vendor + " tool arguments must be an object")
		}
		if f.Strict != nil && *f.Strict && len(f.Parameters) > 0 {
			if err := validateStrictArguments(f.Parameters, args); err != nil {
				return nil, Failure("PROTOCOL_MISMATCH: invalid arguments for " + vendor + " tool " + f.Name)
			}
		}
		calls = append(calls, lmbp.ToolCall{Index: &i, ID: lmbp.RandomID("call_"), Type: "function",
			Function: lmbp.FunctionCall{Name: f.Name, Arguments: string(args)}})
	}
	if err := out.Text(*reply.Text); err != nil {
		return nil, err
	}
	if len(calls) > 0 {
		if err := out.Delta(lmbp.TaskDelta{ToolCalls: calls}); err != nil {
			return nil, err
		}
		done.FinishReason = "tool_calls"
	}
	return done, nil
}

func validateStrictArguments(parameters, args json.RawMessage) error {
	schema, err := jsonschema.UnmarshalJSON(bytes.NewReader(parameters))
	if err != nil {
		return err
	}
	const uri = "urn:avora:tool-parameters"
	compiler := jsonschema.NewCompiler()
	// A request may use local $defs, but must not resolve files or network URLs.
	compiler.UseLoader(jsonschema.SchemeURLLoader{})
	if err := compiler.AddResource(uri, schema); err != nil {
		return err
	}
	compiled, err := compiler.Compile(uri)
	if err != nil {
		return err
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(args))
	if err != nil {
		return err
	}
	return compiled.Validate(value)
}

// FinishJSON validates the entire text response for agents without native
// constrained decoding. Never extract proposals from free-form or partial text.
func (t *ClientTools) FinishJSON(vendor string, result json.RawMessage, done *lmbp.TaskDone, out *Emitter) (*lmbp.TaskDone, error) {
	if done.FinishReason == "length" {
		return done, nil
	}
	if !json.Valid(result) {
		return nil, invalidToolJSON
	}
	if validateStrictArguments(json.RawMessage(t.ResponseSchema()), result) != nil {
		return nil, InvalidToolResponse
	}
	return t.Finish(vendor, result, done, out)
}
