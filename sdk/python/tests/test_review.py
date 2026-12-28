import asyncio

import pytest

from lmbp_server.protocol import Outbox, unb64
from lmbp_server.store import SQLiteStore


def test_opaque_event():
    with pytest.raises(ValueError):
        unb64("YR")
    with pytest.raises(ValueError):
        unb64("YQ\n")
    assert unb64("YQ") == b"a"
    store = SQLiteStore()
    try:
        store.create_task({"id": "test", "state": "RUNNING", "events": []})
        for i, data in enumerate(({"$dt": "2026-12-28"}, {"$b64": "YQ=="}), 1):
            event = {"seq": i, "data": data}
            store.append_event("test", event)
            assert store.get_task("test")["events"][-1] == event
    finally:
        store.close()


def test_outbox_fairness():
    async def check():
        out = Outbox()
        out.set_flow({"task_window": 262144, "conn_window": 1048576})
        out.attach(lambda _: None)

        def send(task, size):
            return asyncio.create_task(out.send(task, lambda _: {"type": "task.delta", "data": {"text": "x" * size}}))

        await send("a", 145000)
        waiting = [send("a", 145000), send("a", 8), send("b", 8)]
        await asyncio.sleep(0)
        assert out._task("a")["next"] == 1 and out._task("b")["next"] == 1
        out.ack("a", 1)
        await asyncio.wait_for(asyncio.gather(*waiting), 2)
        assert out._task("a")["next"] == 3

    asyncio.run(check())
