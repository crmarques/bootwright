# Decisions of haproxy

- **Extension:** `haproxy`
- **Owns:** Choices about this product that had real alternatives

Status: `A` accepted, `D` decided, `P` proposed. † means "form proposed": the
owner stated the intent, not yet the form.

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-231 | D | HAProxy on two or more Machines with keepalived beside it (the owner, 2026-12-23). One Machine holds all addresses, and one that comes back does not take them again. † | Both Machines active, each with its own address: clients need two addresses or a DNS server that knows which one lives. Pacemaker: a cluster of its own, with fencing, for a service that holds no data. Multicast: many networks do not carry it. |
