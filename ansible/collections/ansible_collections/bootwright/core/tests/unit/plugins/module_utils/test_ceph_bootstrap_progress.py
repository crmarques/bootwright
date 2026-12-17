"""Ceph progress is live, bounded, and never echoes native lines."""

from __future__ import annotations

import os
import sys

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, ceph_bootstrap_progress as progress
from ansible_collections.bootwright.core.plugins.module_utils import controller_channel

TAG = "0123456789abcdef"


def test_bootstrap_progress_crosses_each_boundary_before_the_command_exits(tmp_path):
    answered = tmp_path / "observed"
    events = []

    def report(token):
        events.append(token)
        answered.touch()

    read_fd, write_fd = os.pipe()
    try:
        # Represent the remote worker's dedicated stderr connection. The
        # callback must run before the child can produce its remaining output.
        source = progress.source(write_fd, TAG)
        relay = progress.relay(report, TAG)

        def observe(is_stderr, chunk):
            source(is_stderr, chunk)
            os.set_blocking(read_fd, False)
            try:
                relay(True, os.read(read_fd, 4096))
            except BlockingIOError:
                pass

        code = ("import os, sys, time; os.write(1, b'Creating mon...\\n'); "
                "assert any(os.path.exists(sys.argv[1]) or time.sleep(.01) for _ in range(200)); "
                "os.write(2, b'Password: fixture-secret\\nWaiting for mgr...\\n')")
        output = bounded_process.run([sys.executable, "-I", "-c", code, str(answered)], timeout=5, environment={}, observe=observe)
    finally:
        os.close(read_fd)
        os.close(write_fd)

    assert output.code == 0
    assert output.stdout == b"Creating mon...\n"
    assert output.stderr == b"Password: fixture-secret\nWaiting for mgr...\n"
    assert events == ["creating-monitor", "waiting-manager"]


def test_projection_discard_state_is_independent_of_the_other_pipe():
    seen = []
    report = progress.Projection(lambda unused_pipe, line: progress.MESSAGES.get(line), seen.append)
    report(True, b"Creating")
    report(False, b"junk" * progress.MAX_LINE)
    report(True, b" mon...\r\n")
    report(False, b"Creating mon...\nWaiting for mgr...\n")
    report(True, b"Waiting for mgr...\nPassword: fixture-secret\n")
    assert seen == [b"creating-monitor", b"waiting-manager"]


def test_relay_requires_an_exact_stderr_frame_and_deduplicates():
    seen = []
    relay = progress.relay(seen.append, TAG)
    relay(False, progress.prefix(TAG) + b"started\n")
    relay(True, progress.prefix("fedcba9876543210") + b"bootstrap-complete\n")
    relay(True, progress.prefix(TAG) + b"started secret\n" + progress.prefix(TAG) + b"unknown\n")
    relay(True, progress.prefix(TAG) + b"star")
    relay(True, b"ted\n" + progress.prefix(TAG) + b"started\n")
    assert seen == ["started"]


def test_a_dropped_frame_cannot_stop_the_bootstrap():
    def closed(unused_token):
        raise OSError("closed pipe")

    relay = progress.relay(closed, TAG)
    relay(True, progress.prefix(TAG) + b"started\n")
    assert relay.sent == {b"started"}


def test_progress_write_never_waits_for_a_full_controller_pipe():
    read_fd, write_fd = os.pipe()
    try:
        os.set_blocking(write_fd, False)
        while True:
            try:
                os.write(write_fd, b"x" * 4096)
            except BlockingIOError:
                break
        os.set_blocking(write_fd, True)
        controller_channel.emit_progress({"phase": "group"}, write_fd)
        assert os.get_blocking(write_fd)
        assert os.read(read_fd, 4096) == b"x" * 4096
        controller_channel.emit_progress({"phase": "group"}, write_fd)
        os.set_blocking(read_fd, False)
        drained = bytearray()
        while True:
            try:
                drained.extend(os.read(read_fd, 4096))
            except BlockingIOError:
                break
        assert drained.endswith(b'{"phase":"group"}\n')
    finally:
        os.close(read_fd)
        os.close(write_fd)
