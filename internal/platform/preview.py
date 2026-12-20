"""Run inside the workload only. Arguments are separate from this script."""

import http.client
import os
import signal
import socket
import subprocess
import sys
import time
from contextlib import contextmanager


@contextmanager
def process(command):
    child = subprocess.Popen(["sh", "-c", command], start_new_session=True)
    try:
        yield child
    finally:
        # Include descendants such as the server behind an npm script.
        for sig in (signal.SIGTERM, signal.SIGKILL):
            try:
                os.killpg(child.pid, sig)
            except ProcessLookupError:
                break
            if sig == signal.SIGTERM:
                time.sleep(0.1)
                # Reap a stopped leader before signaling any remaining descendants on macOS.
                child.poll()
        child.wait()


def ready(server, host, port, path):
    deadline = time.monotonic() + 20
    last = "no response"
    while time.monotonic() < deadline:
        if server.poll() is not None:
            sys.exit(f"Preview server exited before readiness (exit {server.returncode})")
        conn = http.client.HTTPConnection(host, port, timeout=1)
        try:
            conn.request("GET", path)
            status = conn.getresponse().status
            if 200 <= status < 300:
                print(f"Preview ready: {os.environ['PREVIEW_URL']}{path} (HTTP {status})",
                      flush=True)
                return
            last = f"HTTP {status}"
        except (OSError, http.client.HTTPException) as exc:
            last = str(exc)
        finally:
            conn.close()
        time.sleep(0.2)
    sys.exit(f"Preview readiness timed out for {path} ({last})")


def terminate(signum, frame):
    sys.exit(128 + signum)


def main(start, check, path, timeout):
    signal.signal(signal.SIGTERM, terminate)
    host = "127.0.0.1"
    with socket.socket() as sock:
        sock.bind((host, 0))
        port = sock.getsockname()[1]
    os.environ.update(HOST=host, PORT=str(port), PREVIEW_URL=f"http://{host}:{port}")
    for key in ("NO_PROXY", "no_proxy"):
        os.environ[key] = ",".join(filter(None, (os.getenv(key), host)))

    # Leave the outer shell deadline enough time to tear down both groups.
    deadline = time.monotonic() + int(timeout) - 5
    with process(start) as server:
        ready(server, host, port, path)
        with process(check) as validator:
            while validator.poll() is None:
                if time.monotonic() >= deadline:
                    sys.exit("Preview validation timed out")
                if server.poll() is not None:
                    sys.exit(f"Preview server stopped during validation (exit {server.returncode})")
                time.sleep(0.05)
            return validator.returncode


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:]))
