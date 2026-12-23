# Decisions of the add-ons

- **Area:** `cluster-addons`
- **Owns:** Choices about these add-ons that had real alternatives

Status: `A` accepted, `D` decided, `P` proposed. † means "form proposed": the
owner stated the intent, not yet the form.

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-74 | D | Uplinks, network publication and policy are separate add-ons. Only node configuration needs `nmstate`. | Fields of the cluster. |
| DEC-122 | D | One HAProxy and Keepalived DaemonSet per binding and network, with a static roster. | One privileged proxy; a resident scheduler. |
