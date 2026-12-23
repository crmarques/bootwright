# Decisions of redfish

- **Extension:** `redfish`
- **Owns:** Choices about this product that had real alternatives

Status: `A` accepted, `D` decided, `P` proposed. † means "form proposed": the
owner stated the intent, not yet the form.

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-61 | D | Verified BMC TLS with host name by default, or one exact pinned certificate per host. | Silently dropping the name check. |
| DEC-124 | D | Power control before installation needs a verified identity and a claim. Media without a receipt needs consent bound to its digest. | A declared endpoint as authority. |
| DEC-140 | D | Redfish storage is a shortcut; the RAM-only Linux inventory decides. Only a contradiction refuses. | Refusing what Redfish cannot prove, or equal disk counts: sparse reports and RAID volumes would block. |
| DEC-144 | D | Import this context's issuer beside others. Refuse only without a free slot or when another was replaced. | Refusing on any other: manual cleanup at each rebuild. |
| DEC-145 | D | Certificate import is the default. `verification: unverified` per host is an explicit exception for all media. | Refusing it for private media: some logins could boot nothing. |
