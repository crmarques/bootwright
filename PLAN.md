# Plan of the first version

**Status: accepted by the owner on 2026-12-24.**

The first version builds a platform like [cloud-platform](examples/cloud-platform)
once, hands it to Git and its engine, and later reads the real state back into the
input files. This file says in which order it is built and what proves each step. The
rules are in [specs/](specs/README.md), the reasons in the
[decisions](knowledge_base/decisions/general.md#first-version).

## Steps

| Step | Result | Proof without hardware | Proof on real things | State |
| --- | --- | --- | --- | --- |
| 1 Specs | Specs, definitions and examples of this version. The former design is at the tag `full-design-2026-12-24`. | `make check`; three examples pass `validate` | | done |
| 2 Core | Input, units, records, calls, `plan`, `apply`, `destroy`, `status`, `logs` | A fake product: each call fails, hangs or is killed once; the input is corrected; the next `apply` ends well | | done |
| 3 Machines | Controller setup, artifact server, physical hosts, their operating system | Fake hardware controller; a rendered installer file that the vendor's parser accepts; a virtual machine through the lab script | One physical host | without hardware; whole installs, removals and losses of power ran on virtual machines |
| 4 Clusters | Storage on three and on seven hosts; Kubernetes on physical and on virtual members | Fake vendor tools; the installer accepts the rendered files; community Ceph on three virtual machines | One cluster of each | without hardware: OpenShift 4.22.22 on one virtual machine, storage on three. Several members, and members that are virtual machines of a cluster, only against fakes |
| 5 Add-ons and hand-over | Every add-on of the example, the Git server, the engine | A small local cluster with a plain Git server and the engine | `cloud-platform` runs and changes through Git with the controller off | without hardware: `single-node-openshift` in a virtual machine, with its three add-ons. A change in Git reached the cluster while the controller was off. The other add-ons were only rendered |
| 6 Capture and states | `capture`, `state`, `export`, `import` | Build with fakes, change, capture, destroy, build again from the captured state | The same on one real cluster | the whole round, also a build from the captured state, on virtual machines: with OpenShift and one add-on input, and with community Ceph |
| 7 Runbook | `runbook` for the first build | A program follows every page of an example against the fakes | A person follows it to the same result | followed in the lab by an agent that only knew the pages, also with interruptions: twice on three virtual machines with community Ceph, once for OpenShift 4.22 on one, with three add-ons and the hand-over. There it needed help twice, and those pages are corrected |
| 8 Building again | A lost cluster, site or platform is built again from the input files and the copies of the repositories, and what survived is connected again | Build with fakes, change in Git, lose one cluster or everything, build again | The same with a wiped test platform, and the time that it takes | in work. The timer of the copies ran on RHEL 9.8 with SELinux in the lab, against a plain Git server: faults, a restart, a proxy, removal. When this server lost everything, or came back older, `capture` and `apply` brought its content back from the copy with its history, also after an `import`. Then a cluster of one host lost its disk together with the content of the Git server: 55 minutes later both were back, with a change that was only in Git before. The loss of one of several clusters ran only against fakes |
| 9 Cluster groups | `ClusterGroup`, and add-ons that join clusters: to a pair of hubs with a backup, to one network, to one place for their security | Fakes; rendered objects against the schemas of the vendors; two small local clusters | Two clusters and a pair of hubs; the active hub is lost, and its backup is restored on the other one | in work. The core builds a group, hands its workloads to Git, and finds them again after a person moved them, also after the loss of a site: only against fakes. The backup of a hub was restored on another one, on two small local clusters with the public builds of the vendors. A third one joined the first hub there, moved to the other one after a loss, and left. There, the central part of ACS also moved to the other hub: with a backup, a cluster came back by itself, and without one it was registered again. Two small clusters became one service mesh there, proved with traffic. ACM itself, and ACS and the mesh on OpenShift are open |
| 10 Workloads that move | A product of the vendor places the workloads of a group and moves them with their volumes, the Git server too. It is done once by hand before its rules are written. | Rendered objects against the schemas of the vendors | One of two clusters is cut off, and its workloads go on at the other one without a lost write | in work. Done with the open-source parts of the products on three small clusters, first by hand and then by Bootwright: the first build, moves, the loss of a member, of a hub and of a whole site, and the end of the protection. Never with the products themselves |

Steps 3 and 4 can overlap: each product has its own folder. A proof on real things
needs the owner. Until it exists, the README of the extension says so under "Not proved
yet".

## Where the code comes from

This version was written on the branch `refactoring`, which became `main` on 2026-12-26.
The versions before it are `main-v3`, `main-v2` and `main-v1`. They share no history
with it.

Code moves from `main-v3` (commit `4bdc049bf`) and `main-v2` only with a rule of today.
`main-v3` holds the newest code, `main-v2` the lessons of most real installs. The commit
that brings a piece names the old path. Older commits call `main-v3` just `main`.

## Later

What the first version does not do. Each one starts again from its specs at the tag
`full-design-2026-12-24`.

| Feature | Until then |
| --- | --- |
| Changing a finished object in place | The tools of the vendor or Git, then `capture`; or `destroy` and `apply` |
| Upgrades, also over several releases and without an update service (DEC-90) | Git for clusters, the vendor's commands for storage and systems |
| Renewal of logins, keys and certificates | By hand. `status` shows the dates |
| Adding and replacing a member or a disk | The vendor's tools, then `capture` |
| Starting a fail-over, backup and restore of applications | The vendor's tools |
| Restore of a context without an export, a second controller | `export` after each change |
| Delegated access, a second approver | One administrator with `sudo` |
| DNS, time, proxy, registry, load balancer as managed services; an artifact server of others (DEC-172) | Others run them |
| More virtual platforms, clouds (DEC-255) | Physical hosts and virtual machines on a Kubernetes cluster |
| Other Git servers | An existing one can be named with `managed: false` |
| Extensions of other authors (DEC-174) | Own add-ons in `addons/` of the input repository |
| A cluster installed from an own mirror that Bootwright fills | A registry that others fill |
| A runbook for each change | `runbook` for the first build |
