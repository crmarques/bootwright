#!/usr/bin/python3 -IB
"""Stands for `ssh`: it reads the configuration file as `ssh -G` does, and runs the command on this host.

The file `plan` in the home folder says how it goes wrong, one word per connection: `breaks2` after 2 seconds, `cut9`
after 9 bytes of output, and `mute2` stands for a network that is silent after 2 seconds. Then `ssh` gives up here, and the
other end does not hear of it. `breaks=2.5` and `mute=2.5` wait until a program with the argument 2.5 runs.
"""
import json
import os
import re
import selectors
import subprocess
import sys
import time

config, name, command = sys.argv[2], sys.argv[3], sys.argv[4]
assert sys.argv[1] == "-F" and len(sys.argv) == 5, sys.argv
control = os.environ["HOME"]
with open(os.path.join(control, "connections"), "a", encoding="utf-8") as stream:
    stream.write(json.dumps({"config": open(config, encoding="utf-8").read(), "command": command}) + "\n")
plan = os.path.join(control, "plan")
words = open(plan, encoding="utf-8").read().split() if os.path.exists(plan) else []
word = words.pop(0) if words else "works"
with open(plan, "w", encoding="utf-8") as stream:
    stream.write(" ".join(words))

SAYS = {
    "refused": "ssh: connect to host 192.0.2.10 port 22: Connection refused",
    "closed": "kex_exchange_identification: Connection closed by remote host\nConnection closed by 192.0.2.10 port 22",
    "denied": "ops@192.0.2.10: Permission denied (publickey).",
    "changed": "@@@\nWARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\nHost key verification failed.",
}
if word in SAYS:
    print(SAYS[word], file=sys.stderr)
    sys.exit(255)
if word == "silent":
    time.sleep(600)
word, until, number = re.fullmatch(r"([a-z]+)(=?)([0-9.]*)", word).groups()


def runs(argument):
    for name in filter(str.isdigit, os.listdir("/proc")):
        try:
            with open("/proc/%s/comm" % name, "rb") as comm, open("/proc/%s/cmdline" % name, "rb") as line:
                if comm.read() == b"sleep\n" and argument.encode() in line.read().split(b"\0"):
                    return True
        except OSError:
            pass
    return False


# The other end has its own session, and stays when the connection breaks. So the pipes go through this process.
far = subprocess.Popen(["/bin/sh", "-c", command], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True)
end = time.monotonic() + (3600 if until else float(number)) if word in ("breaks", "mute") else None
argument, left = number, int(number) if word == "cut" else 1 << 40
ways = selectors.DefaultSelector()
for number, source, target in ((0, 0, far.stdin.fileno()), (1, far.stdout.fileno(), 1), (2, far.stderr.fileno(), 2)):
    ways.register(source, selectors.EVENT_READ, target)
while {1, 2} & {key.data for key in ways.get_map().values()}:
    for key, _ in ways.select(0.05):
        data = os.read(key.fd, 65536)
        if key.data == 1:
            data, left = data[:max(0, left)], left - len(data)
        if data:
            try:
                os.write(key.data, data)
                continue
            except BrokenPipeError:
                pass
        ways.unregister(key.fd)
        if key.fd == 0:
            far.stdin.close()
    if until and runs(argument):
        time.sleep(0.3)
        end = time.monotonic() - 1
    if end and time.monotonic() > end:
        break
if left < 0 or end and time.monotonic() > end:
    if word == "mute" and not os.fork():
        for number in range(3):
            os.close(number)
        far.poll() or time.sleep(60)
        os._exit(0)
    print("client_loop: send disconnect: Broken pipe", file=sys.stderr)
    sys.stderr.flush()
    os._exit(255)
code = far.wait()
sys.exit(code if code >= 0 else 128 - code)
