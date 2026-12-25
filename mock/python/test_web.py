import os
import unittest

import httpx

import gateway as G
from lmbp_server import LMBPServer

ISSUER = "http://127.0.0.1:22223"
WEB = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "web")


class ChatUITest(unittest.IsolatedAsyncioTestCase):
    async def get(self, lmbp, path):
        async with httpx.AsyncClient(transport=httpx.ASGITransport(app=lmbp.asgi()), base_url=ISSUER) as c:
            return await c.get(path)

    async def test_served_with_csp(self):
        lmbp = LMBPServer([], issuer=ISSUER, chat_ui_dir=WEB, log=lambda *a: None)
        for path, ctype in [("/", "text/html"), ("/chat", "text/html"), ("/chat/chat.js", "text/javascript"), ("/chat/qrcode.js", "text/javascript")]:
            r = await self.get(lmbp, path)
            self.assertEqual(r.status_code, 200, path)
            self.assertTrue(r.headers["Content-Type"].startswith(ctype), path)
            self.assertEqual(r.headers["Content-Security-Policy"], G.WEB_CSP)

    async def test_disabled(self):
        self.assertEqual((await self.get(LMBPServer([], issuer=ISSUER, log=lambda *a: None), "/chat")).status_code, 404)


if __name__ == "__main__":
    unittest.main()
