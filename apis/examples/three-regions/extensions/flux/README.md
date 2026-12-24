# flux

`flux` teaches Bootwright Flux as the GitOps engine of a cluster. It is an
example of an engine that is not in the catalog of Bootwright.

| Topic | Answer |
| --- | --- |
| Gives | GitOps engines (`GitOpsEngine`). The add-on `flux` of this example installs one. |
| Limits | Flux applies a `Kustomization` as soon as it renders it, so it cannot show its own rendering of a child that is held (ENGINE-55, COMPATIBILITY-48). It has no object like a project: the limits of a layer are the service account that a `Kustomization` impersonates and its roles. |
| Rights | `cluster`: the login of the cluster of the engine. |
| On the controller | Nothing more. |
| From the operator | `config.interval`: how often a source asks the Git server. |
| After an interruption | The step is observed first. A `Kustomization` with `suspend: true` applies nothing. |
| A removal leaves | What a `Kustomization` with `prune: false` applied. |
