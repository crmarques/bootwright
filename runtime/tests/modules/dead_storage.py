"""Shows what `guard` does with a process that waits in the kernel for storage that never answers: nobody can end that.

    unshare --user --map-root-user --mount python3 -I dead_storage.py <guard.py> <an empty folder>
"""

import ctypes
import json
import os
import pathlib
import struct
import subprocess
import sys
import threading

INIT = 26  # the only request of the kernel that gets an answer


def serve(device):
    while True:
        try:
            data = os.read(device, 1 << 18)
        except OSError:
            return
        _, kind, number = struct.unpack_from("<IIQ", data)
        if kind == INIT:
            body = struct.pack("<IIIIHHIIHHI28x", 7, 31, 65536, 0, 12, 9, 65536, 1, 16, 0, 0)
            os.write(device, struct.pack("<IiQ", 16 + len(body), 0, number) + body)


def guard(argv):
    settings = {"silence": 0, "grace": 0.5, "alone": 0.2, "limit": 5, "mark": "mark", "place": str(folder / "place"),
                "context": "context", "command": "1.1"}
    about = json.dumps({"argv": argv, "input": 0}).encode()
    # Its end is not that of the input here, so this has to stay open.
    process = subprocess.Popen([sys.executable, "-I", sys.argv[1], json.dumps(settings)], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                               stderr=subprocess.PIPE)
    process.stdin.write(b"%d\n%s" % (len(about), about))
    process.stdin.flush()
    code = process.wait()
    return [code, process.stdout.read().decode(), process.stderr.read().decode()]


folder = pathlib.Path(sys.argv[2])
storage = folder / "storage"
storage.mkdir()
device = os.open("/dev/fuse", os.O_RDWR)
libc = ctypes.CDLL(None, use_errno=True)
if libc.mount(b"dead", str(storage).encode(), b"fuse", 0, b"fd=%d,rootmode=40000,user_id=0,group_id=0" % device):
    sys.exit("mount: " + os.strerror(ctypes.get_errno()))
threading.Thread(target=serve, args=(device,), daemon=True).start()
found = [guard(["sh", "-c", "stat %s/x > /dev/null 2>&1 & echo first" % storage]), guard(["echo", "second"])]
# Like a restart of the machine: now the kernel ends every request.
libc.umount2(str(storage).encode(), 1)
found.append(guard(["echo", "third"]))
print(json.dumps(found))
