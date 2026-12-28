"""The first process of the lab, in namespaces of its own: the network, the names, the time, the Satellite, the Git server
and the hardware controllers. When it ends, the kernel ends every process of the lab."""

import os
import signal
import subprocess
import sys
import time

from place import (APPS, DNS, DOMAIN, GATEWAY, GATEWAY_OF_NODE, GIT, HOME, HOSTS, MACHINES, NAMES, NODE, OUTSIDE,
                   PULL_SECRET, REGISTRY, SATELLITE, TIME)
from vm import tap

LOGS = HOME / "logs"
HERE = os.path.dirname(os.path.abspath(__file__))
# `pasta` gives the lab this device. Only the controller and the hosts get through it, and only to public web servers.
WAY_OUT, FORWARDER = "outside", "198.51.100.53"
RULES = """
table ip lab {
  chain forward {
    type filter hook forward priority 0; policy drop;
    iifname "lab" oifname "lab" accept
    ct state established,related accept
    ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12 } drop
    ip daddr { 192.168.0.0/16, 224.0.0.0/3 } drop
    iifname "lab" oifname "outside" tcp dport 443 accept
  }
  chain leave {
    type nat hook postrouting priority 100;
    oifname "outside" masquerade
  }
}
"""


def do(*words, **more):
    subprocess.run([str(word) for word in words], check=True, **more)


def network():
    do("ip", "link", "set", "lo", "up")
    do("ip", "link", "add", "lab", "type", "bridge")
    for address in [GATEWAY, GATEWAY_OF_NODE, DNS, TIME, SATELLITE, GIT, REGISTRY] + [NAMES["bmc-" + name] for name in HOSTS]:
        do("ip", "address", "add", address + "/24", "dev", "lab")
    do("ip", "link", "set", "lab", "up")
    for name, machine in MACHINES.items():
        for number in range(1, len(machine["nics"]) + 1):
            do("ip", "tuntap", "add", tap(name, number), "mode", "tap")
    # Both networks are on one bridge. Without redirects, their machines really go through the router.
    for name, value in (("ip_forward", "1"), ("conf/all/send_redirects", "0"), ("conf/lab/send_redirects", "0")):
        with open("/proc/sys/net/ipv4/" + name, "w") as file:
            file.write(value)
    do("nft", "-f", "-", input=RULES, text=True)


def names():
    """The programs of the lab ask only the name server of the lab."""
    for name, text in (("resolv.conf", "nameserver %s\n" % DNS),
                       ("nsswitch.conf", "passwd: files\ngroup: files\nhosts: files dns\n")):
        (HOME / "run" / name).write_text(text)
        do("mount", "--bind", HOME / "run" / name, "/etc/" + name)


def begin(name, *words):
    with open(LOGS / (name + ".log"), "a") as log:
        subprocess.Popen([str(word) for word in words], stdout=log, stderr=log, stdin=subprocess.DEVNULL, cwd="/")


def main():
    LOGS.mkdir(parents=True, exist_ok=True)
    network()
    names()
    begin("dns", "dnsmasq", "--no-daemon", "--log-queries", "--conf-file=/dev/null", "--no-resolv", "--no-hosts",
          "--bind-interfaces", "--listen-address=" + DNS, "--local=/%s/" % DOMAIN,
          *["--host-record=%s.%s,%s" % (name, DOMAIN, address) for name, address in NAMES.items()],
          "--address=/%s.%s/%s" % (APPS, DOMAIN, NODE),
          *["--server=/%s/%s" % (name, FORWARDER) for name in OUTSIDE])
    (HOME / "run/chrony.conf").write_text("local stratum 5\nallow 192.0.2.0/24\nallow 203.0.113.0/24\nbindaddress %s\ncmdport 0\nuser root\n"
                                          "pidfile /\n" % TIME)
    begin("time", "chronyd", "-d", "-x", "-f", HOME / "run/chrony.conf")
    begin("satellite", sys.executable, "-B", HERE + "/satellite.py")
    begin("git", sys.executable, "-B", HERE + "/gitserver.py")
    if PULL_SECRET.exists():
        begin("cache", sys.executable, "-B", HERE + "/cache.py")
    begin("bmc", sys.executable, "-B", HERE + "/bmc.py")
    (HOME / "run/inside").write_text("ready\n")
    signal.signal(signal.SIGCHLD, signal.SIG_IGN)  # nobody has to collect the processes that end
    while True:
        time.sleep(3600)


if __name__ == "__main__":
    main()
