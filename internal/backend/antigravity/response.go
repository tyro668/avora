package antigravity

import (
	"bytes"

	"github.com/tyro668/avora/internal/backend"
	"github.com/tyro668/avora/internal/i18n"
	"github.com/tyro668/avora/internal/lmbp"
)

// Keep an answer containing multiline source code out of JSON string escaping.
// Only the structured format can ever propose a client action.
const textHeader = "AVORA_TEXT"

var clientCallInstructions = i18n.Message{
	ZH: "需要客户端工具时，仅返回一个符合 output_schema 的 JSON 对象。tool_calls 中的 name 必须来自 client_tools，arguments 必须是参数对象。正确转义字符串里的换行、双引号和反斜杠。不要附加解释或 Markdown 围栏。客户端执行工具并回传结果。",
	EN: "For client tools, return a single JSON object matching output_schema. Each tool_calls entry must use a name from client_tools and an arguments object. Escape newlines, double quotes and backslashes inside JSON strings. Do not add commentary or Markdown fences. The client executes the calls and returns the results.",
}
var answerInstructions = i18n.Message{
	ZH: "无需调用工具时，第一行只写 " + textHeader + "，从第二行开始直接输出给用户的完整答案。保留源码、引号和换行，不要把正文放进 JSON。",
	EN: "When no tool call is needed, put only " + textHeader + " on the first line. Write the complete answer for the user starting on the next line. Preserve source code, quotes and line breaks. Do not wrap the answer in JSON.",
}

func responsePrompt(messages []lmbp.Message, tools *backend.ClientTools) (string, error) {
	if tools == nil {
		return backend.TextInput(messages), nil
	}
	instructions := clientCallInstructions.Text()
	if !tools.RequiresCall() {
		instructions += "\n" + answerInstructions.Text()
	}
	text, err := tools.PromptWithInstructions(messages, instructions)
	if err != nil {
		return "", err
	}
	return text + "\n\n" + `{"output_schema":` + tools.ResponseSchema() + "}", nil
}

type responseDraft struct {
	messageID string
	body      bytes.Buffer
	total     int
	framed    bool
	textOnly  bool
}

// ACP may send commentary followed by a distinct final message. Chunks
// belong together only within a message. Bound the entire turn, including
// discarded drafts, so changing message IDs cannot reset the output limit.
func (d *responseDraft) append(id, text string, out *backend.Emitter) error {
	if len(text) > backend.MaxOutputBytes-d.total {
		return backend.Failure("OUTPUT_LIMIT_EXCEEDED")
	}
	d.total += len(text)
	if id != d.messageID {
		d.body.Reset()
		d.messageID = id
		d.framed = false
		d.textOnly = false
	}
	d.body.WriteString(text)
	if d.framed {
		out.PreviewRaw(text)
		return nil
	}

	// Hold a split header locally until its first line is known. Never
	// display the transport marker in the live preview or return it as text.
	data := bytes.TrimPrefix(d.body.Bytes(), []byte("\xef\xbb\xbf"))
	header, body, hasLine := bytes.Cut(data, []byte("\n"))
	if !hasLine && len(data) <= len(textHeader)+1 && bytes.HasPrefix([]byte(textHeader), bytes.TrimSpace(header)) {
		return nil
	}
	d.framed = true
	d.textOnly = hasLine && bytes.Equal(bytes.TrimSpace(header), []byte(textHeader))
	if d.textOnly {
		data = body
	}
	d.body.Next(d.body.Len() - len(data))
	out.PreviewRaw(d.body.String())
	return nil
}

func (d *responseDraft) finish(tools *backend.ClientTools, done *lmbp.TaskDone, out *backend.Emitter) (*lmbp.TaskDone, error) {
	if done.FinishReason == "length" {
		return done, nil
	}
	if d.textOnly {
		if tools.RequiresCall() || len(bytes.TrimSpace(d.body.Bytes())) == 0 {
			return nil, backend.InvalidToolResponse
		}
		if err := out.Text(d.body.String()); err != nil {
			return nil, err
		}
		return done, nil
	}
	return tools.FinishJSON("Antigravity", jsonEnvelope(d.body.Bytes()), done, out)
}

// Accept only the entire message or one complete outer JSON code fence.
// Never scan prose for a function call or try to complete truncated input.
func jsonEnvelope(data []byte) []byte {
	data = bytes.TrimSpace(data)
	first, rest, ok := bytes.Cut(data, []byte("\n"))
	if !ok {
		return data
	}
	label := bytes.TrimSpace(first)
	if !bytes.EqualFold(label, []byte("```json")) && !bytes.Equal(label, []byte("```")) {
		return data
	}
	last := bytes.LastIndexByte(rest, '\n')
	if last < 0 || !bytes.Equal(bytes.TrimSpace(rest[last+1:]), []byte("```")) {
		return data
	}
	return bytes.TrimSpace(rest[:last])
}
