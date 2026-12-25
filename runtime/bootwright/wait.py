"""Waits until something holds."""

import time

from bootwright.call import Failure, pause


class NotYet(Exception):
    """Raised by `look`: it does not hold yet, and this text says how far it is. The operator sees it as the step."""


def until(call, what, look, limit=None, every=5, passes=(), code="calls.time-limit"):
    """Calls `look()` until it returns something true, and gives that.

    `what` is a short sentence that shall become true, such as `every member joined`. `look` returns `None`, or raises
    `NotYet` with a reason, while it does not hold. An error ends the waiting, unless `passes` lists its class: name
    only those that can go away by themselves. After `limit` seconds, or at the deadline, it raises a `Failure` with
    `code` and the last reason.
    """
    limit = call.remaining() if limit is None else min(limit, call.remaining())
    end = time.monotonic() + limit
    call.step("Waiting: " + what)
    reason = ""
    while True:
        try:
            found = look()
            if found:
                return found
            now = ""
        except NotYet as error:
            now = str(error)
        except passes as error:
            now = str(error)
        if now and now != reason:
            call.step("Waiting: %s (%s)" % (what, now))
        reason = now
        if time.monotonic() + every > end:
            raise Failure(code, "Not true after %s: %s.%s" % (_duration(limit), what, " Last seen: " + reason if reason else ""))
        pause(every)


def _duration(seconds):
    return "%d seconds" % seconds if seconds < 120 else "%d minutes" % (seconds // 60)
