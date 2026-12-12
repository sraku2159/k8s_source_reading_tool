"""boxagent を呼ぶ小さなクライアント（matrix.py、snapshot.py から使う）。"""
import json
import urllib.request


class Agent:
    def __init__(self, addr, token):
        self.base = f"http://{addr}:7070"
        self.h = {"X-Token": token, "Content-Type": "application/json"}

    def call(self, path, body=None, timeout=400):
        data = json.dumps(body).encode() if body is not None else (b"" if path != "/info" else None)
        req = urllib.request.Request(self.base + path, data=data, headers=self.h,
                                     method="GET" if path == "/info" else "POST")
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return json.load(r)

    def run(self, argv, stdin="", timeout_s=120):
        return self.call("/run", {"argv": argv, "stdin": stdin, "timeout_s": timeout_s}, timeout=timeout_s + 10)
