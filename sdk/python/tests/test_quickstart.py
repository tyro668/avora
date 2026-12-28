"""Exercise the first, SDK-only path in the public SaaS guide, without rewriting it."""
import asyncio
import pathlib
import re
import secrets

import pytest

from conftest import issuer
from simdevice import connect, finish_pairing, start_pairing


async def test_quickstart(serve_app, monkeypatch):
    guide = pathlib.Path(__file__).resolve().parents[3] / "docs/saas-quickstart.md"
    sample = re.search(r"^```python\n(.*?)^```", guide.read_text(encoding="utf-8"), re.M | re.S)
    monkeypatch.setenv("AVORA_ORIGIN", issuer())
    monkeypatch.setenv("TENANT_API_KEY", secrets.token_urlsafe(32))
    demo = {}
    exec(compile(sample.group(1), str(guide), "exec"), demo)
    user = "alice"
    try:
        async with serve_app(demo["app"]) as base:
            assert demo["pair_link"]().startswith("lmbp://pair?")
            key, auth = await start_pairing(base, "acme", "My desktop")
            code = auth["user_code"]
            name, fingerprint = demo["preview"](user, code)
            assert name == "My desktop" and fingerprint
            with pytest.raises(ValueError):
                demo["approve"](user, code, "")
            assert demo["approve"](user, code, fingerprint).status == "approved"
            assert await demo["choices"](user) == []
            tok = await finish_pairing(base, key, auth)
            ws, loop = await connect(base, key, tok, models=("team/a/b",))
            try:
                for _ in range(100):
                    choices = await demo["choices"](user)
                    if choices:
                        break
                    await asyncio.sleep(0.02)
                (selected,) = choices
                assert await demo["choices"]("bob") == []
                with pytest.raises(LookupError):
                    await demo["ask"]("bob", selected["id"], "hello")
                with pytest.raises(LookupError):
                    await demo["ask"](user, "stale", "hello")
                assert await demo["ask"](user, selected["id"], "hello") == "echo: hello"
            finally:
                await ws.close()
                loop.cancel()
                await asyncio.gather(loop, return_exceptions=True)
    finally:
        demo["avora"].close()
        demo["avora"].store.close()
