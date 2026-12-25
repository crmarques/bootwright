"""Shuts the members of a cluster down from inside, as the vendor describes it for a whole cluster (OPENSHIFT-155)."""

from bootwright import run
from bootwright.call import Failure, pause
from lib import documents, proof

# Seconds: a node that must first fetch the image of the command, and one that has it. The delay in minutes is longer
# than the second one, so every node has its command before the first one goes and takes the API with it.
FETCH, COMMAND, DELAY = 300, 90, 2


def members(call, cluster):
    """Shuts down each declared member that is a ready node, and says which machine stays as it is. It ends when the
    delay is over, because the core then gives each machine 5 minutes to go off (MACHINES-113)."""
    nodes = {one["metadata"]["name"]: one for one in cluster.list("v1", "Node")}
    names = [one.fqdn for one in documents.members(call)]
    for name in nodes:
        if name not in names:
            call.note("The node `%s` is not declared and stays on." % name)
    ready = [name for name in names if proof.good(nodes.get(name), "Ready")]
    for name in names:
        if name not in ready:
            call.note("`%s` is no ready node of this cluster, so it was not shut down. Look who uses the machine now."
                      % name)
    for command, limit in (["true"], FETCH), (["shutdown", "-h", str(DELAY)], COMMAND):
        refused = on_all(cluster, ready, command, limit)
        for one in refused.items():
            call.note("`%s` did not take the command to shut down: %s" % one)
        ready = [name for name in ready if name not in refused]
    if ready:
        call.step("The members go off in %d minutes" % DELAY)
        pause(DELAY * 60)


def on_all(cluster, nodes, command, limit):
    """Runs a command on all nodes at the same time, and gives the reason of each one where it failed."""
    def one(node):
        try:
            cluster.command(["debug", "node/" + node, "--", "chroot", "/host"] + command, timeout=limit, quiet=False)
        except Failure as error:
            return str(error)

    reasons = zip(nodes, run.each(one, nodes, limit=len(nodes) or 1))
    return {node: reason for node, reason in reasons if reason}
