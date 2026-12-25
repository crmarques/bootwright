# Whom Bootwright trusts, and what it does not protect against

- **Rules:** the ones named below
- **Source:** Collected from the rules and from the models of
  [trust](../../specs/trust/trust.md) and [safety](../../specs/lifecycle/safety.md).
  It adds no rule. The owner has not yet confirmed the lists as complete.

It answers whether a risk is a defect or an accepted limit. A protection that a
rule asks for stays, also against somebody who is trusted here. Propose no
further one without a rule.

## Trusted

| Who or what | Can do |
| --- | --- |
| Root on the controller | Everything there: read each keyring, change each record. Contexts separate data, not privilege (TRUST-43). |
| The operator | Accept each sensitive effect (SAFETY-4), and confirm what Bootwright cannot see (SAFETY-69). A second person is asked only with `approval: independent` (SAFETY-76). |
| Who can write to `blueprint` | Decide what exists on everything that Bootwright drives. A commit counts, whoever made it. Git cannot set the keyring, the catalog, the host-key trust or a session policy (TRUST-35). |
| Who can write to an administrative repository | Administer its clusters. Nothing stops an engine that already follows the branch (COMPATIBILITY-54, COMPATIBILITY-55). |
| Who administers the cluster that runs the Git server | Change every repository on it. |
| Code of an extension or add-on, once accepted (TRUST-54) | Misuse each login that it is lent, on every Machine that the key opens (ACCESS-63). With the right `root`: everything on the controller, each keyring included. Its limits stop a mistake, not a hostile package. |
| The vendor's tool, and who runs a declared source | Decide the content that comes from it (TRUST-1). The tool's own checks stay on (TRUST-10). |

## Not trusted

| What can happen | What protects |
| --- | --- |
| Somebody answers in place of a server or a machine | TLS against the system trust and the declared authorities (TRUST-7), and a known host key (TRUST-36, TRUST-37). For a `provided` Machine the operator compares the first key with the console (TRUST-38). |
| Something else has the expected name, address or place | The owner mark and the recorded native id must both fit. For a thing that cannot carry a mark, the recorded id (SAFETY-1, SAFETY-2). A thing whose record is lost is [taken back](../../specs/lifecycle/safety.md#taking-back) first. |
| Another context uses a copy of the production files | It has another context id, so it owns nothing there. A physical machine is never owned: a claim guards it, between the contexts of one controller (SAFETY-13). |
| A product does not answer, or answers nonsense | That is `unknown`, never `absent` (SAFETY-3). |
| A value from Git or a binding holds a template | It is passed as data (TRUST-33). Step folders are rendered, but without network (TRUST-34). |
| Printed text of a tool holds control characters or a false result | It is never parsed (PROTOCOL-9), and is escaped (PROTOCOL-13). |
| Somebody reads Git, records, logs or plans to find secrets | Bootwright writes none there (SECRETS-1). |
| The controller stops in the middle of an effect | The intent is recorded before. The next run acts only when the old attempt is admitted as stopped (SAFETY-56), apart from the exceptions of SAFETY-39. |
| An old controller, a lost Git server or a former hub still writes | The administrator proves with a fencing file that it is cut off. Bootwright cuts nothing off itself (SAFETY-79, SAFETY-80). |
| Who can write only to a delegated repository | The layer limits (ENGINE-23, ENGINE-46). |
| Another local account of the controller | The grants of the session policy (ACCESS-34). |

## Not protected

- A hostile or stolen root login on the controller.
- A hostile commit in `blueprint`, reviewed or not. Only its sensitive effects
  still need the acceptance of the plan (SAFETY-4).
- A hostile package that a person accepted. Nothing filters the addresses that
  it reaches with the network, and only the deadline limits its memory, processes
  and disk (TRUST-43, DEC-102).
- Content without a vendor check: install media, extensions, add-ons. Its
  SHA-256, where it is compared, shows that it stayed the same, not that it was
  good (TRUST-26).
- A connection for which the input turns the check off (TRUST-8). A plan names it
  when it is new or changed (TRUST-9).
- A secret that a package prints in an encoded form (PROTOCOL-13), or that a
  person commits as free text (SECRETS-75).

A case that is in none of these lists has no answer yet: propose a rule.
