# Whom Bootwright trusts, and what it does not protect against

- **Rules:** the ones named below
- **Source:** Collected from the rules and from the models of
  [trust](../../specs/trust/trust.md) and [safety](../../specs/lifecycle/safety.md).
  It adds no rule. The owner accepted the lists on 2026-12-25.

It answers whether a risk is a defect or an accepted limit. A protection that a rule
asks for stays, also against somebody who is trusted here. Propose no further one
without a rule.

## Trusted

| Who or what | Can do |
| --- | --- |
| Root on the controller, and who may use `sudo` there | Everything: read each keyring, change each record. |
| The operator | Say yes to each effect, and to a loss of data with the name of the context (SAFETY-86). |
| Who can write to the input repository | Decide what exists on everything that Bootwright drives, once somebody runs `apply` and says yes. |
| Code in the build, and an add-on in a commit of the input repository | Everything on the controller: it runs as `root` without a limit. The review of the commit is the only check. |
| After the hand-over: who can write to a platform repository | Change the clusters within the limits of this repository (ENGINE-23, ENGINE-46). Who can write to the engine repository adds applications. |
| Who administers the cluster of the Git server | Change every repository on it. |
| The vendor's tool, and who runs a declared source | Decide the content that comes from it. The checks of the tool stay on (TRUST-10). |

## Not trusted

| What can happen | What protects |
| --- | --- |
| Somebody answers in place of a server or a machine | The certificate against the declared authority or the system trust (TRUST-7), and a host key that was known before (TRUST-36, TRUST-37). |
| Something else has the expected name, address or place | The owner mark, or the native id of the record (SAFETY-1, SAFETY-2). |
| Others installed a machine again, moved it or changed a disk since | A record alone proves nothing: only our medium in the first 6 hours, a login proved just now, the mark on the disk, or the operator (SAFETY-84, MACHINES-106). |
| A product does not answer, or answers nonsense | That is `unknown`, never `absent` (SAFETY-3). |
| Who runs a cluster that hosts our virtual machines | No program of this cluster runs on the controller (KUBEVIRT-12). |
| Content in Git tries to read the controller or the network | Rendering has neither (ADDONS-25), and an engine file has only known fields (ARGOCD-33). |
| Somebody reads Git, records, logs or plans to find secrets | Bootwright writes none there (SECRETS-1) and takes them out of the output of a tool (SECRETS-12). |
| The controller stops in the middle of an effect | The intent is on the disk before (CONTEXT-7). The next command reads first, then clears or goes on (BUILD-19, BUILD-15). |
| A boot medium is forgotten in a machine | It refuses a second start, and it ends after 2 hours (OS-100). |

## Not protected

- A hostile or stolen root login on the controller.
- A hostile commit in the input repository, reviewed or not, when somebody applies it.
- Another user of the network of the boot media, when `virtualMedia.verification` is
  `unverified`: the medium holds secrets.
- A hardware controller with `tls.verification: unverified` (TRUST-8). `plan` names it.
- One that manages several systems and does not say so: a medium can reach the other one.
- Two controllers that work with the same export. `import` only says that the former one
  must stop (CONTEXT-16).
- Data on the disks of a former member of a cluster (DESTROY-88), and on each disk that
  `destroy` clears (DESTROY-80).
- A secret that a tool prints in a form that SECRETS-12 does not name.

A case that is in none of these lists has no answer yet: propose a rule.
