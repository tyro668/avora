"""ASGI adapter: serves the engine under any ASGI server (uvicorn, hypercorn)
and mounts into FastAPI / Starlette, either wrapping the app or as middleware.
"""
from __future__ import annotations

import asyncio
import contextlib
from typing import Any, Awaitable, Callable, Optional

from ._http import Request, Response

ASGIApp = Callable[[dict, Callable[[], Awaitable[dict]], Callable[[dict], Awaitable[None]]], Awaitable[None]]
MAX_BODY = 48 << 20
MAX_CONTROL_BODY = 16 << 10


def _route_body_limit(method: str, path: str) -> int:
    m = method.upper()
    if m in ("GET", "HEAD"):
        return 0
    if m == "POST" and path in ("/v1/chat/completions", "/v1/messages"):
        return MAX_BODY
    return MAX_CONTROL_BODY


def _too_large_response(path: str) -> Response:
    if path == "/v1/messages":
        body = b'{"type":"error","error":{"type":"invalid_request_error","message":"request body too large","lmbp_code":"PAYLOAD_TOO_LARGE"}}'
        return Response(413, body, "application/json", {"Cache-Control": "no-store"})
    if path.startswith("/v1/"):
        body = b'{"error":{"message":"request body too large","type":"lmbp_error","code":"PAYLOAD_TOO_LARGE"}}'
        return Response(413, body, "application/json", {"Cache-Control": "no-store"})
    body = (b'{"type":"https://avora.dev/problems/payload-too-large","title":"PAYLOAD_TOO_LARGE",'
            b'"status":413,"detail":"request body too large","code":"PAYLOAD_TOO_LARGE"}')
    return Response(413, body, "application/problem+json", {"Cache-Control": "no-store"})


class LMBPASGI:
    """ASGI application for the gateway. With ``app``, paths the gateway does
    not own are passed to it (so it works as a wrapper / middleware)."""

    def __init__(self, engine: Any, app: Optional[ASGIApp] = None):
        self.engine, self.app = engine, app

    async def __call__(self, scope: dict, receive, send) -> None:
        typ = scope["type"]
        if typ == "lifespan":
            if self.app is not None:
                return await self.app(scope, receive, send)
            while True:
                m = await receive()
                if m["type"] == "lifespan.startup":
                    await send({"type": "lifespan.startup.complete"})
                elif m["type"] == "lifespan.shutdown":
                    await send({"type": "lifespan.shutdown.complete"})
                    return
        if typ not in ("http", "websocket") or not self.engine.handles(_path(scope)):
            if self.app is not None:
                return await self.app(scope, receive, send)
            if typ == "http":
                return await Response(404, b'{"error":"not found"}', "application/json", {"Cache-Control": "no-store"}).send_to(Request(scope, receive, send, b""))
            if typ == "websocket":
                await receive()
                await send({"type": "websocket.close", "code": 1008})
            return
        scope = dict(scope, path=_path(scope))
        # Never let last-value header normalization silently change identity or framing.
        singular = {b"origin", b"host", b"authorization", b"content-length", b"x-end-user",
                    b"idempotency-key", b"last-event-id", b"transfer-encoding", b"x-api-key"}
        keys = [k.lower() for k, _ in scope.get("headers", []) if k.lower() in singular]
        if len(keys) != len(set(keys)) or (b"content-length" in keys and b"transfer-encoding" in keys):
            if typ == "websocket":
                await receive()
                return await send({"type": "websocket.close", "code": 1008})
            return await Response(400, b'{"error":"ambiguous headers"}', "application/json", {"Cache-Control": "no-store"}).send_to(Request(scope, receive, send, b""))
        if typ == "websocket":
            return await self._websocket(scope, receive, send)
        return await self._http(scope, receive, send)

    async def _http(self, scope, receive, send):
        # Read the body first, then watch for the client going away: a
        # disconnect cancels the handler, which turns a dropped SSE stream into
        # task.cancel (§7) exactly like the other gateways.
        path = scope.get("path", "/")
        limit = _route_body_limit(scope.get("method", "GET"), path)
        body = bytearray()
        while True:
            m = await receive()
            if m["type"] == "http.disconnect":
                return
            chunk = m.get("body", b"")
            if len(chunk) > limit - len(body):
                return await _too_large_response(path).send_to(Request(scope, receive, send, b""))
            body += chunk
            if not m.get("more_body"):
                break
        req = Request(scope, receive, send, bytes(body))
        handler = asyncio.ensure_future(self.engine.route(req))

        async def watch():
            while True:
                m = await receive()
                if m["type"] == "http.disconnect":
                    handler.cancel()
                    return
        watcher = asyncio.ensure_future(watch())
        try:
            resp = await handler
            if isinstance(resp, Response) and not req.started:
                await resp.send_to(req)
        except asyncio.CancelledError:
            if not handler.cancelled():
                raise
        finally:
            watcher.cancel()
            with contextlib.suppress(asyncio.CancelledError, Exception):
                await watcher

    async def _websocket(self, scope, receive, send):
        req = Request(scope, receive, send)
        resp = await self.engine.route(req)
        if isinstance(resp, Response) and not req.started:
            # Rejected upgrade: an HTTP status and body when the server
            # supports the ASGI websocket.http.response extension, else a
            # close before accept (servers answer 403).
            if "websocket.http.response" in scope.get("extensions", {}):
                hs = [(k.encode("latin-1"), str(v).encode("latin-1")) for k, v in resp.headers.items()]
                await send({"type": "websocket.http.response.start", "status": resp.status, "headers": hs})
                await send({"type": "websocket.http.response.body", "body": resp.body})
            else:
                m = await receive()
                if m["type"] == "websocket.connect":
                    await send({"type": "websocket.close", "code": 1008})


def _path(scope: dict) -> str:
    p, root = scope.get("path", "/"), scope.get("root_path", "")
    return p[len(root):] or "/" if root and p.startswith(root) else p


class LMBPMiddleware:
    """Starlette / FastAPI middleware: ``app.add_middleware(LMBPMiddleware, server=lmbp)``."""

    def __init__(self, app: ASGIApp, server: Any):
        self._inner = LMBPASGI(server.engine, app)

    async def __call__(self, scope, receive, send):
        await self._inner(scope, receive, send)
