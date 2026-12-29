// Run the exact page rendered by Go. No real gateway or model is involved.
import vm from 'node:vm';
import {readFileSync} from 'node:fs';
import assert from 'node:assert/strict';

const script = readFileSync(0, 'utf8');
const zh = process.argv[2] === 'zh';
const offline = zh ? '设备离线' : 'Device offline';
const retry = zh ? '请求失败' : 'Request failed';
const fault = JSON.stringify({error: {code: 'DEVICE_OFFLINE', message: 'private diagnostic'}});

function element() {
  return {
    style: {}, children: [], value: 'demo',
    append(...kids) { this.children.push(...kids); },
    replaceChildren(...kids) { this.children = kids; },
    addEventListener() {}
  };
}
const nodes = {};
const document = {getElementById: id => nodes[id] ??= element(), createElement: element};
const requests = [];
let reply;
async function fetch(url, options) {
  if (url !== '/api/chat') {
    return {json: async () => ({devices: [], data: [{id: 'demo'}]})};
  }
  requests.push(JSON.parse(options.body));
  return reply;
}
vm.runInNewContext(script, {document, fetch, AbortController, TextDecoder, setInterval() {}});

for (const [status, body, expected] of [
  [502, fault, offline],
  [429, '{}', zh ? '请求过多' : 'Too many requests'],
  [200, 'data: {"choices":[{"delta":{"content":"partial"}}]}\n\n',
    zh ? 'partial\n回复中断' : 'partial\nReply interrupted'],
  [500, '<h1>private diagnostic</h1>', retry],
  [200, `data: ${fault}\n\n`, offline],
  [200, 'data: {"choices":[{"delta":{"content":"模型 reply"}}]}\n\ndata: [DONE]\n\n', '模型 reply']
]) {
  reply = new Response(body, {status});
  nodes.prompt.value = 'hello';
  await nodes.send.onclick();
  const text = nodes.chat.children.at(-1).children.at(-1).textContent;
  assert.ok(text.startsWith(expected), text);
  assert.doesNotMatch(text, /private diagnostic|DEVICE_OFFLINE|\{"error"/);
  assert.equal(requests.at(-1).messages.length, 1, 'failed requests leaked into chat history');
}
