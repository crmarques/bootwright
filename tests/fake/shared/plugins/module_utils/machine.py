"""The way to the machine of a fake clock, for the program and for the module."""
import json
import pathlib
import socket


def order(host, do, path, text=None):
    """Give one order to the machine, and get what the file held before it."""
    with socket.create_connection((host["address"], host["port"]), 5) as line, line.makefile("rw") as channel:
        if channel.readline() != pathlib.Path(host["knownHosts"]).read_text():
            raise OSError("another machine answers")
        channel.write(pathlib.Path(host["privateKey"]).read_text() + json.dumps({"do": do, "path": path, "text": text}) + "\n")
        channel.flush()
        old = json.loads(channel.readline())["text"]
    return old and json.loads(old)
