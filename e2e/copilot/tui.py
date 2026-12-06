#!/usr/bin/env python3
"""Drive the INTERACTIVE Copilot TUI through a pty (stdlib only): start it in DIR, accept the folder-trust dialog, type one line, wait for it
to settle, quit. The raw terminal bytes go to LOG. usage: tui.py LOG DIR [PROMPT]
The environment (BYOK endpoint, isolated HOME/COPILOT_HOME, dummy key) is inherited from run.sh; nothing is printed to stdout."""
import fcntl, os, pty, select, struct, sys, termios, time

log, workdir = sys.argv[1], sys.argv[2]
prompt = (sys.argv[3] if len(sys.argv) > 3 else "do it").encode()
out = open(log, "wb")
pid, fd = pty.fork()
if pid == 0:
    os.chdir(workdir)
    os.execvp("copilot", ["copilot", "--allow-all-tools", "--no-auto-update"])
fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 50, 160, 0, 0))


def pump(sec):
    end = time.time() + sec
    while time.time() < end:
        r, _, _ = select.select([fd], [], [], 0.3)
        if r:
            try:
                d = os.read(fd, 65536)
            except OSError:
                return
            if not d:
                return
            out.write(d)
            out.flush()


pump(8)
os.write(fd, b"\r")  # "Confirm folder trust": 1. Yes (this session only; nothing is remembered)
pump(8)
os.write(fd, prompt + b"\r")
pump(25)
os.write(fd, b"\x03")
pump(1)
os.write(fd, b"\x03")
pump(2)
try:
    os.kill(pid, 9)
except OSError:
    pass
