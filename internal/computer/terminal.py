# Runs only inside the workload. Control messages on the Exec stdin keep a
# PTY resize, SSH input EOF and loss of the owner connection distinct.
import errno
import fcntl
import os
import pty
import select
import signal
import struct
import sys
import termios


def resize(fd, cols, rows):
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))


def write(fd, data):
    while data:
        data = data[os.write(fd, data):]


def kill_jobs(pid, master):
    # The shell may have placed its foreground job in another process
    # group. Only signal groups belonging to this guest shell's session.
    if master is not None:
        try:
            foreground = os.tcgetpgrp(master)
            if foreground > 0 and os.getsid(foreground) == pid:
                os.killpg(foreground, signal.SIGKILL)
        except OSError:
            pass
    try:
        os.killpg(pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    # Covers disconnect before the child has completed setsid(). The PID
    # cannot have been reused because this is its parent's first waitpid.
    try:
        os.kill(pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    return os.waitpid(pid, 0)[1]


def forward(pid, master, sink):
    data = bytearray()
    pending = bytearray()
    eof = False
    if master is not None:
        resize(master, int(sys.argv[1]), int(sys.argv[2]))
    os.set_blocking(sink, False)
    while True:
        # Do not reap until after cleanup. A job holding an inherited FD
        # open must not keep a completed shell's Exec alive indefinitely.
        exited = os.waitid(os.P_PID, pid, os.WEXITED | os.WNOHANG | os.WNOWAIT)
        if eof and not pending and sink is not None:
            os.close(sink)
            sink = None
        inputs = [0] if master is None else [0, master]
        ready, writable, _ = select.select(
            inputs, [sink] if pending else [], [], 0 if exited else 0.2
        )
        if master in ready:
            try:
                output = os.read(master, 16384)
            except OSError as ex:
                if ex.errno == errno.EIO:
                    return
                raise
            if not output:
                return
            write(1, output)
        elif exited:
            return
        if writable:
            try:
                del pending[:os.write(sink, pending)]
            except BrokenPipeError:
                pending.clear()
                eof = True
        if 0 in ready:
            chunk = os.read(0, 16384)
            if not chunk:
                return
            data.extend(chunk)
            while len(data) >= 2:
                size = int.from_bytes(data[:2], "big")
                end = 2 + (size or 4)
                if len(data) < end:
                    break
                if size:
                    if not eof:
                        pending.extend(data[2:end])
                        if len(pending) > 1 << 20:
                            return
                elif master is not None:
                    resize(master, *struct.unpack(">HH", data[2:end]))
                else:
                    eof = True
                del data[:end]


os.makedirs(os.environ["HOME"], mode=0o700, exist_ok=True)
if sys.argv[1] == "0":
    # Read the exec command from its own frame. A partial frame is never
    # executed, even if the connection closes during start.
    stdin = os.fdopen(0, "rb", buffering=0, closefd=False)
    prefix = stdin.read(2)
    if len(prefix) != 2:
        sys.exit(1)
    size = int.from_bytes(prefix, "big")
    command = b""
    while len(command) < size:
        chunk = stdin.read(size - len(command))
        if not chunk:
            sys.exit(1)
        command += chunk

    master = None
    source, sink = os.pipe()
    pid = os.fork()
    if pid == 0:
        os.setsid()
        os.dup2(source, 0)
        os.execv("/bin/sh", ["sh", "-c", command])
    os.close(source)
else:
    pid, master = pty.fork()
    if pid == 0:
        os.execv("/bin/sh", ["sh", "-i"])
    sink = master

try:
    forward(pid, master, sink)
finally:
    status = kill_jobs(pid, master)
    if master is not None:
        os.close(master)
if master is None:
    code = os.waitstatus_to_exitcode(status)
    sys.exit(code if code >= 0 else 128 - code)
