const byID = id => document.getElementById(id);
const chatEl = byID('chat');
const promptEl = byID('prompt');
const sendBtn = byID('send');
const stopBtn = byID('stop');
const modelEl = byID('model');
let messages = [];
let controller;

// Device names, model IDs and completions are untrusted plain text.
function node(tag, text, css) {
  const element = document.createElement(tag);
  if (text !== undefined) element.textContent = text;
  if (css) element.style.cssText = css;
  return element;
}

function addTurn(role, text) {
  const turn = node('div');
  turn.className = 'turn ' + role;
  const author = node('div', role === 'user' ? '{{t "me"}}' : '{{t "assistant"}}');
  author.className = 'who';
  const bubble = node('div', text);
  bubble.className = 'bubble';
  turn.append(author, bubble);
  chatEl.append(turn);
  chatEl.scrollTop = chatEl.scrollHeight;
  return bubble;
}

function deviceRow(device) {
  const row = node('div', undefined, 'padding:6px 0;border-top:1px solid #f1f3f5');
  const name = node('b', device.name || '{{t "unnamed"}}');
  name.title = '{{t "label"}}';
  const id = node('code', device.device_id, 'font-size:11px;color:#6b7280');
  row.append(device.online ? '🟢 ' : '⚪ ', name, node('br'), id, ' · ' + (device.models || []).join(', '));
  return row;
}

// Never render raw JSON, a gateway's diagnostic prose, or an HTML error page.
function errorText(code, status) {
  if (code === 'UNAUTHENTICATED' || status === 401) return '{{t "sessionExpired"}}';
  if (code === 'DEVICE_OFFLINE') return '{{t "offline"}}';
  if (code === 'FORBIDDEN' || status === 403) return '{{t "notAllowed"}}';
  if (code === 'RATE_LIMITED' || status === 429) return '{{t "busy"}}';
  if (status === 502 || status === 503) return '{{t "gatewayError"}}';
  return '{{t "requestFailed"}}';
}

async function load() {
  const list = byID('devices');
  try {
    const devices = await (await fetch('/api/devices')).json();
    const models = await (await fetch('/api/models')).json();
    if (devices.error || models.error) {
      list.textContent = errorText((devices.error || models.error).code);
      modelEl.replaceChildren();
      return;
    }
    list.replaceChildren(...(devices.devices || []).map(deviceRow));
    if (!devices.devices?.length) list.textContent = '{{t "empty"}}';
    const previous = modelEl.value;
    const choices = models.data || [];
    modelEl.replaceChildren(...choices.map(model => node('option', model.id)));
    if (choices.some(model => model.id === previous)) modelEl.value = previous;
  } catch {
    list.textContent = '{{t "gatewayError"}}';
    modelEl.replaceChildren();
  }
}

// Decode across arbitrary UTF-8 and event boundaries. Return null for a failed
// stream so partial text is never committed to the next request's history.
async function readReply(body, output) {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  let answer = '';
  try {
    for (;;) {
      const {value, done} = await reader.read();
      buffer += decoder.decode(value, {stream: !done});
      const lines = buffer.split('\n');
      buffer = done ? '' : lines.pop();
      for (const line of lines) {
        if (!line.startsWith('data:')) continue;
        const data = line.slice(5).trim();
        if (!data) continue;
        if (data === '[DONE]') return answer;
        const event = JSON.parse(data);
        if (event.error) {
          output.textContent = [answer, errorText(event.error.code)].filter(Boolean).join('\n');
          return null;
        }
        answer += event.choices?.[0]?.delta?.content || '';
        output.textContent = answer;
        chatEl.scrollTop = chatEl.scrollHeight;
      }
      if (done) {
        // Only the terminal marker commits this turn to conversation history.
        output.textContent = [answer, '{{t "interrupted"}}'].filter(Boolean).join('\n');
        return null;
      }
    }
  } finally {
    await reader.cancel().catch(() => {});
  }
}

async function sendMessage() {
  const text = promptEl.value.trim();
  const model = modelEl.value;
  if (!text || !model || controller) return;
  promptEl.value = '';
  addTurn('user', text);
  const input = messages.concat({role: 'user', content: text});
  const output = addTurn('assistant', '');
  controller = new AbortController();
  sendBtn.style.display = 'none';
  stopBtn.style.display = '';
  try {
    const response = await fetch('/api/chat', {
      method: 'POST', signal: controller.signal,
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({model, stream: true, messages: input})
    });
    if (!response.ok) {
      const fault = await response.json().catch(() => null);
      output.textContent = errorText(fault?.error?.code, response.status);
      return;
    }
    const answer = await readReply(response.body, output);
    if (answer && !controller.signal.aborted) {
      messages = input.concat({role: 'assistant', content: answer});
    }
  } catch {
    if (!controller.signal.aborted) output.textContent = '{{t "requestFailed"}}';
  } finally {
    controller = null;
    sendBtn.style.display = '';
    stopBtn.style.display = 'none';
  }
}

byID('clear').onclick = () => {
  controller?.abort();
  messages = [];
  chatEl.textContent = '';
};
promptEl.addEventListener('keydown', event => {
  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
    event.preventDefault();
    sendBtn.click();
  }
});
sendBtn.onclick = sendMessage;
stopBtn.onclick = () => controller?.abort();
load();
setInterval(load, 5000);
