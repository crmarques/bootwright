"""Waits for something of Ceph, and says what is still missing."""

from bootwright import wait
from bootwright.call import NoAnswer


def wait_for(call, what, missing, limit, code="ceph.not-ready", ceph=None):
    """Waits until `missing()` gives an empty list of texts. The operator sees them as the step. With `ceph`, the step
    also says what cephadm could not start."""
    failed = []

    def look():
        found = missing()
        if found:
            if ceph:
                # cephadm forgets it as soon as it tries again.
                failed[:] = ceph.not_started() or failed
            raise wait.NotYet("; ".join(found + failed))
        return True
    wait.until(call, what, look, limit=limit, passes=(NoAnswer,), code=code)
