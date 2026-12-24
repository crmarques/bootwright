#!/usr/bin/env python3
"""Plant one fault at a time in a copy of this tree and see that its check finds it.

    python3 -I scripts/test-checks.py

A fault counts as found only when the check gives the expected message, so
a check that fails for another reason does not pass. Also moves each extension
with its specs out of the tree, one at a time: every check must then still pass
(EXTENSIONS-16).
"""
import multiprocessing
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
from concurrent.futures import ProcessPoolExecutor

HERE, CHECKS = pathlib.Path(__file__).resolve().parent.parent, pathlib.Path(__file__).resolve().parent.name
EXAMPLE = "apis/examples/cloud-platform/input-files"
OS, MACHINE = "specs/infra/os.md", "apis/core/Machine.yaml"
MACHINES = "apis/core/interfaces/MachineProvider.yaml"
LIBVIRT = "apis/extensions/libvirt/MachineProvider/implementation.yaml"
VSPHERE = "apis/extensions/vsphere/MachineProvider/implementation.yaml"
STORE = "apis/addons/fdf-external-ceph/addon.yaml"
REDFISH, LAB = "apis/extensions/redfish/extension.yaml", "apis/extensions/emulated-baremetal"
REDFISH_IMPL = "apis/extensions/redfish/MachineProvider/implementation.yaml"
EMULATED = f"{LAB}/MachineProvider/implementation.yaml"
OPENSHIFT = "apis/extensions/openshift/KubernetesCluster/implementation.yaml"
RHEL, STORAGE = "apis/extensions/rhel/MachineOS/implementation.yaml", "apis/extensions/ceph/StorageObject/implementation.yaml"
ENVIRONMENT, SECRET = f"{EXAMPLE}/environment.yaml", f"{EXAMPLE}/secrets/artifact-server.yaml"
SERVICES, NETWORKS = f"{EXAMPLE}/addon-bindings/gitlab-services.yaml", f"{EXAMPLE}/addon-bindings/node-networks.yaml"
CLUSTER = "apis/core/interfaces/Cluster.yaml"
BOOK, NOTE = "apis/examples/existing-host/input-files/runbook", "knowledge_base/ansible/retries-and-timeouts.md"
FILLED = "  name: gitlab-object-key\n\n  labels:\n    component: gitops\n\nspec:\n  type: usernamePassword\n"
GITKEY = f"{EXAMPLE}/secrets/git.yaml"
RESOURCE = "apiVersion: bootwright.io/v1alpha1\nkind: StorageResource\nmetadata:\n  name: again\n\nspec:\n  clusterRef: ceph-stretch\n  type: {}\n\n  config:\n    {}\n"
# check, what is wrong, file, old text ("" appends; more than one: a tuple), new text (None removes the file), expected message
FAULTS = [
    # the spec tree
    ("specs", "a file over its budget", "specs/infra/machines.md", "", "\nword" * 4000, "the budget is 24576"),
    ("specs", "an entry file over its budget", "specs/README.md", "", "\nword" * 2000, "the budget is 9216"),
    ("specs", "an entry file that no longer explains the parts", "specs/README.md", "## Parts\n", "## Pieces\n", "has no part `## Parts`"),
    ("specs", "a rule of another area in the entry file", "specs/README.md", "", "\n- **OS-999** Again.\n", "holds a rule of another area"),
    ("specs", "a file that the index does not name", "specs/index.md", "[handover](lifecycle/handover.md)", "handover", "no link to lifecycle/handover.md"),
    ("specs", "a rule defined twice", OS, "", "\n- **PLAN-6** Again.\n", "PLAN-6 is already defined"),
    ("specs", "a rule that does not exist", OS, "", "\nSee PLAN-999.\n", "PLAN-999 is cited and not defined"),
    ("specs", "a decision that does not exist", OS, "", "\nSee DEC-999.\n", "DEC-999 is no decision"),
    ("specs", "a code that does not exist", OS, "", "\nIt fails with `os.not-there`.\n", "os.not-there is cited and not defined"),
    ("specs", "a code defined twice", OS, "", "\n| `safety.foreign` | blocked | PLAN-6 | x |\n", "safety.foreign is already defined"),
    ("specs", "a diagnostic row with five columns", OS, "", "\n| `os.new-code` | blocked | PLAN-6 | x | y |\n", "has not four columns"),
    ("specs", "a dead link", OS, "", "\n[x](nowhere.md)\n", "nowhere.md leads nowhere"),
    ("specs", "a link to no heading", OS, "", "\n[x](disks.md#nowhere)\n", "names no heading"),
    ("specs", "a scenario that proves nothing", "specs/infra/os.scenarios.md", "", "\n### OS-S999 X\n\n- Given\n", "OS-S999 proves no rule"),
    ("specs", "a scenario that proves a scenario", "specs/infra/os.scenarios.md", "", "\n### OS-S999 X\n\nProves: OS-4, OS-S6.\n", "proves something that is no rule"),
    ("specs", "a heading twice in one file", OS, "", "\n## Model\n", "the heading `Model` stands twice"),
    ("specs", "a file that does not say what it owns", OS, "- **Owns:**", "- **Has:**", "what the file owns"),
    ("specs", "scenarios without their rule file", "specs/infra/os.scenarios.md", "Rules: [", "See [", "does not name the rules"),
    ("specs", "an effect without the vendor's document", "specs/extensions/gitea/gitea.md", "| Effect | Vendor tool or resource | Vendor document |\n| --- | --- | --- |\n", "| Effect | Vendor tool or resource | Vendor document |\n| --- | --- | --- |\n| Restart | a script | none |\n", "without the vendor's tool and document"),
    ("specs", "an own effect that no rule allows", "specs/extensions/gitea/gitea.md", "| Effect | Vendor tool or resource | Vendor document |\n| --- | --- | --- |\n", "| Effect | Vendor tool or resource | Vendor document |\n| --- | --- | --- |\n| Restart | Own: a script | [x](https://example.com) |\n", "without the rule that allows it"),
    ("specs", "an extension without a table of its effects", "specs/extensions/gitea/gitea.md", "| Effect | Vendor tool or resource | Vendor document |", "| Effect | Tool | Document |", "has no table of effects"),
    ("specs", "a thing that stays and cannot live without Bootwright", "specs/extensions/gitea/gitea.md", "| Stays running | Start and stop | Renew | Upgrade | Restore |\n| --- | --- | --- | --- | --- |\n", "| Stays running | Start and stop | Renew | Upgrade | Restore |\n| --- | --- | --- | --- | --- |\n| Helper | `systemctl` | Only with Bootwright | None | None |\n", "has no way without Bootwright"),
    ("specs", "an extension that does not say what stays", "specs/extensions/gitea/gitea.md", "## Without Bootwright", "## Afterwards", "does not say in one `## Without Bootwright`"),
    ("specs", "an extension without specs", "apis/extensions/bluefish/extension.yaml", "", "spec:\n  words: []\n", "the extension bluefish has no specs"),
    ("specs", "a rule linked to another file", OS, "", "\n[PLAN-6](disks.md)\n", "which does not hold it"),
    ("specs", "a product in a core spec", OS, "", "\nLike Ceph.\n", "belongs to the extension ceph"),
    ("specs", "a product in a native kind", MACHINE, "", "# libvirt\n", "belongs to the extension libvirt"),
    ("specs", "codes that the header announces and no table has", "specs/extensions/redfish/redfish.md", "it raises the core codes\n  `machines.*`)", "codes `redfish.*`)", "announces the codes redfish.* and defines none"),
    ("specs", "a code of an area that does not exist", OS, "", "\nThe apply fails with `colour.wrong`.\n", "colour.wrong is cited and not defined"),
    ("specs", "a link out of the folder of an extension", "specs/extensions/gitea/gitea.md", "", "\n[git](../../gitops/git.md)\n", "leaves the folder of the extension"),
    ("specs", "two rules in one paragraph", "specs/extensions/kubevirt/kubevirt.md", "\n- **PROVIDERS-45**", " - **PROVIDERS-45**", "PROVIDERS-45 does not start its own line"),
    ("specs", "a rule of an extension that this one does not require", "specs/extensions/gitea/gitea.md", "", "\nSee CEPH-82.\n", "belongs to the extension ceph, which gitea does not require"),
    # the definitions
    ("apis", "a login on another Secret type", "apis/core/BareMetalHost.yaml", "x-secret:\n              - usernamePassword\n", "x-secret:\n              - opaque\n", "on another Secret type"),
    ("apis", "a login changed in place that is no Secret", "apis/core/BareMetalHost.yaml", "x-exclusive: host", "x-in-place: object", "has a wrong `x-in-place`"),
    ("apis", "a member whose blank root disk nobody can read", f"{EXAMPLE}/infra/machines/ocp-east/machine-01.yaml", "      onInstall: overwrite\n", "", "nobody can say that the root disk of ocp-east-01 is blank"),
    ("apis", "a frontend that forwards nowhere", "apis/examples/existing-host/input-files/front.yaml", "      addresses:\n        - 192.0.2.31\n        - 192.0.2.32\n", "", "a frontend needs `machines` or `addresses`"),
    ("apis", "a pattern that Go cannot compile", "apis/core/OIDCProvider.yaml", "pattern: ^https://", "pattern: ^(?!http:)https://", "that Go cannot compile"),
    ("apis", "an unknown shared resource", "apis/core/BareMetalHost.yaml", "x-exclusive: host", "x-exclusive: port", "unknown value of `x-exclusive`"),
    ("apis", "hosts compared on a reference", MACHINE, "x-exclusive: true", "x-exclusive: host", "compares hosts, but is no address"),
    ("apis", "an input that the add-on does not declare", STORE, "      - name: storageCluster\n", "      - name: storeCluster\n", "is no entry of self:inputs.objects"),
    ("apis", "a field without description", "apis/core/NTPServer.yaml", "        description: The IP address or DNS name. The port is 123.\n", "", "has no description"),
    ("apis", "an unmarked reference", MACHINE, "            x-ref: BareMetalHost\n", "", "is a reference without x-ref"),
    ("apis", "a reference to an unknown kind", MACHINE, "x-ref: BareMetalHost\n", "x-ref: MetalHost\n", "refers to an unknown kind MetalHost"),
    ("apis", "an unknown feature in the extension of an example", "apis/examples/machine-park/extensions/acme/MachineProvider/implementation.yaml", "    - firmware\n", "    - teleport\n", "machine-park/input-files: extensions/acme/MachineProvider/implementation.yaml: unknown features"),
    ("apis", "an add-on of an example with another name than its folder", "apis/examples/three-regions/addons/flux/addon.yaml", "  name: flux\n", "  name: fluxx\n", "the add-on fluxx is in 0 tables"),
    ("apis", "an unknown feature", LIBVIRT, "- leftovers\n", "- teleport\n", "unknown features"),
    ("apis", "an implementation without rights", "apis/extensions/gitea/GitServer/implementation.yaml", "  rights:\n    - name: network\n", "", "none of its calls reaches a machine or a product"),
    ("apis", "an emulated provider that creates machines", EMULATED, "  machines: physical\n", "  machines: created\n", "do not fit its interface"),
    ("apis", "an operation that does not exist", OPENSHIFT, "  exclusive:\n    - join\n", "  exclusive:\n    - joins\n", "names operations that it does not have"),
    ("apis", "a rule that does not parse", MACHINE, "- rule: has(self.providerRef) || !has(self.nics)", "- rule: has(self.providerRef) || !has(self.nics", "does not parse"),
    ("apis", "an input shape that does not exist", MACHINES, "types.yaml#/$defs/Medium", "types.yaml#/$defs/Mediums", "leads nowhere"),
    ("apis", "a flow with an unknown operation", MACHINES, "    - name: eject\n", "    - name: ejects\n", "has no operation eject"),
    ("apis", "a kind without a fact of its interface", "apis/core/KubernetesCluster.yaml", "    - name: kubernetesVersion\n", "    - name: kubeVersion\n", "needs the fact kubernetesVersion"),
    ("apis", "another version of an interface", LIBVIRT, "  interfaceVersion: 1\n", "  interfaceVersion: 2\n", "has another version"),
    ("apis", "a request member that the protocol lacks", "apis/core/interfaces/examples/boot.yaml", "  protocol: 1\n", "  protocol: 1\n  colour: red\n", "'colour' was unexpected"),
    ("apis", "a core code that no spec has", "apis/core/interfaces/Gate.yaml", "- packages.approve-mismatch\n", "- packages.approve-later\n", "no core spec defines the code"),
    ("apis", "a fact that is no output", "apis/core/interfaces/KubernetesCluster.yaml", "    - clusterID\n", "    - clusterUID\n", "is no output of `observe`"),
    ("apis", "a field name that YAML 1.1 reads as false", "apis/core/interfaces/protocol.yaml", "      saysNo:\n        - run\n", "      no:\n        - run\n", "is a truth value for a reader of YAML 1.1"),
    ("apis", "an unknown field in a descriptor", STORE, "        exclusive: true\n", "        exclusively: true\n", "'exclusively' was unexpected"),
    ("apis", "a rule about a field that no definition has", OS, "", "\nIt reads `spec.colour`.\n", "no definition has the field spec.colour"),
    ("apis", "a core rule about a field of one product", OS, "", "\nIt reads `spec.security.cephx.keyType`.\n", "no definition has the field spec.security"),
    ("apis", "a field of a kind that does not exist", OS, "", "\nIt reads `Machin.spec.role`.\n", "Machin is no kind"),
    ("apis", "a fact that no kind has", OS, "", "\nIt reads `KubernetesCluster.facts.apiURI`.\n", "no definition has the field KubernetesCluster.facts.apiURI"),
    ("apis", "a table that says other capabilities than the add-on", "specs/extensions/gitlab/gitlab.md", "| `certManager`, `dataFoundation` | `gitServer` |", "| `certManager` | `gitServer` |", "gitlab: `requires` is"),
    ("apis", "an add-on that no table lists", "specs/extensions/gitea/gitea.md", "| `gitea` | KubernetesCluster (openshift) |", "| gitea | KubernetesCluster (openshift) |", "the add-on gitea is in 0 tables"),
    ("apis", "an input whose source no spec names", "specs/lifecycle/dataflow.md", "| `cascade` |", "| `cascades` |", "does not say where the input cascade comes from"),
    ("apis", "a source for an input that no operation has", "specs/lifecycle/dataflow.md", "| `effect` |", "| `effect`, `colour` |", "no operation has the input colour"),
    ("apis", "inputs of an operation that does not exist", CLUSTER, "      inputsOf: act\n", "      inputsOf: acts\n", "`inputsOf` names acts, which is no operation"),
    ("apis", "a native kind that does not say when it has a step", "apis/core/LDAPServer.yaml", "  step: never\n", "", "says when it has a step"),
    ("apis", "a right on machines that the interface does not give", OPENSHIFT, "    - name: network\n", "    - name: host\n", "the right host is for something that its interface and its fields do not give"),
    ("apis", "a right on a cluster that no field names", LIBVIRT, "    - name: host\n", "    - name: cluster\n", "the right cluster is for something that its interface and its fields do not give"),
    ("apis", "a way to give media without starting from them", LIBVIRT, "    - boot\n", "", "`machines`, `mediaBy` and `emulated` do not fit its interface"),
    ("apis", "a provider with neither a medium nor a template", LIBVIRT, ("  mediaBy: file\n", "    - boot\n"), "", "starts its machines from a medium (`boot`), or creates them"),
    ("apis", "an image on a provider that starts from no medium", VSPHERE, ("  mediaBy: file\n", "    - boot\n"), "", "needs boot, which the extension vsphere does not have"),
    ("apis", "an empty machine on a provider that has only templates", LIBVIRT, "  mediaBy: file\n\n  features:\n    - boot\n", "  features:\n    - clone\n", "Machine/guest needs boot, which the extension libvirt does not have"),
    ("apis", "a start at the creation without a template", LIBVIRT, "    - boot\n", "    - boot\n    - startsOnCreation\n", "only a provider with `clone` has the feature `startsOnCreation`"),
    ("apis", "a provider that takes a URL and proves no trust", REDFISH_IMPL, "    - trustMedia\n", "", "has the feature `trustMedia` exactly with `mediaBy: url`"),
    ("apis", "an example call that leaves out a point", "apis/core/interfaces/examples/boot.yaml", "    point: started\n", "", "do not reach each point of the operation"),
    ("apis", "a stop proof for an operation that only reads", OPENSHIFT, "  provesStop:\n", "  provesStop:\n    - route\n", "provesStop names operations that change nothing: ['route']"),
    ("apis", "a right for an operation that only computes", RHEL, "        - prepare\n        - inventoryMedium\n\n  provesStop", "        - prepare\n        - validate\n\n  provesStop", "or that are pure: ['validate']"),
    # extensions against each other
    ("apis", "an extension that does not explain itself", "apis/extensions/redfish/README.md", "", None, "has no README.md"),
    ("apis", "a folder that an extension does not have", "apis/extensions/ceph/library/pool.py", "", "x = 1\n", "does not have: ['library']"),
    ("apis", "a folder in `shared/` that no collection has", "apis/extensions/ceph/shared/library/pool.py", "", "x = 1\n", "does not have: ['shared/library']"),
    ("apis", "an extension that explains other rights", "apis/extensions/kubevirt/README.md", "| Rights | `cluster`: ", "| Rights | `network`: ", "its README.md names others"),
    ("apis", "an extension in a folder with another name", REDFISH, "  name: redfish\n", "  name: bluefish\n", "and has the name bluefish"),
    ("apis", "another version of the protocol", REDFISH, "  protocol: 1\n", "  protocol: 99\n", "speaks the protocol 99, not 1"),
    ("apis", "a required extension that does not exist", f"{LAB}/extension.yaml", "- extension: redfish\n", "- extension: bluefish\n", "requires the extension bluefish, which does not exist"),
    ("apis", "a required range without the shipped version", f"{LAB}/extension.yaml", '">=0.1.0 <1.0.0"', '">=7.0.0 <8.0.0"', "and it is 0.1.0"),
    ("apis", "requirements that form a cycle", REDFISH, "  protocol: 1\n", '  protocol: 1\n\n  requires:\n    - extension: emulated-baremetal\n      version: ">=0.1.0 <1.0.0"\n', "requires itself through another one"),
    ("apis", "one client tool in two extensions", "apis/extensions/ceph/StorageCluster/implementation.yaml", "  stateVersion: 1\n", "  stateVersion: 1\n\n  tools:\n    - name: openshift-clients\n      version: 1.0.0\n      executables:\n        - oc\n      url: https://files.example.test/{version}\n", "the client tool openshift-clients belongs to"),
    ("apis", "it extends an implementation that does not exist", EMULATED, "  extends:\n    extension: redfish\n", "  extends:\n    extension: bluefish\n", "extends the MachineProvider of bluefish, which does not exist"),
    ("apis", "it extends one that its extension does not require", f"{LAB}/extension.yaml", '\n    - extension: redfish\n      version: ">=0.1.0 <1.0.0"\n', "", "which its extension does not require"),
    ("apis", "an own operation that the interface lacks", EMULATED, "      - validate\n", "      - validates\n", "names operations that its interface lacks: ['validates']"),
    ("apis", "another way to give media than the extended one", EMULATED, "  mediaBy: url\n", "  mediaBy: file\n", "has another `machines` or `mediaBy`"),
    ("apis", "a feature that nobody supplies", EMULATED, "  features:\n", "  features:\n    - clone\n", "the feature clone is neither its own operation nor one of"),
    ("apis", "a config field that the extended one has too", EMULATED, "        cpu:\n          type: integer\n", "        virtualMedia:\n          type: integer\n          description: Again.\n\n        cpu:\n          type: integer\n", "has fields of the implementation that it extends: ['virtualMedia']"),
    ("apis", "a kind that the extension of storage does not name", "apis/extensions/ibm-ceph/StorageObject/implementation.yaml", "    - StoragePool\n", "", "the extension ibm-ceph does not serve StoragePool (interfaces.unsupported)"),
    ("apis", "a kind of another interface", STORAGE, "    - StoragePool\n", "    - StoragePool\n    - Registry\n", "StorageObject does not serve the kind Registry"),
    ("apis", "a storage implementation that names no kinds", STORAGE, "  kinds:\n    - Bucket\n    - FileSystem\n    - ObjectGateway\n    - ObjectUser\n    - StoragePool\n    - StorageResource\n\n", "", "names its `kinds`, and no other one does"),
    ("apis", "a kind that an extension brings", "apis/extensions/ceph/StoragePool.yaml", "", "apiVersion: bootwright.io/v1alpha1\nkind: KindDefinition\nmetadata:\n  name: Volume\n\nspec: {}\n", "an extension brings no KindDefinition"),
    ("apis", "a tool version from a field that does not exist", OPENSHIFT, "versionFrom: spec.version\n", "versionFrom: spec.number\n", "names no field of KubernetesCluster: spec.number"),
    ("apis", "an example call with an object that its kind refuses", "apis/core/interfaces/examples/boot.yaml", '            macAddress: "52:54:00:12:34:56"\n', '            macAddress: "none"\n', "hardware.hostRef.nics[0].macAddress: 'none' does not match"),
    # the objects of an environment
    ("apis", "an extension that the catalog lacks", f"{EXAMPLE}/infra/services/artifactserver-artifact-server.yaml", "  extension: nginx\n", "  extension: apache\n", "the catalog has no extension apache"),
    ("apis", "an extension that serves another kind", f"{EXAMPLE}/infra/services/artifactserver-artifact-server.yaml", "  extension: nginx\n", "  extension: squid\n", "no extension squid has the interface ArtifactServer"),
    ("apis", "a default that chooses an extension", ENVIRONMENT, "    MachineOS:\n", "    MachineOS:\n      extension: rhel\n", "choose an extension or hold a `config` (ENVIRONMENT-21)"),
    ("apis", "a default for a field that only the object states", ENVIRONMENT, "  defaults:\n", "  defaults:\n    NTPServer:\n      address: 192.0.2.9\n\n", "or for one that only the object states"),
    ("apis", "a field of a managed service in one that others run", f"{EXAMPLE}/infra/services/dnsserver-default-01.yaml", "  address: 192.0.2.2\n", "  address: 192.0.2.2\n  machineRef: controller\n", "False schema does not allow 'controller'"),
    ("apis", "an object that names no extension and does not say that others run it", f"{EXAMPLE}/infra/services/dnsserver-default-01.yaml", "  managed: false\n", "", "'extension' is a required property"),
    ("apis", "a product of others that the catalog lacks", f"{EXAMPLE}/infra/services/dnsserver-default-01.yaml", "  managed: false\n", "  managed: false\n  extension: apache\n", "the catalog has no extension apache"),
    ("apis", "a default that says who runs a service", ENVIRONMENT, "  defaults:\n", "  defaults:\n    NTPServer:\n      managed: false\n\n", "or for one that only the object states"),
    ("apis", "the release of a cluster that others run", "apis/examples/blank-vm/input-files/binding.yaml", "", {"apis/examples/blank-vm/input-files/virtualization-host.yaml": "apiVersion: bootwright.io/v1alpha1\nkind: KubernetesCluster\nmetadata:\n  name: virtualization-host\n\nspec:\n  managed: false\n  extension: openshift\n  kubeconfigRef: host-access\n", "apis/examples/blank-vm/input-files/binding.yaml": "apiVersion: bootwright.io/v1alpha1\nkind: AddonBinding\nmetadata:\n  name: release\n\nspec:\n  addon:\n    name: openshift-release\n    version: 0.2.0\n\n  targets:\n    kind: KubernetesCluster\n    names:\n      - virtualization-host\n"}, "so its release is theirs (CLUSTERS-26)"),
    ("apis", "an extension whose required config is absent", f"{EXAMPLE}/infra/providers/ceph-bare-metal.yaml", "  extension: redfish\n", "  extension: libvirt\n", "spec.config: the extension libvirt needs ['machineRef'] there (DEFINITIONS-27)"),
    ("apis", "a storage resource of another type", f"{EXAMPLE}/clusters/ceph-stretch/resources/again.yaml", "", RESOURCE.format("client", "subvolumeRef: again\n    access: read"), "again is no subvolume"),
    ("apis", "a storage resource of a type that nobody knows", f"{EXAMPLE}/clusters/ceph-stretch/resources/again.yaml", "", RESOURCE.format("volume", "size: 1"), "the extension ibm-ceph has no volume (interfaces.unsupported)"),
    ("apis", "an add-on on a cluster of another extension", "apis/examples/blank-vm/input-files/binding.yaml", "", "apiVersion: bootwright.io/v1alpha1\nkind: AddonBinding\nmetadata:\n  name: networks\n\nspec:\n  addon:\n    name: nmstate\n    version: 0.2.0\n\n  targets:\n    kind: KubernetesCluster\n    names:\n      - virtualization-host\n", "takes only a KubernetesCluster of the extension openshift"),
    ("apis", "a table that names another target than the add-on", "apis/addons/acm/addon.yaml", "    kind: KubernetesCluster\n    extension: openshift\n", "    kind: KubernetesCluster\n    extension: okd\n", "the descriptor says KubernetesCluster (okd)"),
    ("apis", "a network on a type that makes none", f"{LAB}/examples/lab/network.yaml", "  providerRef: virtualization\n\n  ipv4:\n    cidr: 198.51.100.0/24\n\n  config:\n    bridge: bw-lab\n    hostAddress: 198.51.100.1\n", "  providerRef: lab\n\n  ipv4:\n    cidr: 198.51.100.0/24\n", "needs network, which the extension emulated-baremetal does not have"),
    ("apis", "an erase that the installer cannot do", RHEL, ("    - inventoryReport\n", "        - inventoryReport\n", "    inventoryReport: 4h\n"), "", "needs inventoryReport, which the extension rhel does not have"),
    ("apis", "one machine in two clusters", f"{EXAMPLE}/clusters/ocp-west/cluster.yaml", "machineRef: ocp-west-01\n", "machineRef: ocp-east-01\n", "the Machine ocp-east-01 is also a member of"),
    ("apis", "a cluster that does not install its members", OPENSHIFT, "    - bootsMembers\n", "", "disagree on who installs its operating system"),
    ("apis", "a key that stands twice", ENVIRONMENT, "  domains:\n", "  domains:\n    base: other.test\n", "the key base stands twice"),
    ("apis", "an anchor in an object", ENVIRONMENT, "  domains:\n", "  domains: &names\n", "an anchor, an alias or a tag"),
    ("apis", "a file that is no YAML", ENVIRONMENT, "  domains:\n", "  domains: [\n", "environment.yaml: while parsing"),
    ("apis", "an unknown field beside `spec`", ENVIRONMENT, "  name: cloud-platform\n", "  name: cloud-platform\n  annotations: {}\n", "'annotations' was unexpected"),
    ("apis", "a name that is no DNS label", ENVIRONMENT, "  name: cloud-platform\n", "  name: Cloud_Platform\n", "is no DNS label (OBJECTS-7)"),
    ("apis", "two objects in one file", ENVIRONMENT, "", "\n---\napiVersion: bootwright.io/v1alpha1\nkind: Environment\nmetadata:\n  name: second\nspec: {}\n", "holds more than one object"),
    ("apis", "a second environment", ENVIRONMENT, "", "\n---\napiVersion: bootwright.io/v1alpha1\nkind: Environment\nmetadata:\n  name: second\nspec: {}\n", "there is not exactly one (ENVIRONMENT-1)"),
    ("apis", "one object twice", SECRET, "", "\n---\napiVersion: bootwright.io/v1alpha1\nkind: Secret\nmetadata:\n  name: internal-ca\nspec: {}\n", "Secret/internal-ca is already in"),
    ("apis", "two clusters with one name", f"{EXAMPLE}/clusters/ceph-stretch/cluster.yaml", "  name: ceph-stretch\n", "  name: ocp-east\n", "has the same name (OBJECTS-8)"),
    ("apis", "an input given twice", SERVICES, "    from:\n", "    from:\n      redisImage:\n        bindingRef: data-foundation\n        outputRef: blockStorageClass\n\n", "the input redisImage is given twice (BINDINGS-8)"),
    ("apis", "an input of another group", SERVICES, "    objects:\n", "    objects:\n      database: cloud-gitlab-lfs\n", "the input database belongs to `secrets` (BINDINGS-8)"),
    ("apis", "a value of another type", SERVICES, "bucketPrefix: cloud-gitlab\n", "bucketPrefix: 7\n", "the input bucketPrefix is no string (BINDINGS-9)"),
    ("apis", "a required input that is absent", SERVICES, "      lfs: cloud-gitlab-lfs\n", "", "leaves out the required inputs ['lfs'] (BINDINGS-8)"),
    ("apis", "a Secret of another type", SERVICES, "      redis: gitlab-redis\n", "      redis: gitlab-redis-tls\n", "input redis: the Secret gitlab-redis-tls has the type"),
    ("apis", "an output that the other add-on does not deliver", SERVICES, "outputRef: blockStorageClass\n", "outputRef: blockClass\n", "delivers no output blockClass (BINDINGS-12)"),
    ("apis", "an output of a binding on another cluster", f"{EXAMPLE}/addon-bindings/data-foundation.yaml", "            - hub\n", "", "data-foundation has no add-on run on hub-east (BINDINGS-12)"),
    ("apis", "an override for a cluster that the binding does not have", NETWORKS, "          - ocp-west\n", "          - hub-east\n", "an override names ['hub-east'], which the binding does not select (BINDINGS-15)"),
    ("apis", "a gate that no extension has", "apis/addons/acm/addon.yaml", "        - name: install-plan\n          extension: openshift\n", "        - name: install-plan\n          extension: libvirt\n", "needs the gate of libvirt, which no extension has"),
    # the order of the steps
    ("plan", "a step for a kind that only describes", "apis/core/LDAPServer.yaml", "  step: never\n", "  step: always\n", "only the definitions give the step LDAPServer/"),
    ("plan", "a kind that lost its step", "apis/core/Network.yaml", "  step: always\n", "  step: never\n", "the definitions give no step Network/"),
    ("plan", "a key pair that no longer counts as a need", MACHINE, "                x-change: live\n                x-ref: Secret\n", "                x-change: live\n                x-ref: Secret\n                x-order: false\n", "the definitions miss the need Secret/"),
    ("plan", "a host whose login no longer counts as a need", MACHINE, "            x-ref: BareMetalHost\n", "            x-ref: BareMetalHost\n            x-order: false\n", "the definitions miss the need Secret/"),
    ("plan", "a need that the recorded plan does not have", "apis/core/Fleet.yaml", "        x-ref: KubernetesCluster\n        x-order: false\n", "        x-ref: KubernetesCluster\n", "only the definitions need"),
    ("plan", "a need that the recorded plan of a second example misses", "apis/examples/standalone/plan.golden", "NTPServer/time | needs | Machine/controller\n", "NTPServer/time | needs | -\n", "apis/examples/standalone: NTPServer/time: only the definitions need Machine/controller"),
    ("apis", "a Secret that a step fills and Bootwright generates", GITKEY, FILLED, FILLED + "\n  generate:\n    username: gitlab\n", "fills the Secret gitlab-object-key, which has a `generate` block (SECRETS-97)"),
    ("apis", "two objects that fill one Secret", f"{EXAMPLE}/clusters/ceph-stretch/gitlab-buckets/second.yaml", "", "apiVersion: bootwright.io/v1alpha1\nkind: ObjectUser\nmetadata:\n  name: second\n\nspec:\n  clusterRef: ceph-stretch\n  objectGatewayRef: rgw-default\n  accessKeyRef: gitlab-object-key\n", "fills too (SECRETS-97)"),
    ("apis", "a produced value that goes into no Secret", STORAGE, "      into: accessKeyRef\n", "      into: objectGatewayRef\n", "`into` of access-key names no field of ObjectUser"),
    ("apis", "a secret part that counts as public", STORAGE, "        - username\n", "        - password\n", "'password' is not one of ['username']"),
    ("apis", "a public part of a type that has none", STORAGE, "    - name: access-key\n      type: usernamePassword\n", "    - name: access-key\n      type: token\n", "which has no `public` part (SECRETS-100)"),
    ("plan", "a Secret that no longer waits for the step that fills it", STORAGE, "      into: accessKeyRef\n", "", "only the definitions need Secret/gitlab-object-key"),
    ("plan", "a capability that no longer counts as a need", "apis/extensions/kubevirt/MachineProvider/implementation.yaml", "          x-capability-on: hostClusterRef\n", "", "the definitions miss the need AddonBinding/"),
    # the runbook of an example
    ("apis", "a shipped implementation that cannot write a runbook", "apis/extensions/chrony/NTPServer/implementation.yaml", "    - runbook\n", "    - plan\n", "it lacks the feature `runbook` (EXTENSIONS-26)"),
    ("apis", "a runbook of older input", "apis/examples/existing-host/input-files/front.yaml", "192.0.2.32", "192.0.2.33", "is not the input beside it (STATE-127)"),
    ("apis", "a page for no step", "apis/examples/existing-host/plan.golden", "DNSServer/names | needs", "DNSServer/other | needs", "these pages no step"),
    ("apis", "a change that leads to a page that can be rewritten", f"{BOOK}/changes/0001/README.md", "](LoadBalancer/front.md)", "](../../build/LoadBalancer/front.md)", "a change leads to a page that can be rewritten"),
    ("apis", "a page that names a missing file", f"{BOOK}/build/DNSServer/names.md", "feed \"$(fill dnsmasq.conf)\" on \"$BASTION_01\" install", "feed \"$(fill other.conf)\" on \"$BASTION_01\" install", "other.conf is missing"),
    ("apis", "a page of a change that names a missing file", f"{BOOK}/changes/0001/LoadBalancer/front.md", "$(fill before-haproxy.cfg)", "$(fill other.cfg)", "other.cfg is missing"),
    ("apis", "a page with a value of the start page", f"{BOOK}/build/DNSServer/names/dnsmasq.conf", "@@NAMES_RECORD_1_NAME@@", "bastion-01.example.test", "it shows the value of NAMES_RECORD_1_NAME"),
    ("apis", "a variable without a value", f"{BOOK}/README.md", "NAMES_PORT=53 ", "NAMES_GATE=53 ", "nothing gives a value to NAMES_PORT"),
    ("apis", "a Secret that the start page does not name", f"{BOOK}/README.md", "| `machine-key` |", "| `other-key` |", "these steps have no page"),
    # the knowledge base
    ("knowledge", "a note with a dead link", NOTE, "", "\n[x](nowhere.md)\n", "the link nowhere.md leads nowhere"),
    ("knowledge", "a note about a rule that does not exist", NOTE, "", "\nSee PLAN-999.\n", "PLAN-999 is no rule"),
    ("knowledge", "a note about a decision that does not exist", NOTE, "", "\nSee DEC-999.\n", "DEC-999 is no decision"),
    ("knowledge", "a note over its budget", NOTE, "", "\nword" * 2000, "the budget is 9216"),
    ("knowledge", "a note that the index does not name", "knowledge_base/ansible/other.md", "", "# Other\n", "it is not in the index"),
    ("knowledge", "a guide with a dead link", "apis/README.md", "", "\n[x](nowhere.md)\n", "the link nowhere.md leads nowhere"),
]


def copied(target, part=""):
    """The clean tree again, or one part of it, as hard links to one copy. Whoever changes a file replaces it (`changed`)."""
    target.parent.mkdir(parents=True, exist_ok=True)
    subprocess.run(["cp", "-al", str(CLEAN / part), str(target)], check=True)


def changed(path, text):
    path.unlink(missing_ok=True)
    path.write_text(text)


def core_words():
    """check-core finds a product word in Go code of the core, also inside a name, and takes other words."""
    with tempfile.TemporaryDirectory(prefix="bw-core-") as folder:
        tree = pathlib.Path(folder)
        copied(tree / "apis", "apis")
        subprocess.run(["git", "init", "-q", str(tree)], check=True)
        for name, text, status, expected in (
                ("internal/x/x.go", "worker ACME", 0, "1 core files, 0 product words"),
                ("internal/x/x.go", "newCephClient", 1, "internal/x/x.go:1: `ceph` belongs to"),
                ("internal/x/x.go", "RHEL9", 1, "internal/x/x.go:1: `rhel` belongs to"),
                ("extensions/ceph/x.go", "newCephClient", 0, "0 core files, 0 product words")):
            code = tree / name
            code.parent.mkdir(parents=True, exist_ok=True)
            code.write_text(f"package x // {text}\n")
            done = subprocess.run([sys.executable, "-I", str(HERE / CHECKS / "check-core.py"), "--repo", str(tree)], capture_output=True, text=True)
            code.unlink()
            if done.returncode != status or expected not in done.stdout:
                return False, f"check-core, {text} in {name}: {(done.stdout + done.stderr)[:300]}"
        return True, "check-core finds a product word only in the core"


def moved(name):
    """The tree still passes when one extension comes from another folder."""
    with tempfile.TemporaryDirectory(prefix="bw-moved-") as folder:
        tree, outside = pathlib.Path(folder) / "tree", pathlib.Path(folder) / "elsewhere" / name
        copied(tree)
        outside.parent.mkdir()
        shutil.move(tree / "apis/extensions" / name, outside)
        shutil.move(tree / "specs/extensions" / name, outside / "specs")
        lines = []
        for index in (tree / "specs/extensions/README.md", tree / "specs/addons/README.md"):  # their rows have no links to it any more
            changed(index, re.sub(rf"\[([^\]]*)\]\((?:\.\./extensions/)?{name}/[^)]*\)", r"\1", index.read_text()))
        for check in ("specs", "apis", "plan"):
            done = subprocess.run([sys.executable, "-I", str(tree / CHECKS / f"check-{check}.py"), "--extension", str(outside)], capture_output=True, text=True)
            lines += [line for line in (done.stdout + done.stderr).splitlines() if line.strip()][-1:] if done.returncode == 0 else [done.stdout + done.stderr]
            if done.returncode:
                return False, f"{name} from another folder, check-{check}: {' '.join(lines[-1].split())[:400]}"
        return True, f"{name} from another folder: {lines[-1]}"


def run(fault):
    check, what, file, old, new, expected = fault
    with tempfile.TemporaryDirectory(prefix="bw-fault-") as folder:
        tree = pathlib.Path(folder) / "tree"
        copied(tree)
        for name, text in new.items() if isinstance(new, dict) else ():  # a fault in more than one file
            changed(tree / name, text)
        if file and not isinstance(new, dict):
            path = tree / file
            if new is None and path.is_file():
                path.unlink()
            path.parent.mkdir(parents=True, exist_ok=True)
            text = path.read_text() if path.is_file() else ""
            text += "" if old or new is None else new
            for part in filter(None, old if isinstance(old, tuple) else (old,)):
                if part not in text:
                    return False, f"{what}: cannot be planted, {file} has changed"
                text = text.replace(part, new, 1)
            if new is not None:
                changed(path, text)
        script = tree / CHECKS / f"check-{check}.py"
        # A fault in an example shows in that example. The others are checked once, with the clean tree.
        example = re.match(r"(.*/input-files|apis/examples/[^/]+|apis/extensions/[^/]+/examples/[^/]+)/", file or "")
        folder = [tree / example[1], tree / example[1] / "input-files"] if example and check == "apis" else []
        only = [str(f) for f in folder if f.is_dir()][-1:]
        done = subprocess.run([sys.executable, "-I", str(script), *only], capture_output=True, text=True)
    lines = [line for line in (done.stdout + done.stderr).splitlines() if line.strip()]
    if not file:
        return done.returncode == 0, f"{what}: {lines[-1]}"
    hits = [line for line in lines if expected in line]
    return done.returncode == 1 and bool(hits), f"{what}: {(hits or lines or ['no message'])[0]}"


def main():
    with tempfile.TemporaryDirectory(prefix="bw-clean-") as folder:
        global CLEAN
        CLEAN = pathlib.Path(folder) / "tree"
        for part in ("specs", "apis", "knowledge_base", CHECKS):
            shutil.copytree(HERE / part, CLEAN / part, ignore=shutil.ignore_patterns("__pycache__", "*.go"))
        return test()


def test():
    clean = [(check, f"the clean tree, check-{check}", None, None, None, None) for check in ("specs", "apis", "plan", "knowledge")]
    names, faults = [p.parent.name for p in sorted((HERE / "apis/extensions").glob("*/extension.yaml"))], clean + FAULTS
    with ProcessPoolExecutor(os.cpu_count(), multiprocessing.get_context("fork")) as pool:  # a fork knows CLEAN
        moves = pool.map(moved, names)
        results = list(pool.map(run, faults))
        moves = list(moves)
        words = core_words()
    for good, line in [*results, *moves, words]:
        print("ok   " if good else "WRONG", line[:200])
    found = sum(good for good, _ in results[len(clean):])
    print(f"{found} of {len(FAULTS)} faults found; {sum(good for good, _ in results[:len(clean)])} of {len(clean)} checks pass on the clean tree; "
          f"{sum(good for good, _ in moves)} of {len(moves)} extensions pass from another folder")
    return 0 if all(good for good, _ in [*results, *moves, words]) else 1


if __name__ == "__main__":
    sys.exit(main())
