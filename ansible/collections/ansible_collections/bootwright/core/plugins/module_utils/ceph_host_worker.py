"""Separate fixed launcher for the long host image call, over the native supervisor.

Only the ``images`` phase, which pulls the frozen digest and then each frozen
auxiliary digest within their bounded attempts, runs under this larger remote
ceiling. Every other host and cluster phase, the runtime profile's contained
probes included, keeps the ordinary native launcher and its smaller ceiling; a
payload never changes which launcher or source closure runs.
"""

from __future__ import annotations

import os
import sys
import time
import types

REMOTE_LIMIT = None
PHASE = "images"
PROGRESS_TAG = ""
# The worker's deadline signal comes this long before the supervisor's own deadline, so an interrupted batch stops its
# pulls and leaves their brokers (the runtime's PULL_CANCEL_SECONDS) and returns its timeout while the worker still runs.
CANCEL_RESERVE = 40
# A call starts no pull with less than the runtime's PULL_MINIMUM plus PULL_RESERVE left, so a smaller budget has no
# broker to clean up and keeps its whole signal time.
PULL_FLOOR = 180


def restricted(native):
    """The loaded closure, admitting only the long phase this launcher owns."""
    def dispatch(envelope):
        if not isinstance(envelope, dict) or envelope.get("phase") != PHASE:
            raise native.Refusal("request")
        return native.dispatch(envelope)
    return types.SimpleNamespace(Refusal=native.Refusal, dispatch=dispatch)


def supervised(supervisor, started, budget, load):
    """The supervisor stops the worker at the budget; the worker's own signal comes the cancel reserve earlier."""
    reserve = CANCEL_RESERVE if budget >= PULL_FLOOR else 0

    def work():
        if not PROGRESS_TAG:
            return supervisor["work"](started, budget, loader=load, reserve=reserve)
        # Keep a separate descriptor only in the long bootstrap worker. Work
        # mutes ordinary stdout and stderr before invoking the native command.
        try:
            descriptor = os.dup(2)
        except OSError:
            return supervisor["work"](started, budget, loader=load, reserve=reserve)
        try:
            return supervisor["work"](started, budget, loader=lambda sources: load(sources, descriptor), reserve=reserve)
        finally:
            os.close(descriptor)
    return supervisor["supervise"](work, budget=budget, grace=0, started=started)


def main(supervisor):
    supervisor["REMOTE_LIMIT"] = REMOTE_LIMIT
    started = time.monotonic()
    try:
        budget = supervisor["execution_budget"](sys.argv[1:])

        def load(sources, progress_fd=None):
            native = supervisor["load"](sources)
            if progress_fd is not None:
                from ansible_collections.bootwright.core.plugins.module_utils import ceph_bootstrap_progress
                native.BOOTSTRAP_PROGRESS = ceph_bootstrap_progress.source(progress_fd, PROGRESS_TAG)
            return restricted(native)
        output = supervised(supervisor, started, budget, load)
    except Exception:
        output = {"ok": False, "reason": "native-unknown"}
    try:
        supervisor["publish_result"](output)
    except (OSError, ValueError):
        pass


def launcher(supervisor_source, source, ceiling):
    """Only fixed launcher code enters argv; the native module bundle uses protected stdin.

    The remote ceiling is the frozen request's images budget, set before the launcher's main runs."""
    from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_worker

    return (ceph_native_worker.launcher(supervisor_source)
            + "f={'__name__':'fixed_ceph_host'};exec(compile(" + repr(source) + ",'<fixed-ceph-host>','exec'),f);"
            + "f.update(REMOTE_LIMIT=" + str(int(ceiling)) + ");f['main'](s)")
