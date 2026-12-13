"""The closed causes of a KubeVirt provider proof failure, in the order Go declares them.

A failure is one cause and one optional bounded detail; Go writes every sentence.
"""

from __future__ import annotations

from ansible_collections.bootwright.core.plugins.module_utils.host_text import host_text

HOST_CAUSES = (
    "read-unanswered", "read-refused", "credential-refused", "not-kubernetes", "virtualization-absent", "cluster-identity-absent",
    "namespace-absent", "cdi-config-absent", "upload-proxy-unpublished", "ingress-ca-unpublished", "storage-classes-absent",
    "default-class-ambiguous", "default-class-absent", "storage-profile-absent", "claim-sets-absent", "root-class-not-rwx",
    "nodes-absent", "nodes-unbounded", "nodes-unschedulable", "permission-unread", "permission-denied", "attachment-absent",
    "attachment-config-invalid", "attachment-not-localnet", "attachment-ipam-enabled", "attachment-not-bridge", "network-unread",
    "network-absent", "network-not-created", "template-snapshot-unproved",
)


def failure(cause, detail=""):
    if cause not in HOST_CAUSES:
        raise ValueError("host failure cause")
    return {"cause": cause, "detail": host_text(detail)}
