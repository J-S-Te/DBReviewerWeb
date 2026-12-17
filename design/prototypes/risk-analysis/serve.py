#!/usr/bin/env python3
"""风险分析板块设计稿的本地静态服务（禁用缓存，刷新即最新）。"""
import http.server
import socketserver
import os

PORT = 8422
ROOT = os.path.dirname(os.path.abspath(__file__))


class NoCacheHandler(http.server.SimpleHTTPRequestHandler):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, directory=ROOT, **kwargs)

    def end_headers(self):
        self.send_header("Cache-Control", "no-store")
        super().end_headers()


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True


with Server(("127.0.0.1", PORT), NoCacheHandler) as httpd:
    print(f"serving at http://127.0.0.1:{PORT}/")
    httpd.serve_forever()
