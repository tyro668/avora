/**
 * Anthropic Messages compatibility (/v1/messages, LMBP spec §6.7): request
 * translation to the OpenAI chat shape and rendering of task events as an
 * Anthropic message or named-event SSE stream. Port of
 * internal/lmbp/gateway/anthropic.go; keep the three implementations in step.
 */
import type { ServerResponse } from 'node:http';

type Obj = Record<string, any>;

const STATUS_TYPE: Record<number, string> = {
  400: 'invalid_request_error', 422: 'invalid_request_error', 401: 'authentication_error', 403: 'permission_error',
  404: 'not_found_error', 413: 'request_too_large', 429: 'rate_limit_error', 503: 'overloaded_error', 529: 'overloaded_error',
};

/** Anthropic error type for an HTTP status. */
export const errorType = (status: number): string => STATUS_TYPE[status] ?? 'api_error';

/** Anthropic error object; lmbp_code carries the protocol error code. */
export const errorBody = (status: number, code: string, message: string) =>
  ({ type: 'error', error: { type: errorType(status), message, lmbp_code: code } });

/** OpenAI finish_reason → Anthropic stop_reason. */
export const stopReason = (finish?: string) => (finish === 'length' ? 'max_tokens' : finish === 'tool_calls' ? 'tool_use' : 'end_turn');

/** Deterministic serialisation (used for the Idempotency-Key body hash). */
export const canonicalJSON = (v: unknown) => JSON.stringify(v);

/** Translate a Messages request into a chat-completions request. Throws Error (→ 400). */
export function toOpenAI(input: Obj): Obj {
  if (typeof input.model !== 'string' || !input.model) throw new Error('model: field required');
  const mt = input.max_tokens;
  if (!Number.isInteger(mt) || mt < 1) throw new Error('max_tokens: field required (positive integer)');
  if ('lmbp_e2ee' in input) throw new Error('lmbp_e2ee is only supported on /v1/chat/completions');
  const out: Obj = { model: input.model, max_tokens: mt, stream: input.stream === true };
  for (const k of ['temperature', 'top_p']) if (input[k] !== undefined && input[k] !== null) out[k] = input[k];
  if (input.stop_sequences !== undefined && input.stop_sequences !== null) out.stop = input.stop_sequences;
  const msgs: Obj[] = [];
  const sys = input.system;
  if (typeof sys === 'string') { if (sys) msgs.push({ role: 'system', content: sys }); }
  else if (Array.isArray(sys)) {
    const parts = sys.map((b) => { if (b?.type !== 'text') throw new Error('system: only text blocks are supported'); return String(b.text ?? ''); });
    msgs.push({ role: 'system', content: parts.join('\n\n') });
  } else if (sys !== undefined && sys !== null) throw new Error('system: must be a string or an array of text blocks');
  const list = input.messages;
  if (!Array.isArray(list) || !list.length) throw new Error('messages: at least one message is required');
  list.forEach((m: Obj, i: number) => {
    const role = m?.role;
    if (role !== 'user' && role !== 'assistant') throw new Error(`messages.${i}.role: must be user or assistant`);
    if (typeof m.content === 'string') { msgs.push({ role, content: m.content }); return; }
    if (!Array.isArray(m.content)) throw new Error(`messages.${i}.content: must be a string or an array of blocks`);
    const parts: Obj[] = [], calls: Obj[] = [], results: Obj[] = [], text: string[] = [], toolImages: Obj[] = [];
    m.content.forEach((b: Obj, j: number) => {
      switch (b?.type) {
        case 'text': parts.push({ type: 'text', text: String(b.text ?? '') }); text.push(String(b.text ?? '')); break;
        case 'image': {
          const src = b.source || {};
          let url: string;
          if (src.type === 'base64') url = `data:${src.media_type ?? ''};base64,${src.data ?? ''}`;
          else if (src.type === 'url') url = String(src.url ?? '');
          else throw new Error(`messages.${i}.content.${j}.source.type: base64 or url required`);
          parts.push({ type: 'image_url', image_url: { url } });
          break;
        }
        case 'tool_use':
          if (role !== 'assistant') throw new Error(`messages.${i}: tool_use blocks belong to assistant messages`);
          calls.push({ id: String(b.id ?? ''), type: 'function', function: { name: String(b.name ?? ''), arguments: b.input == null ? '{}' : JSON.stringify(b.input) } });
          break;
        case 'tool_result': {
          if (role !== 'user') throw new Error(`messages.${i}: tool_result blocks belong to user messages`);
          let c = '';
          const tid = String(b.tool_use_id ?? '');
          if (typeof b.content === 'string') c = b.content;
          else if (Array.isArray(b.content)) {
            // Every block is converted or the request is rejected; images
            // follow the tool results as image_url parts of the next user message.
            const ts: string[] = [];
            b.content.forEach((z: Obj, k: number) => {
              if (z?.type === 'text') ts.push(String(z.text ?? ''));
              else if (z?.type === 'image') {
                const src = z.source || {};
                let url: string;
                if (src.type === 'base64') url = `data:${src.media_type ?? ''};base64,${src.data ?? ''}`;
                else if (src.type === 'url') url = String(src.url ?? '');
                else throw new Error(`messages.${i}.content.${j}.content.${k}: source.type: base64 or url required`);
                toolImages.push({ type: 'image_url', image_url: { url } });
                ts.push(`[image ${toolImages.length} from tool result ${tid}: attached in the next user message]`);
              } else throw new Error(`messages.${i}.content.${j}.content.${k}: unsupported tool_result content type ${z?.type} (text and image are supported)`);
            });
            c = ts.join('\n');
          } else if (b.content != null) throw new Error(`messages.${i}.content.${j}.content: must be a string or an array of blocks`);
          if (b.is_error === true) c = 'Error: ' + c;
          results.push({ role: 'tool', tool_call_id: String(b.tool_use_id ?? ''), content: c });
          break;
        }
        case 'thinking': case 'redacted_thinking': break;
        default: throw new Error(`messages.${i}.content.${j}: unsupported block type ${b?.type}`);
      }
    });
    msgs.push(...results);
    if (toolImages.length) parts.unshift({ type: 'text', text: 'Images returned by the tool results above:' }, ...toolImages);
    if (role === 'assistant') {
      if (!text.length && !calls.length) return;
      const am: Obj = { role: 'assistant', content: text.join('') };
      if (calls.length) { am.tool_calls = calls; if (!text.length) am.content = null; }
      msgs.push(am);
    } else if (parts.length) msgs.push({ role: 'user', content: parts });
  });
  out.messages = msgs;
  if (Array.isArray(input.tools) && input.tools.length) {
    out.tools = input.tools.map((t: Obj, i: number) => {
      if (t?.type !== undefined && t.type !== 'custom') throw new Error(`tools.${i}: server tool ${t.type} is not supported`);
      if (!t?.name) throw new Error(`tools.${i}.name: field required`);
      const fn: Obj = { name: t.name, parameters: t.input_schema ?? null };
      if (typeof t.description === 'string') fn.description = t.description;
      return { type: 'function', function: fn };
    });
  }
  const tc = input.tool_choice;
  if (tc && typeof tc === 'object') {
    if (tc.type === 'auto') out.tool_choice = 'auto';
    else if (tc.type === 'any') out.tool_choice = 'required';
    else if (tc.type === 'none') out.tool_choice = 'none';
    else if (tc.type === 'tool') out.tool_choice = { type: 'function', function: { name: tc.name } };
  }
  return out;
}

/** /v1/models in the Anthropic list shape. */
export function modelsList(data: Obj[]) {
  return {
    data: data.map((m) => ({ type: 'model', id: m.id, display_name: (m as any).display_name || m.id, created_at: '1970-01-01T00:00:00Z' })),
    has_more: false, first_id: data[0]?.id ?? null, last_id: data.at(-1)?.id ?? null,
  };
}

const toolInput = (s: string) => { try { const v = s ? JSON.parse(s) : {}; return v && typeof v === 'object' ? v : {}; } catch { return {}; } };

interface TaskLike {
  id: string;
  reqModel: string;
  stream(after: number, signal: AbortSignal, keepalive: (() => void) | null, fn: (e: { seq: number; type: string; data: Obj }) => void): Promise<boolean>;
}

/** Render a task as an Anthropic response (see Go serveAnthropic). */
export async function serve(res: ServerResponse, t: TaskLike, after: number, stream: boolean, signal: AbortSignal,
  json: (res: ServerResponse, status: number, body: unknown) => void,
  failureStatus: (data: Obj) => number = (d) => statusOf(d.code)): Promise<void> {
  const msgID = 'msg_' + t.id.replace(/^task_/, '');
  const usageOf = (u?: Obj) => ({ input_tokens: u?.prompt_tokens ?? 0, output_tokens: u?.completion_tokens ?? 0 });
  if (!stream) {
    let text = '';
    const calls: { id?: string; name: string; args: string }[] = [];
    let done: Obj | null = null, fail: Obj | null = null;
    const ok = await t.stream(0, signal, null, (e) => {
      if (e.type === 'task.delta') {
        text += e.data?.text || '';
        for (const c of e.data?.tool_calls || []) {
          const i = Number.isInteger(c.index) ? c.index : 0;
          while (calls.length <= i) calls.push({ name: '', args: '' });
          if (c.id) calls[i].id = c.id;
          calls[i].name += c.function?.name || '';
          calls[i].args += c.function?.arguments || '';
        }
      } else if (e.type === 'task.done') done = e.data || {};
      else fail = e.data || {};
    });
    if (!ok) return;
    if (fail) { const f = fail as Obj; const st = failureStatus(f); return json(res, st, errorBody(st, f.code, f.message)); }
    const content: Obj[] = [];
    if (text) content.push({ type: 'text', text });
    for (const c of calls) content.push({ type: 'tool_use', id: c.id ?? '', name: c.name, input: toolInput(c.args) });
    const d = done as unknown as Obj;
    return json(res, 200, { id: msgID, type: 'message', role: 'assistant', model: t.reqModel, content,
      stop_reason: stopReason(d.finish_reason), stop_sequence: null, usage: usageOf(d.usage) });
  }
  res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache', 'X-Accel-Buffering': 'no' });
  // Events derived from one task event are written as a group; only the last
  // carries that event's seq as id, so Last-Event-ID names a whole group.
  let cur = 0;
  let wrote = false;
  let group: [string, unknown][] = [];
  const send = (type: string, data: unknown) => { group.push([type, data]); };
  const flush = () => {
    const g = group; group = [];
    if (after > 0 && cur <= after) return;
    wrote = true;
    let s = '';
    g.forEach(([type, data], i) => { s += `event: ${type}\n${i === g.length - 1 && cur > 0 ? `id: ${cur}\n` : ''}data: ${JSON.stringify(data)}\n\n`; });
    if (s) return writeOrDrain(res, s);
  };
  send('message_start', { type: 'message_start', message: { id: msgID, type: 'message', role: 'assistant', model: t.reqModel, content: [],
    stop_reason: null, stop_sequence: null, usage: { input_tokens: 0, output_tokens: 0 } } });
  flush();
  // Content-block state (audit finding 5): Anthropic blocks are strictly
  // sequential (one open block, no delta after content_block_stop) while
  // OpenAI tool_call deltas may interleave. A live tool block stays open until
  // task.done; content for other blocks arriving meanwhile is buffered and
  // emitted, complete, at done. A text block can always be closed.
  type Block = { tool: boolean; id: string; name: string; buf: string };
  let idx = -1, liveKind = '', liveTI = -1;
  let pending: Block[] = [];
  const pendingTool = new Map<number, Block>();
  const toolID = (ti: number, id?: string) => id || `toolu_${t.id.replace(/^task_/, '')}_${ti}`;
  const start = (cb: unknown) => { idx++; send('content_block_start', { type: 'content_block_start', index: idx, content_block: cb }); };
  const textDelta = (s: string) => send('content_block_delta', { type: 'content_block_delta', index: idx, delta: { type: 'text_delta', text: s } });
  const argsDelta = (s: string) => send('content_block_delta', { type: 'content_block_delta', index: idx, delta: { type: 'input_json_delta', partial_json: s } });
  const stop = () => send('content_block_stop', { type: 'content_block_stop', index: idx });
  const closeLive = () => { if (liveKind) { stop(); liveKind = ''; liveTI = -1; } };
  const finishBlocks = () => {
    closeLive();
    for (const b of pending) {
      if (b.tool) { start({ type: 'tool_use', id: b.id, name: b.name, input: {} }); if (b.buf) argsDelta(b.buf); }
      else { start({ type: 'text', text: '' }); textDelta(b.buf); }
      stop();
    }
    pending = [];
  };
  const onText = (s: string) => {
    if (liveKind === 'tool') {
      const last = pending.at(-1);
      if (last && !last.tool) last.buf += s; else pending.push({ tool: false, id: '', name: '', buf: s });
      return;
    }
    if (!liveKind) { start({ type: 'text', text: '' }); liveKind = 'text'; }
    textDelta(s);
  };
  const onTool = (ti: number, c: Obj) => {
    const fn = (c.function || {}) as Obj;
    const args = (fn.arguments as string) || '';
    if (liveKind === 'tool' && liveTI === ti) { if (args) argsDelta(args); return; }
    const p = pendingTool.get(ti);
    if (p) { if (!p.name) p.name = (fn.name as string) || ''; p.buf += args; return; }
    if (liveKind === 'tool') {
      const b = { tool: true, id: toolID(ti, c.id as string), name: (fn.name as string) || '', buf: args };
      pending.push(b); pendingTool.set(ti, b); return;
    }
    closeLive();
    start({ type: 'tool_use', id: toolID(ti, c.id as string), name: (fn.name as string) || '', input: {} });
    liveKind = 'tool'; liveTI = ti;
    if (args) argsDelta(args);
  };
  const ok = await t.stream(0, signal, () => res.write('event: ping\ndata: {"type":"ping"}\n\n'), (e) => {
    cur = e.seq;
    if (e.type === 'task.delta') {
      const d = e.data || {};
      if (d.text) onText(d.text);
      for (const c of d.tool_calls || []) onTool(Number.isInteger(c.index) ? c.index : 0, c);
    } else if (e.type === 'task.done') {
      finishBlocks();
      const u = e.data?.usage;
      send('message_delta', { type: 'message_delta', delta: { stop_reason: stopReason(e.data?.finish_reason), stop_sequence: null },
        usage: u ? usageOf(u) : { output_tokens: 0 } });
      send('message_stop', { type: 'message_stop' });
    } else {
      const eb = e.data || {};
      send('error', { type: 'error', error: { type: errorType(statusOf(eb.code)), message: eb.message, lmbp_code: eb.code } });
    }
    return flush();
  });
  // Last-Event-ID at or beyond the terminal event: end with the terminator.
  if (ok && !wrote) res.write('event: message_stop\ndata: {"type":"message_stop"}\n\n');
  res.end();
}

/** Write s; if the response is over its buffer limit, the returned promise
 * resolves once it drains (or closes). stream() awaits it before advancing
 * the subscriber cursor, so task.ack - and the device - wait for a slow
 * reader (spec §15.2). */
export function writeOrDrain(res: { write(s: string): boolean; on(e: string, f: () => void): unknown; off(e: string, f: () => void): unknown }, s: string): Promise<void> | undefined {
  if (res.write(s)) return undefined;
  return new Promise((ok) => {
    const f = () => { res.off('drain', f); res.off('close', f); ok(); };
    res.on('drain', f); res.on('close', f);
  });
}

const STATUS_OF: Record<string, number> = {
  BAD_REQUEST: 400, CAPABILITY_UNSUPPORTED: 400, PAYLOAD_TOO_LARGE: 413, IDEMPOTENCY_KEY_REUSED: 422, UNAUTHENTICATED: 401, FORBIDDEN: 403,
  CONSENT_DENIED: 403, CANCELLED: 499, MODEL_NOT_FOUND: 404, DEVICE_BUSY: 429, RATE_LIMITED: 429, DEVICE_OFFLINE: 503, TIMEOUT: 504, OUTCOME_UNKNOWN: 502,
};
const statusOf = (code: string) => STATUS_OF[code] ?? 502;
