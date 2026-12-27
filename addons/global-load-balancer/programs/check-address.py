"""Waits until the balancers of this cluster are ready and the shared address answers (CLUSTER-ADDONS-35). It changes nothing."""

import http.client

from bootwright import kube, wait

PORT = 80
SPACE, NAME = "global-load-balancer", "balancer"
BY_HAND = """
kube() { kubectl --kubeconfig "%(cluster)s" --namespace global-load-balancer "$@"; }
kube rollout status statefulset/balancer --timeout 15m
answers() {
  there=$(curl --silent --show-error --noproxy '*' --max-time 10 --output /dev/null \\
    --write-out '%%{redirect_url}' "http://%(address)s/") || return 1
  [ "$there" = "https://%(address)s/" ] ||
    { echo "Something else answers at %(address)s."; return 1; }
}
retry 300 answers
"""


def program(call):
    cluster, address = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"]), call.inputs["values"]["address"]
    wait.until(call, "every balancer of this cluster is ready", lambda: ready(cluster), every=kube.EVERY, passes=(kube.Unavailable,))
    wait.until(call, "%s answers" % address, lambda: answers(address), every=kube.EVERY)


def remove(call):
    """The check has no effect."""


def runbook(call):
    return {"programs": ["curl", "kubectl"], "instructions": [{
        "title": "Look for the answer of the shared address",
        "run": BY_HAND % {"cluster": call.inputs["cluster"]["kubeconfig"], "address": call.inputs["values"]["address"]},
        "about": "Every balancer of this cluster is ready, and one of all clusters answers on the shared address."}]}


def ready(cluster):
    found = cluster.get("apps/v1", "StatefulSet", NAME, SPACE)
    if found is None:
        raise wait.NotYet("there is no StatefulSet %s" % NAME)
    wanted, there = found["spec"]["replicas"], kube.field(found, "status.readyReplicas") or 0
    state = found.get("status") or {}
    if state.get("observedGeneration") != found["metadata"].get("generation") or state.get("currentRevision") != state.get("updateRevision"):
        raise wait.NotYet("the cluster still replaces the balancers")
    if there != wanted:
        raise wait.NotYet("%d of %d are ready. One that waits says why in the log of its container `join`" % (there, wanted))
    return True


def answers(address):
    connection = http.client.HTTPConnection(address, PORT, timeout=10)
    try:
        connection.request("GET", "/")
        found = connection.getresponse()
        where = found.getheader("Location") or ""
    except (OSError, http.client.HTTPException) as error:
        raise wait.NotYet("%s does not answer this computer: %s" % (address, error)) from None
    finally:
        connection.close()
    if found.status != 301 or where != "https://%s/" % address:
        raise wait.NotYet("something else answers at %s" % address)
    return True
