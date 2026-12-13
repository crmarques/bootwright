"""A best-effort projection of the active cephadm bootstrap's console log.

Native bytes never leave the worker through this feed. The existing SSH call
carries a fixed vocabulary on stderr, separate from its JSON result on stdout.
"""

from __future__ import annotations

import os
import select

PREFIX = b"bootwright-ceph-bootstrap:"
# Match console messages from cephadm's bootstrap logger, never copy their text.
MESSAGES = {
    b"Verifying podman|docker is present...": b"checking-runtime",
    b"Creating initial keys...": b"creating-keys",
    b"Creating mon...": b"creating-monitor",
    b"Waiting for mon...": b"waiting-monitor",
    b"Waiting for mgr...": b"waiting-manager",
    b"Waiting for the mgr to restart...": b"restarting-manager",
    b"Bootstrap complete.": b"bootstrap-complete",
}
TOKENS = frozenset(MESSAGES.values()) | {b"started"}
MAX_LINE = 512
TAG_BYTES = 16
WIRE_BUDGET = sum(len(PREFIX) + TAG_BYTES + 1 + len(token) + 1 for token in TOKENS)


def prefix(tag):
    return PREFIX + tag.encode("ascii") + b":"


class Projection:
    """Split each pipe independently and report each known token at most once."""

    def __init__(self, classify, publish):
        self.classify, self.publish = classify, publish
        self.pending = [b"", b""]
        self.sent = set()

    def report(self, token):
        if token in TOKENS and token not in self.sent:
            self.sent.add(token)
            try:
                self.publish(token)
            except (OSError, ValueError):
                # Presentation does not change the native command's result.
                pass

    def __call__(self, is_stderr, chunk):
        parts = chunk.split(b"\n")
        for index, part in enumerate(parts):
            prior = self.pending[is_stderr]
            line = prior + part if prior is not None and len(prior) + len(part) <= MAX_LINE else None
            if index + 1 == len(parts):
                self.pending[is_stderr] = line
            else:
                self.pending[is_stderr] = b""
                if line is not None:
                    self.report(self.classify(is_stderr, line.rstrip(b"\r")))


def source(descriptor, tag):
    frame = prefix(tag)

    def publish(token):
        # Write only one small frame, and drop it if the SSH pipe is not writable.
        if select.select([], [descriptor], [], 0)[1]:
            os.write(descriptor, frame + token + b"\n")
    return Projection(lambda unused_pipe, line: MESSAGES.get(line), publish)


def relay(report, tag):
    frame = prefix(tag)

    def classify(is_stderr, line):
        if is_stderr and line.startswith(frame):
            return line[len(frame):]
        return None

    return Projection(classify, lambda token: report(token.decode("ascii")))
