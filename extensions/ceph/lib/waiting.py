"""Waits for something of Ceph, and says what is still missing."""

from bootwright import wait
from bootwright.call import Failure, NoAnswer

NOT_STARTED = ("CEPHADM_APPLY_SPEC_FAIL", "CEPHADM_DAEMON_PLACE_FAIL")
REASON = "`cephadm shell -- ceph health detail` on an administration host says why"


def wait_for(call, what, missing, limit, code="ceph.not-ready", ceph=None):
    """Waits until `missing()` gives an empty list of texts. The operator sees them as the step. With `ceph`, the step
    also says what cephadm could not start, and the waiting ends when cephadm itself failed."""
    refused, failed = [], ""

    def look():
        nonlocal refused, failed
        found = missing()
        if found and ceph:
            health = ceph.health()
            # cephadm forgets it as soon as it tries again.
            refused = ["%s (%s)" % (health[one], REASON) for one in NOT_STARTED if one in health] or refused
            before, failed = failed, broken(health)
            if before and failed:
                raise Failure("ceph.not-ready", "cephadm failed, so this cannot become true: %s. Last seen: %s. The "
                              "manager says: %s." % (what, "; ".join(found), failed))
        if found:
            raise wait.NotYet("; ".join(found + refused))
        return True
    wait.until(call, what, look, limit=limit, passes=(NoAnswer,), code=code)


def broken(health):
    """What the manager says when its module `cephadm` failed. That one works again only in the next manager. When
    several modules failed, the text has no names. Another one alone does not stop cephadm."""
    text = health.get("MGR_MODULE_ERROR", "")
    return "" if text.startswith("Module ") and "'cephadm'" not in text else text
