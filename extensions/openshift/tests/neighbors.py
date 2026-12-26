"""Asks for addresses in a new network namespace that has a second machine: a namespace with a cable to this one.

`test_install.py` starts it with `unshare` and the name of its own namespace, in which this program refuses to run.
"""

import json
import os
import pathlib
import subprocess
import sys
import time

HERE = pathlib.Path(__file__).resolve()
sys.path[:0] = [str(HERE.parents[1]), str(HERE.parents[3] / "runtime")]

from bootwright import run  # noqa: E402
from lib import surroundings  # noqa: E402

OFF = "02:00:5e:00:53:99"  # the MAC address of a machine that is off now


def ip(*words):
    subprocess.run(["ip", *words], check=True)


def main():
    if os.readlink("/proc/self/ns/net") == sys.argv[1]:
        sys.exit("this is not a new network namespace")
    other = subprocess.Popen(["unshare", "--net", "sleep", "60"])
    try:
        while os.readlink("/proc/%d/ns/net" % other.pid) == os.readlink("/proc/self/ns/net"):
            time.sleep(0.02)
        inside = ["nsenter", "--net=/proc/%d/ns/net" % other.pid]
        ip("link", "add", "here", "type", "veth", "peer", "name", "there", "netns", str(other.pid))
        ip("address", "add", "192.0.2.70/26", "dev", "here")
        ip("link", "set", "here", "up")
        for words in ("address add 192.0.2.72/26 dev there", "address add 192.0.2.74/26 dev there",
                      "link set there up"):
            subprocess.run(inside + ["ip"] + words.split(), check=True)
        # Linux waits here for 1.2 seconds, not 8, before it asks the network again.
        for name, value in (("delay_first_probe_time", "1"), ("ucast_solicit", "1"), ("retrans_time_ms", "200")):
            pathlib.Path("/proc/sys/net/ipv4/neigh/here", name).write_text(value)
        for address in ("192.0.2.71", "192.0.2.72"):
            ip("neighbor", "replace", address, "lladdr", OFF, "dev", "here", "nud", "stale")
        surroundings.PING, surroundings.CONNECT = 4, 0.3
        asked = ("192.0.2.71", "192.0.2.72", "192.0.2.73")
        found = dict(zip(asked, run.each(lambda address: surroundings.answers("/usr/bin/ping", address), asked)))
        # A machine that answers no ping.
        subprocess.run(inside + ["sh", "-c", "echo 1 > /proc/sys/net/ipv4/icmp_echo_ignore_all"], check=True)
        surroundings.PING = 1
        found["192.0.2.74"] = surroundings.answers("/usr/bin/ping", "192.0.2.74")
        print(json.dumps(found))
    finally:
        other.kill()


main()
