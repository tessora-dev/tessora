"""Serve only Studio assets with synthetic responses for native VoiceOver checks.
No DB, identity provider, browser automation, credentials or recorded user data.
"""
import json
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

STATIC = Path(__file__).resolve().parents[2] / "internal/transport/studio"
PREFIX = "/v1/namespaces/voice-fixture/"
EDITIONS = [
    dict(title="Maintenance", version=v, selector="maintenance@" + v, digest="fixture")
    for v in ["1.0.0", "1.1.0"]
]


class Studio(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, kind, data, status=200):
        self.send_response(status)
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Security-Policy",
                         "default-src 'self'; frame-ancestors 'none'; base-uri 'none'")
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == PREFIX + "capabilities":
            return self.reply("application/json", b'{"items":[],"packManagement":true}')
        for filename, mime in [("", "text/html"), ("studio.js", "text/javascript"),
                               ("studio.css", "text/css")]:
            if self.path == PREFIX + "studio/" + filename:
                return self.reply(mime, (STATIC / (filename or "index.html")).read_bytes())
        self.send_error(404)

    def do_POST(self):
        if self.path != PREFIX + "registry/packs":
            return self.send_error(404)
        try:
            size = int(self.headers.get("Content-Length", 0))
            if not 0 < size < 1024:
                return self.send_error(400)
            op = json.loads(self.rfile.read(size))["action"]
            if op not in ("status", "preview", "stage", "cancel"):
                return self.send_error(400)
        except (ValueError, KeyError, TypeError):
            return self.send_error(400)
        if op == "preview":
            return self.reply("application/json", b'{"checked":1,"unsupported":0,"broken":0}')
        if op == "stage":
            self.server.pending = EDITIONS[1]["selector"]
        if op == "cancel":
            return self.reply("application/json", b'{"code":"ACCESS_DENIED"}', 403)
        state = dict(active=EDITIONS[0]["selector"], pending=self.server.pending,
                     revision=2 if self.server.pending else 1,
                     action="stage" if self.server.pending else "adopt",
                     actor="fixture", changedAt="2026-12-25T12:00:00Z")
        self.reply("application/json", json.dumps(dict(state=state, editions=EDITIONS)).encode())


if __name__ == "__main__":
    with HTTPServer(("127.0.0.1", 0), Studio) as server:
        server.pending = ""
        print(f"http://127.0.0.1:{server.server_port}{PREFIX}studio/", flush=True)
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass
