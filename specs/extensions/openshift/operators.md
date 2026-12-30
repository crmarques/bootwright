# Operators of the catalog

- **Extension:** `openshift` (rules `OPENSHIFT-n`, codes `openshift.*`)
- **Owns:** `programs/approve-install-plan.py`: the approval of the first version of an
  operator, for every add-on that installs one
- **Related:** `gitops/addons.md`, `lifecycle/handover.md`, [install](install.md)
- **Background:** `knowledge_base/openshift/operators-and-olm.md`

## Model

The Operator Lifecycle Manager (OLM) of a cluster installs operators from catalogs.

| Resource | Meaning |
| --- | --- |
| `CatalogSource` | One catalog |
| `Subscription` | The wish for one operator: catalog, `channel`, `startingCSV`, and who approves |
| CSV (`ClusterServiceVersion`) | One version of one operator |
| `InstallPlan` | One install or upgrade: a list of CSVs, and `approved` |

With the approval `Automatic`, OLM installs `startingCSV` and then at once every later
version. So each Subscription of an add-on is `Manual`, and somebody must approve. For
the first version, that is this program. It runs as a step right after the one that
applies the Subscription:

```yaml
- name: approve
  program:
    extension: openshift
    path: approve-install-plan.py

    config:
      namespace: cert-manager-operator
      subscription: openshift-cert-manager-operator
      catalogInput: catalogSource

      csvInputs:
        - startingCSV
  ready:
    - condition:
        apiVersion: apiextensions.k8s.io/v1
        kind: CustomResourceDefinition
        name: certificates.cert-manager.io
        type: Established
  timeout: 30m
```

| Field of `config` | Meaning |
| --- | --- |
| `namespace`, `subscription` | The Subscription. The add-on created it, or another operator did. |
| `catalogInput` | The value input with the name of the `CatalogSource` |
| `catalog` | That name itself, for a catalog that the add-on brings |
| `csvInputs` | The value inputs with the CSVs that the plan must hold, all of them and no other |

An operator that installs a second one, whose Subscription is `Manual` too, needs a
second step with another `config`. An example is `multicluster-engine`, which the add-on
`acm` approves this way.

After the first version, Bootwright approves nothing. The operator of the platform
changes `channel` and `startingCSV` in Git and then approves the new plan (README).

## Rules

### In an add-on

- **OPENSHIFT-144** Every Subscription in an add-on MUST have
  `installPlanApproval: Manual` and a `startingCSV` from a value input, and a step with
  this program MUST follow it.
- **OPENSHIFT-145** A `CatalogSource` in an add-on MUST name its image by digest. With a
  tag, the wanted CSV can disappear from the catalog.
- **OPENSHIFT-146** `config` MUST have `namespace`, `subscription`, `csvInputs` and
  exactly one of `catalog` and `catalogInput`. Each input that it names MUST be a value
  input of the add-on (`input.invalid`).

- **OPENSHIFT-157** An Argo CD that an add-on installs MUST call a Subscription healthy
  while its CSV is installed and only a newer version waits for its approval. Argo CD
  before 3.5 calls this `Progressing` for ever, and then no hand-over ends. When that CSV
  is `startingCSV`, a catalog without an answer MUST NOT count either: OLM asks every
  catalog, also those that nobody uses.

### The approval

- **OPENSHIFT-147** The program MUST approve only the InstallPlan that the Subscription
  names in `status.installPlanRef`, and only when every row holds.

  | What | Must be |
  | --- | --- |
  | Subscription | `Manual`, with the expected catalog in `openshift-marketplace`, and the first of the CSVs as `startingCSV` |
  | InstallPlan | The UID of the reference, not approved, with this Subscription as an owner |
  | Its CSVs | Exactly those of `csvInputs`, in any order |
  | The source of each bundle | The expected catalog |

- **OPENSHIFT-154** The program MUST approve nothing while another namespace has a
  Subscription of the same package, or a CSV of it that is no copy (`safety.foreign`).
  Both would share the CRDs, and the approval could change the operator of others.
- **OPENSHIFT-148** The approval MUST be one patch that also tests the UID, the CSVs and
  `approved: false`. When the plan changed after the check, the API refuses the patch,
  and the program starts again with the reading.
- **OPENSHIFT-149** A plan that does not fit MUST stay as it is
  (`openshift.not-approved`). The message has the expected and the found value of each
  row that differs. The program never approves another plan, also not for a later
  version.
- **OPENSHIFT-150** While no plan exists, the program MUST wait and show the message of
  the Subscription. As long as a catalog gives no answer, it only names the catalog and
  how to see why: a slow line can need long for its image. Else `ResolutionFailed` ends
  the call after 15 minutes (`openshift.not-approved`).

### The end

- **OPENSHIFT-151** The step MUST be done only when `status.installedCSV` of the
  Subscription is the first CSV, and every CSV of `csvInputs` is `Succeeded`. When that
  is so at the start, the program changes nothing.
- **OPENSHIFT-152** When another version is installed already, the program MUST end with
  `openshift.not-approved` and name both versions.
- **OPENSHIFT-153** The `remove` of the program MUST do nothing: the CSV goes with the
  namespace of the add-on.

A CSV that is `Succeeded` does not prove that the API of the operator answers. So
`ready` of the step checks the CRD that the next step needs. It names no version: the
same add-on then also fits after an upgrade.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `openshift.not-approved` | OPENSHIFT-149, OPENSHIFT-150, OPENSHIFT-152 | Compare catalog, channel and CSV of the binding with what the message shows. `oc get packagemanifest <package> -n openshift-marketplace` lists what the catalog offers. Correct the binding, then run `apply` again. |

## Kinds

- `Addon`: a step with `program.extension: openshift`
