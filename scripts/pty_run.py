#!/usr/bin/env python3
"""Run a TUI program under a real pty with scripted input.

Handles the terminal queries that make bubbletea/termenv "swallow" input
when unanswered:
  * DSR   \\x1b[6n            -> \\x1b[1;1R
  * OSC 11 \\x1b]11;?...      -> black background report

Script syntax (one step per line):
  --- [secs]        pause (default 3s before first input, 0.8 between steps)
  type:TEXT         send TEXT followed by CR
  key:NAME          send a named key: enter esc up down left right tab
                    backspace ctrl-c ctrl-n ctrl-w ctrl-q ctrl-s pgup pgdn end home
  raw:TEXT          send TEXT with \\x.. escapes interpreted
  @BYTES            same as raw:

Usage:
  pty_run.py [--script FILE] [--expect RE]... [--timeout SECS]
             [--interval SECS] [--out FILE] -- cmd args...
Exit code: 0 when every --expect pattern matched, 1 otherwise.
"""
import argparse
import fcntl
import os
import pty
import re
import select
import signal
import struct
import sys
import termios
import time

NAMED_KEYS = {
    "enter": b"\r",
    "cr": b"\r",
    "esc": b"\x1b",
    "up": b"\x1b[A",
    "down": b"\x1b[B",
    "right": b"\x1b[C",
    "left": b"\x1b[D",
    "tab": b"\t",
    "backtab": b"\x1b[Z",
    "backspace": b"\x7f",
    "ctrl-c": b"\x03",
    "ctrl-n": b"\x0e",
    "ctrl-w": b"\x17",
    "ctrl-q": b"\x11",
    "ctrl-s": b"\x13",
    "ctrl-a": b"\x01",
    "ctrl-e": b"\x05",
    "ctrl-r": b"\x12",
    "ctrl+r": b"\x12",
    "ctrl-t": b"\x14",
    "ctrl+t": b"\x14",
    # ctrl+number where a terminal sends a control byte (ctrl+1 sends
    # nothing at all, ctrl+3 is plain esc); alt+number works everywhere
    "ctrl+4": b"\x1c",
    "alt+1": b"\x1b1",
    "alt+4": b"\x1b4",
    "alt+5": b"\x1b5",
    "alt+6": b"\x1b6",
    "ctrl-left": b"\x1b[1;5D",
    "ctrl-right": b"\x1b[1;5C",
    "ctrl-up": b"\x1b[1;5A",
    "ctrl-down": b"\x1b[1;5B",
    "shift-up": b"\x1b[1;2A",
    "shift-down": b"\x1b[1;2B",
    "pgup": b"\x1b[5~",
    "pgdn": b"\x1b[6~",
    "home": b"\x1b[H",
    "end": b"\x1b[F",
    "space": b" ",
    "shift-tab": b"\x1b[Z",
}


def decode(s: str) -> bytes:
    return s.encode("utf-8").decode("unicode_escape").encode("latin1")


def parse_script(path):
    steps = []
    with open(path, "r", encoding="utf-8") as f:
        for raw in f:
            line = raw.rstrip("\n")
            if not line.strip() or line.lstrip().startswith("#"):
                continue
            if line.startswith("---"):
                arg = line[3:].strip()
                steps.append(("pause", float(arg) if arg else 3.0))
            elif line.startswith("type:"):
                steps.append(("type", line[5:].encode("utf-8") + b"\r"))
            elif line.startswith("key:"):
                original = line[4:].strip()
                name = original.lower()
                if name in NAMED_KEYS:
                    steps.append(("send", NAMED_KEYS[name]))
                elif len(original) == 1:
                    # single character, e.g. key:h or key:?
                    steps.append(("send", original.encode("utf-8")))
                else:
                    raise SystemExit(f"unknown key: {name}")
            elif line.startswith("raw:"):
                steps.append(("send", decode(line[4:])))
            elif line.startswith("@"):
                steps.append(("send", decode(line[1:])))
            else:
                raise SystemExit(f"bad script line: {line}")
    return steps


def set_winsize(fd, rows, cols):
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))


def drain(fd, buf, deadline):
    """Read available output until deadline; answer terminal queries."""
    while True:
        remaining = deadline - time.time()
        if remaining <= 0:
            return
        r, _, _ = select.select([fd], [], [], min(remaining, 0.2))
        if not r:
            continue
        try:
            data = os.read(fd, 65536)
        except OSError:
            return
        if not data:
            return
        buf.append(data)
        if b"\x1b[6n" in data:
            os.write(fd, b"\x1b[1;1R")
        if b"\x1b]11;" in data and b"?" in data:
            os.write(fd, b"\x1b]11;rgb:0000/0000/0000\x1b\\")
        if b"\x1b[?u" in data or b"\x1b[c" in data:
            os.write(fd, b"\x1b[?62;c")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--script")
    ap.add_argument("--expect", action="append", default=[])
    ap.add_argument("--timeout", type=float, default=20.0)
    ap.add_argument("--interval", type=float, default=0.8)
    ap.add_argument("--first-wait", type=float, default=1.5)
    ap.add_argument("--rows", type=int, default=40)
    ap.add_argument("--cols", type=int, default=120)
    ap.add_argument("--out", default=None)
    ap.add_argument("cmd", nargs=argparse.REMAINDER)
    args = ap.parse_args()

    cmd = args.cmd
    if cmd and cmd[0] == "--":
        cmd = cmd[1:]
    if not cmd:
        raise SystemExit("no command given")

    steps = parse_script(args.script) if args.script else []

    pid, fd = pty.fork()
    if pid == 0:
        os.environ["TERM"] = "xterm-256color"
        os.environ.pop("COLORTERM", None)
        try:
            os.execvp(cmd[0], cmd)
        except Exception as exc:  # noqa: BLE001
            os.write(2, f"exec failed: {exc}\n".encode())
            os._exit(127)

    set_winsize(fd, args.rows, args.cols)
    buf = []
    start = time.time()
    drain(fd, buf, start + args.first_wait)

    try:
        for kind, val in steps:
            if kind == "pause":
                drain(fd, buf, time.time() + val)
                continue
            os.write(fd, val)
            drain(fd, buf, time.time() + args.interval)
        # Final drain until the child exits or the timeout hits.
        while time.time() - start < args.timeout:
            r, _, _ = select.select([fd], [], [], 0.2)
            if r:
                try:
                    data = os.read(fd, 65536)
                except OSError:
                    break
                if not data:
                    break
                buf.append(data)
                if b"\x1b[6n" in data:
                    os.write(fd, b"\x1b[1;1R")
                continue
            wp, status = os.waitpid(pid, os.WNOHANG)
            if wp == pid:
                break
    finally:
        try:
            os.kill(pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        try:
            os.waitpid(pid, 0)
        except ChildProcessError:
            pass

    output = b"".join(buf)
    text = output.decode("utf-8", "replace")
    out_path = args.out or "/tmp/opencode/pty-last.log"
    with open(out_path, "wb") as f:
        f.write(output)

    ok = True
    for pattern in args.expect:
        if not re.search(pattern, text, re.MULTILINE):
            print(f"MISSING: {pattern}", file=sys.stderr)
            ok = False
    if ok:
        print(f"OK ({len(output)} bytes captured -> {out_path})")
    else:
        print(f"FAILED (output -> {out_path})", file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
