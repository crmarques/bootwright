# Decisions about products

Status: `A` accepted, `D` decided, `P` proposed. † means "form proposed": the
owner stated the intent, not yet the form.

## Ceph

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-20 | A | One binding is one upgrade hop. Clusters resume from proved progress on their FSID. | Repeating hops; editing the install version. |
| DEC-37 | D | Dashboard sign-on passes `oauth2-proxy` options as written. The identity provider decides who enters. | A field per option; a group policy in the proxy. |
| DEC-57 | D | Removal is the vendor's purge. The FSID exists before bootstrap, which resumes under it or is destroyed. | Cleaning per device; partial reset. |
| DEC-60 | D | Resources are typed kinds in `blueprint`. | An add-on per feature. |
| DEC-114 | D | Installation versions form a release pair; lifecycle rules sit on the leaf fields. | One rule for all changes. |
| DEC-128 | A | The live field `spec.config.dashboard.oidc.suspended` suspends sign-on. | A command with a record outside the plan. |
| DEC-131 | A | Removing replication withdraws the peer first; its images stay. | Deleting copies; a field per pool. |
| DEC-132 | A | Hosts get packages from declared repositories only. | Registration to the Red Hat CDN. |
| DEC-206 | A | Ceph makes each key pair of an object user, also the first, and a declared Secret holds it. `secret rotate` replaces it with an overlap. | The operator's own pair: `radosgw-admin` takes it only on the command line, and the web API in a URL that the gateway logs. `metadata put` replaces the whole user. |
| DEC-168 | D | Upstream Ceph and IBM Storage Ceph are told apart by `extension`: `ceph`, and `ibm-ceph`, which `extends` it. Both build a `StorageCluster` with one implementation. † | A kind for each edition. |
| DEC-233 | A | A Ceph host gets its registry login from `podman login`, in the file where cephadm looks for it (the owner, 2026-12-23). | `ceph cephadm registry-login`, the documented way: cephadm gives podman the password as a process argument. |
| DEC-234 | A | Bootwright overrides two lines of the gateway template, and refuses a template that it does not know (the owner, 2026-12-23). | The firewall alone: a signed-in user goes through the gateway. A rule per release: no fixed release is known. A proxy of our own in front: one more thing to run. |
| DEC-235 | A | The keys of the packages reach the RPM keyring of a Ceph host through `gpgkey` of a repository definition, so DNF checks too. Changes the former rule that they never get there (the owner, 2026-12-23). | Packages as local files: DNF takes no key for them. `rpm --import`: a former rule forbade it. No check by DNF: a later `dnf` of the operator then lacks the key. |
| DEC-238 | A | With a dashboard sign-on, the port of the dashboard is closed to all but the gateway, without a field for it (the owner, 2026-12-23). | Advice to declare `allowedSources`: who forgets it lets everyone who reaches the port become administrator. The monitoring ports stay open, because external consumers such as Data Foundation read them. |
| DEC-270 | A | `tpm2: true` for OSDs is refused in the first version. The disks are encrypted with `encrypted: true`, and the monitors hold the keys (the owner, 2026-12-25). The system disk of each host with a monitor must then be encrypted; when it is not, Bootwright warns and goes on (the owner, 2026-12-26). | The TPM as the only place of the key: a new initrd keeps the OSDs closed, and no other key exists ([seen](../ceph/osds.md#encryption)). A second key in the keyring of Bootwright, bound to register 7: possible later, but an OSD that somebody adds with `ceph orch` has the old binding. A warning only: the input could still lose all data. |

## OpenShift

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-22 | A | Install the declared OLM version. Upgrades follow Git and an authorized InstallPlan approver. | Replaying old Subscriptions. |
| DEC-63 | D | Approve the exact first InstallPlan of an operator in Git. | Approving upgrades. |
| DEC-77 | D | Add workers with the node-image flow. The control plane is fixed; each CSR needs independent evidence. | Fixed membership. |
| DEC-89 | A | The Subscription selects its catalog; a package pins its CatalogSource by digest in the same folder. | A catalog package per cluster. |
| DEC-90 | A | Where a cluster reaches no update service, the operator puts each release by digest and the vendor's signature in Git. The cluster's own updater verifies it. A person confirms, or decides with the merge, that the vendor did not withdraw the update (the owner, 2026-12-24). | Bootwright makes or fetches the signatures: it would then choose what the cluster trusts. Requiring the service: one more thing to run and to feed at each site, only for upgrades. |
| DEC-93 | D | Mirrors keep release and digest: oc-mirror for OpenShift, a separate check for Ceph. | A new registry as an upgrade. |
| DEC-106 | D | Replay follows a `ReleasePath` in Git, checked against native evidence. | A route from commit order. |
| DEC-129 | A | Removing an install that recorded no cluster needs only the acceptance and an admitted stop. | One more confirmation; an extra flag. |
| DEC-130 | A | Two clusters never share a node SSH key, compared by bytes. | Sharing, also by an explicit field. |
| DEC-139 | A | A signer of `openshift-install` also approves the FIPS release image through `release.txt` in its signed list. | A typed entry per release; a digest trusted over TLS alone. |
| DEC-278 | D | A pool of `metallb` selects the Service of another ingress controller by the label of the operator. For a fixed address, the pool holds only this one. † | An annotation on the Service with the pool or the address: Bootwright would write into an object that the operator owns. |
| DEC-279 | D | The core compares the address ranges that an add-on gives out with the rest of the input. The schema of the input marks them with `x-address-range` and names the `Network` with `x-ref`. † | An input type of its own for address pools, as in `main-v3`: the core then knows the fields of one product. A program of the add-on: it runs only at the build, and it sees one cluster. |
| DEC-175 | A | New nodes join one cluster one after the other (the owner, 2026-12-23). | In parallel, or one image for several nodes: not yet tried on a real cluster. |
| DEC-236 | A | The installer runs unmodified, although it makes `oc` check no certificate. Bootwright checks the registries before the build and the files after it (the owner, 2026-12-23). | A program of ours in place of `oc`, as the code on main-v3 has: stricter, but it changes how a vendor tool works and stops at each call that it does not know. A custom CA alone: with `--insecure`, `oc` ignores it. Waiting for the vendor: the open change keeps the flag for mirrors. |
| DEC-237 | A | An operator whose upgrade chain OLM forgot is accepted after a person pins the installed version (the owner, 2026-12-23). | The core remembers each proved link: a new field in the interface for a rare case, and useless when Bootwright did not run in between. |

## RHEL

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-75 | D | The registration with the vendor is part of the `MachineOS` (DEC-212), never of a cluster. Licence acceptance is on the Ceph cluster. | Credentials on every cluster. An object of its own: only one field ever named it. |
| DEC-78 | A | Upgrades are explicit machine add-on hops; `rhel-update` pins a Satellite minor release. | Updates implicit in apply. |
| DEC-80 | A | Install updates: `none`, `release` or `latest`. | A fourth policy; a package-manager plug-in. |
| DEC-147 | D | `rhel-update` may move a provided Machine to the declared Satellite. `reregisterFrom` names the old server; a `trust` effect. | A boolean: hides the old server. `--force`, `clean`, `/pub` certificates: drop the consumer or trust the network. |
| DEC-150 | D | Continue an interrupted Anaconda install from its recorded hand-off, start and power-on. Only `retry` installs again, with new consent. | `destroy` first: hours lost. Power state as proof. |
| DEC-151 | D | Type the Satellite login at the tool's prompts on a pseudo-terminal. | A pipe: the tool refuses it. Arguments: visible in `/proc`. |
| DEC-152 | D | On a failed install, read a report over a restricted `sshd`, then power off. Its host key is trusted on first use, for the attempt. | `inst.sshd`: a root shell with an empty password. Powering off at once: the logs are lost. |

## Redfish

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-61 | D | Verified BMC TLS with host name by default, or one exact pinned certificate per host. | Silently dropping the name check. |
| DEC-124 | D | Power control before installation needs a verified identity and a claim. Media without a receipt needs consent bound to its digest. | A declared endpoint as authority. |
| DEC-140 | D | Redfish storage is a shortcut; the RAM-only Linux inventory decides. Only a contradiction refuses. | Refusing what Redfish cannot prove, or equal disk counts: sparse reports and RAID volumes would block. |
| DEC-144 | D | Import this context's issuer beside others. Refuse only without a free slot or when another was replaced. | Refusing on any other: manual cleanup at each rebuild. |
| DEC-145 | D | Certificate import is the default. `verification: unverified` per host is an explicit exception for all media. | Refusing it for private media: some logins could boot nothing. |

## Emulated bare metal

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-167 | A | Emulated bare metal (libvirt with a sushy emulator) is a bundled provider for labs and tests. It is never evidence for hardware. Changes "no emulation" of DEC-32 (the owner, 2026-12-23). | |

## vSphere

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-94 | D | A full RHEL clone with cloud-init, owner marks and the proof of an install. | Requiring the installer; a clone as provided. |

## GitLab

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-116 | D | Operator from its release manifest; one reviewed Toolbox enrollment; then REST as a non-admin Owner. | Password grants; administrator tokens; general Rails; automatic enrollment again. |
| DEC-291 | D | GitLab, its database and its cache are one step in the namespace of the operator, so one namespace moves. The keys that encrypt the database are made from a declared Secret. † | A namespace for the database: two things that move together, and values that one step gives the next. The keys that GitLab makes: Bootwright would have to read them back after each build, and a rebuild has none. The number range of the namespace fixed on each cluster: a setting of the cluster for one workload. |

## Data Foundation

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-16 | A | Use the vendor's export script of the admitted release; track created users and guard keys. | A hand-kept hash list; managing users that existed. |
| DEC-84 | A | Site recovery is qualified apart. GitOps manages FDF and ACM Metro-DR; operators authorize recovery. | One fixed topology; failover by Bootwright. |
| DEC-290 | D | The Multicloud Object Gateway is an input, off by default. Only the clusters between which Metro-DR moves workloads turn it on. | Always on: each hub would pay 4 CPUs, 16 GiB and two volumes for nothing. Never, and by hand in Git: the build would end with clusters that Metro-DR cannot use yet. |

## HAProxy

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-231 | D | HAProxy on two or more Machines with keepalived beside it (the owner, 2026-12-23). One Machine holds all addresses, and one that comes back does not take them again. † | Both Machines active, each with its own address: clients need two addresses or a DNS server that knows which one lives. Pacemaker: a cluster of its own, with fencing, for a service that holds no data. Multicast: many networks do not carry it. |

## Mirror registry

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-217 | A | One registry for the images of Red Hat and of IBM, set up by Red Hat's installer `mirror-registry` (the owner, 2026-12-23). | Three containers of Quay with files that Bootwright writes: no vendor supports that on one machine. |
| DEC-218 | D | The installer runs in an account of its own, with a password that is thrown away with the empty database. The API then makes the two declared users. † | The declared password as an option of the installer: every account of the Machine can read it there. The registry as installed: everyone can pull and sign up. The installer as root: it asks for an SSH login as root. |

## Add-ons

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-74 | D | Uplinks, network publication and policy are separate add-ons. Only node configuration needs `nmstate`. | Fields of the cluster. |
| DEC-122 | D | (Replaced by DEC-280.) One HAProxy and Keepalived DaemonSet per binding and network, with a static roster. | One privileged proxy; a resident scheduler. |
| DEC-285 | D | Every hub gets the backup component of ACM. Its bucket is an add-on on each hub, and its schedule one on the group. Both hubs so prove before a loss that they reach the same backups. | One add-on for all: the schedule would run on both hubs, and they stop each other. A choice in `acm`: a hub without a backup cannot come back. A `Restore` that Bootwright makes: only a person knows that the other hub is really off. |
| DEC-286 | D | A cluster joins a hub from its own side: the content of the hub goes from one API to the other, and the agent asks to join. | A login of each cluster on the hub (`auto-import-secret`): the hub, its backup and the bucket would hold the administrator of every cluster. The content in Git: it holds a login and a pull secret of the hub. |
| DEC-293 | D | Two add-ons make a pair for Metro-DR. The operators are on every hub, and the pair is a workload of their group. What can be declared is in Git. A program adds only the addresses of the fence, and proves the pair on the hub and on both members. | One add-on: the passive hub would lack the kinds when it restores a backup. The addresses in Git: they are facts of the nodes. The state of the fence in Git: the engine lifted a fence within seconds (seen in a lab). The word of the hub as proof: it also calls a pair good whose fence has no address, or those of the wrong cluster. Bootwright brings the authorities to each cluster: the nodes are not ready for a short time, also those of others, and it would come in the middle of a build (DEC-295). A field for the time that work of a lost hub stays: one day is right for everybody. The right on applications in `acm-member`: every cluster would get it. |
| DEC-294 | D | The hub places a whole group, with the functions of the vendor (the owner, 2026-12-30): an ApplicationSet gives the root of the group to one member, and a person moves it in the `DRPlacementControl`, with the volumes. The core only knows that something else places the root. The add-on says once where the group is, proves that a move loses nothing, and refuses what would. | One set for each workload: what belongs together moves apart, and the content leaves the engine files. A move or a fence by Bootwright: only a person knows that the other site is really off. The place in Git: a move went back halfway (seen in a lab). The word of the hub as proof: it calls a group protected whose records are gone. The mark of the group in Git: a context that is rebuilt has another one, and its own root would be foreign. |
| DEC-295 | D | The applications of a cluster get a certificate from an authority that all clusters trust since their installation, by a small add-on on each cluster. So one `apply` builds a pair for Metro-DR. A program changes the one field of the ingress controller and takes it away at the removal. | A person brings the authority of each ingress to every cluster: it exists only after the installation, so the first `apply` had to stop. The field in Git: the engine would own the ingress controller of the cluster, and a removal would leave the field with a Secret that is gone. A field of `KubernetesCluster`: one more in the core for what an add-on can do. |
| DEC-287 | D | The central part of ACS has a name of its own and runs on the active hub. The other hub gets a copy of its certificate authority before a loss. Bootwright registers each cluster, and again when the central part does not know it. | The authority in Git or in the backup of the hub: whoever reads it can pretend to be any part of the product. Init bundles: the vendor gives them up, and one is good for many clusters and a year. A central part on each hub: two places for rules and findings. Its database in the hand of Bootwright: the vendor has a backup, and only a person knows which one is good. |
| DEC-288 | D | One mesh over the clusters of a group: ambient mode, a control plane on each cluster, and an authority of its own for each, signed by one root whose key never leaves the controller. Bootwright calls it connected only after real traffic, with a refusal too. | One control plane for all: its cluster would be a single point of failure. Sidecars: every pod restarts for each new version. The key of the root on the clusters: a stolen one could never be replaced without a new start of every cluster. This protects no cluster from the others: the login that the control planes need reads all Secrets of the other side. The state that the vendor reports as proof: it is good also when no request gets through. |
| DEC-289 | A | Bootwright turns off, on each OpenShift cluster that it installs, that the roles `admin` and `edit` of a namespace hold rights on the objects of every operator (the owner, 2026-12-29). No field: exceptions go into Git. An older release gives a note. | A field in the input: one more choice, and the unsafe one would need a reason. Only a hint in the README: the vendor leaves it on, also on new clusters. An add-on: other operators could be there before it. A refusal of older releases: a rule about versions, and updates from them would be no way out. |
| DEC-280 | A | HAProxy with keepalived on every cluster of a group, one shared address, DNS leads there (the owner, 2026-12-27). A balancer asks the ingress of each cluster who has a name. | A change of DNS at each move: clients keep the old address, and somebody must do it. An address of MetalLB on both clusters: both announce it. TLS that ends in the balancer: it needs every key. Weights and roles for each application, as in `main-v3`: the health check already says where it runs. |
| DEC-292 | D | For the names of the service mesh, a balancer gets a domain and the gateway of each cluster. It takes the gateway of its own cluster while this one shows a valid certificate for the domain. The gateway, its certificate and its routes are content of the operator. | The address `/healthz/ready` of the gateway: it stays good without a certificate and without port 443, and needs a second port. A question for one application: when that one stops, all others are gone. Half of the connections for each gateway: many then go to the other site and back. A look whether a gateway reaches the other cluster: when the link breaks, both say no, and everything is gone. The gateway as a part of `service-mesh`: three more inputs for what is one object in Git, and each domain needs another one. |
