#!/usr/bin/python3 -I
"""A workload-local X display with a framed connection over SDK Exec stdio.

The entire computer is a single trust boundary. Chromium's control socket is
on loopback inside it. The desktop has no listener outside that boundary.
"""
import base64
import fcntl
import io
import json
import os
from pathlib import Path
import re
import select
import struct
import subprocess
import sys
import time
from urllib.request import ProxyHandler, build_opener
from urllib.parse import urlsplit

from PIL import ImageGrab
from Xlib import X, XK, display
from Xlib.ext import xtest
import websocket

HOME = Path("/tmp/home")
PROFILE = HOME / "chromium"
WINDOWS = HOME / ".windows"
os.environ.update(HOME=str(HOME), DISPLAY=":99", XDG_RUNTIME_DIR="/tmp/runtime")
os.umask(0o077)


def spawn(*argv):
    # Detach the display, window manager and browser from individual viewers.
    return subprocess.Popen(argv, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                            stderr=subprocess.DEVNULL, start_new_session=True)


def wait_ready(process, connect):
    for _ in range(100):
        try:
            return connect()
        except (OSError, ValueError, IndexError, websocket.WebSocketException):
            if process.poll() is not None:
                break
            time.sleep(0.05)
    raise RuntimeError("Display or browser startup failed")


def xserver():
    def ready():
        if not Path("/tmp/.X11-unix/X99").is_socket():
            raise OSError
        return display.Display(":99")

    try:
        return ready()
    except OSError:
        server = spawn("Xvfb", ":99", "-screen", "0", "1280x800x24",
                       "-nolisten", "tcp", "-noreset")
        dpy = wait_ready(server, ready)
        spawn("openbox", "--sm-disable")
        spawn("xterm", "-fa", "DejaVu Sans Mono", "-fs", "12",
              "-bg", "#142233", "-fg", "#e4edf8", "-geometry", "90x30+40+40")
        return dpy


def endpoint():
    lines = (PROFILE / "DevToolsActivePort").read_text().splitlines()
    return "127.0.0.1:" + str(int(lines[0]))


def pages():
    with build_opener(ProxyHandler({})).open("http://" + endpoint() + "/json/list", timeout=2) as res:
        return [p for p in json.load(res) if p["type"] == "page"]


def cdp(method, params=None, target=None):
    if target:
        path = "/devtools/page/" + target
    else:
        path = (PROFILE / "DevToolsActivePort").read_text().splitlines()[1]
    sock = websocket.create_connection("ws://" + endpoint() + path, timeout=5,
                                       suppress_origin=True, http_no_proxy=["127.0.0.1"])
    try:
        sock.send(json.dumps(dict(id=1, method=method, params=params or {})))
        while True:
            result = json.loads(sock.recv())
            if result.get("id") == 1:
                if "error" in result:
                    raise RuntimeError("Chromium refused " + method)
                return result["result"]
    finally:
        sock.close()


def chromium(tab):
    try:
        opened = pages()
    except (OSError, ValueError, IndexError):
        # Chromium drops a transient CDP download setting when that client
        # disconnects. Set the private profile's default before its first run.
        prefs = PROFILE / "Default" / "Preferences"
        if not prefs.exists():
            prefs.parent.mkdir(parents=True, exist_ok=True)
            prefs.write_text(json.dumps({"download": {"default_directory": "/work",
                                                      "prompt_for_download": False}}))
        browser = spawn("chromium", "--no-sandbox", "--disable-dev-shm-usage",
                        "--disable-gpu", "--disable-background-networking",
                        "--no-first-run", "--no-default-browser-check",
                        "--disable-sync", "--disable-extensions", "--disable-breakpad",
                        "--user-data-dir=" + str(PROFILE), "--remote-debugging-port=0",
                        "--remote-debugging-address=127.0.0.1", "--start-maximized", "about:blank")
        opened = wait_ready(browser, pages)
    if tab is None and opened:
        return opened[0]["id"]

    # A workbench tab reselects its own window on reconnect. The first user
    # opening Browser can also pick up the window a CLI command opened.
    ids = [p["id"] for p in opened]
    slots = json.loads(WINDOWS.read_text()) if WINDOWS.exists() else {}
    slots = {k: v for k, v in slots.items() if v in ids}
    if tab not in slots:
        if len(slots) >= 8:
            raise RuntimeError("Close a browser window before opening another")
        if not slots and ids:
            target = ids[0]
        else:
            target = cdp("Target.createTarget", dict(url="about:blank", newWindow=True))["targetId"]
        if tab is not None:
            slots[tab] = target
            WINDOWS.write_text(json.dumps(slots))
    else:
        target = slots[tab]
    cdp("Target.activateTarget", dict(targetId=target))
    return target


def cli(args, current):
    if args[:1] == ["--tab"]:
        current = args[1]
        if current not in [p["id"] for p in pages()]:
            raise ValueError("No such page")
        args = args[2:]
    match args:
        case ["tabs"]:
            print(json.dumps([{"id": p["id"], "title": p["title"]} for p in pages()]))
        case ["open", url] if urlsplit(url).scheme in ("http", "https"):
            result = cdp("Page.navigate", dict(url=url), current)
            if result.get("errorText"):
                raise RuntimeError("Navigation failed")
            print(current)
        case ["screenshot", path]:
            result = cdp("Page.captureScreenshot", {"format": "png"}, current)
            Path(path).write_bytes(base64.b64decode(result["data"]))
        case ["snapshot"]:
            value = cdp("Runtime.evaluate", {
                "expression": "document.body.innerText.slice(0,16000)",
            }, current)
            print(value["result"].get("value", ""))
        case ["click", selector] | ["type", selector, _]:
            action = "click" if args[0] == "click" else "focus"
            expression = "document.querySelector(" + json.dumps(selector) + ")." + action + "()"
            result = cdp("Runtime.evaluate", {"expression": expression}, current)
            if "exceptionDetails" in result:
                raise ValueError("Element not available")
            if action == "focus":
                cdp("Input.insertText", {"text": args[2]}, current)
        case _:
            raise ValueError("browser [--tab ID] tabs|open URL|snapshot|screenshot FILE|click CSS|type CSS TEXT")


KEYS = {"Enter": "Return", "Backspace": "BackSpace", "Shift": "Shift_L",
        "Control": "Control_L", "Alt": "Alt_L", "Meta": "Super_L", "Escape": "Escape",
        "PageUp": "Prior", "PageDown": "Next", "CapsLock": "Caps_Lock"}


def event(dpy, msg, pressed):
    kind = msg["type"]
    if kind == "wheel":
        button = 4 if msg["deltaY"] < 0 else 5
        xtest.fake_input(dpy, X.ButtonPress, button)
        xtest.fake_input(dpy, X.ButtonRelease, button)
    elif kind in ("down", "up", "move"):
        xtest.fake_input(dpy, X.MotionNotify, x=msg.get("x", 0), y=msg.get("y", 0))
        if kind != "move":
            press(dpy, pressed, X.ButtonRelease, msg.get("button", 0) + 1, kind == "down")
    elif kind in ("keydown", "keyup"):
        key = msg["key"]
        symbol = ord(key) if len(key) == 1 else XK.string_to_keysym(KEYS.get(key, key.removeprefix("Arrow")))
        code = dpy.keysym_to_keycode(symbol)
        if code:
            press(dpy, pressed, X.KeyRelease, code, kind == "keydown")
    dpy.flush()


def press(dpy, pressed, release, code, down):
    if down:
        pressed.add((release, code))
    else:
        pressed.discard((release, code))
    xtest.fake_input(dpy, release - 1 if down else release, code)


def stream(dpy, target):
    pending, pressed = b"", set()
    due = 0
    try:
        while True:
            if time.monotonic() >= due:
                due = time.monotonic() + 0.125
                data = io.BytesIO()
                ImageGrab.grab(xdisplay=":99").save(data, format="JPEG", quality=78)
                frame = data.getbuffer()
                sys.stdout.buffer.write(struct.pack(">I", len(frame)))
                sys.stdout.buffer.write(frame)
                sys.stdout.buffer.flush()
            if select.select([0], [], [], max(0, due - time.monotonic()))[0]:
                block = os.read(0, 8192)
                if not block:
                    return
                pending += block
                while b"\n" in pending:
                    line, pending = pending.split(b"\n", 1)
                    msg = json.loads(line)
                    if msg["type"] == "close":
                        if target:
                            cdp("Target.closeTarget", dict(targetId=target))
                        return
                    event(dpy, msg, pressed)
                if len(pending) > 1024:
                    return
    finally:
        for release, code in pressed:
            xtest.fake_input(dpy, release, code)
        dpy.flush()


def main():
    HOME.mkdir(exist_ok=True)
    Path("/tmp/runtime").mkdir(exist_ok=True)
    command = Path(sys.argv[0]).name == "browser"
    with (HOME / ".display-lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        dpy = xserver()
        if command:
            cli(sys.argv[1:], chromium(None))
            return
        kind, tab = sys.argv[1:]
        if not re.fullmatch(r"[A-Za-z0-9_-]{1,64}", tab):
            raise ValueError("Invalid tab")
        target = chromium(tab) if kind == "browser" else None
    stream(dpy, target)


if __name__ == "__main__":
    main()
