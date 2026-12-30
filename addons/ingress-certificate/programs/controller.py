"""What both programs of this add-on know about the default ingress controller. It belongs to the cluster."""

from bootwright import kube, wait

CONTROLLER = "operator.openshift.io/v1", "IngressController", "default", "openshift-ingress-operator"
# No route has this name, so the controller shows its own certificate.
PROBE = "bootwright-check."

# By hand: the domain of the applications, and a name below it.
HOST = """\
domain=$(kubectl --kubeconfig "%(cluster)s" --namespace openshift-ingress-operator \\
  get ingresscontrollers.operator.openshift.io/default --output 'jsonpath={.status.domain}')
[ -n "$domain" ] || stop 'The default ingress controller has no domain yet.'
host=%(probe)s$domain
"""


def host(cluster):
    domain = kube.field(cluster.get(*CONTROLLER), "status.domain")
    if not domain:
        raise wait.NotYet("the default ingress controller has no domain yet")
    return PROBE + domain


def until(call, what, look):
    return wait.until(call, what, look, every=kube.EVERY, passes=(kube.Unavailable,), code="addons.not-ready")
