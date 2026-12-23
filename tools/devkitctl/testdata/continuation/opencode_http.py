"""Local OpenCode HTTP transport for the continuation fixture."""
import base64
import json
import time
import urllib.request


class OpenCode:
    def __init__(self, port, password):
        self.url = f"http://127.0.0.1:{port}"
        credentials = base64.b64encode(("opencode:" + password).encode()).decode()
        self.headers = {"Authorization": "Basic " + credentials, "Content-Type": "application/json"}
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def open(self, path, data=None, timeout=30):
        body = None if data is None else json.dumps(data).encode()
        request = urllib.request.Request(self.url + path, body, headers=self.headers)
        return self.opener.open(request, timeout=timeout)

    def json(self, path, data=None):
        with self.open(path, data) as response:
            return json.loads(response.read() or "null")


def wait_for_server(client, process, timeout=35):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if process.poll() is not None:
            raise RuntimeError(f"OpenCode exited with {process.returncode}")
        try:
            return client.json("/global/health")
        except OSError:
            time.sleep(0.10)
    raise RuntimeError("OpenCode health check timed out")
