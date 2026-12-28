import test from 'node:test';
import assert from 'node:assert/strict';
import { Outbox, unb64 } from '../dist/engine/lmbp.js';
import { SqliteStore } from '../dist/store.js';

test('one blocked stream must not withhold another task’s credit', async () => {
  const out = new Outbox();
  out.setFlow({ task_window: 262144, conn_window: 1048576 });
  out.attach(() => {});
  const send = (id, n) => out.send(id, () => ({ type: 'task.delta', data: { text: 'x'.repeat(n) } }));
  await send('a', 145000);
  const waiting = [send('a', 145000), send('a', 8), send('b', 8)];
  assert.equal(out.task('a').nextSeq, 1);
  assert.equal(out.task('b').nextSeq, 1);
  out.ack('a', 1);
  assert.deepEqual(await Promise.all(waiting), [2, 3, 1]);
});

test('opaque event fields survive SQLite replay; wire encoding is canonical', () => {
  assert.throws(() => unb64('YR'));
  assert.equal(unb64('YQ').toString(), 'a');
  const store = new SqliteStore();
  try {
    store.createTask({ id: 'test', state: 'RUNNING', events: [] });
    const event = { seq: 1, data: { $b64: 'YQ==' } };
    store.appendEvent('test', event);
    assert.deepEqual(store.getTask('test').events[0], event);
  } finally { store.close(); }
});
