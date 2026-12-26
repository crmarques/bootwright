# IBM Storage Ceph

- **Area:** `ceph` (rules `CEPH-n`, codes `ceph.*`)
- **Owns:** What a cluster with `extension: ibm-ceph` has beside one with
  `extension: ceph`: the licence and Call Home
- **Related:** `specs/extensions/ceph/cluster.md`, `specs/extensions/ceph/resources.md`
- **Background:** `knowledge_base/ceph/licence-and-call-home.md`,
  `knowledge_base/ceph/packages.md`

## Model

`ibm-ceph` extends `ceph` in both interfaces. Its module calls the one of `ceph` and
adds the parts of this table. The rest of the build, the storage objects and every rule
of `ceph` are the same.

| Part | With `ibm-ceph` |
| --- | --- |
| Packages | From the public repository of IBM for release 9 on RHEL 9, when `config.packageRepository` is absent |
| Images | From the registry of IBM, with its login. `cp/ibm-ceph` is the usual `repositoryPrefix`. |
| Licence | `config.license.accept` is the word of the operator. The package `cephadm` and the image each ask for it. |
| **Call Home** | A module of the manager that reports to IBM. `config.callHome` says whether it runs. Without the field it does not. |

## Rules

- **CEPH-43** `validate` MUST refuse a cluster without `license.accept: true`
  (`ceph.invalid`). Only then `create` accepts the licence: for the one package
  installation with `ACCEPT_EULA=yes`, and at the bootstrap with
  `--automatically-accept-license`.
- **CEPH-200** After step 6 of the build, `create` MUST read in `ceph config-key ls`
  that the acceptance is stored (`mgr/cephadm/<version>_license_<hash>`). When it is
  not, `create` accepts again with `ceph orch accept-license` and reads again
  (`ceph.licence`). The bootstrap can report success and store nothing. While the
  acceptance is missing, `read` answers `partial`.
- **CEPH-201** Before that second acceptance, every monitor MUST have
  `mon_config_key_max_entry_size` of at least 1048576, read back from each one. The text
  of the licence is larger than the default limit.
- **CEPH-44** With `callHome: disabled`, `create` MUST bootstrap with
  `--disable-ibm-call-home` and read that the module `call_home_agent` is off. The
  acceptance of the licence turns it on.
- **CEPH-202** With `callHome: enabled`, `create` MUST set the proxy of the bootstrap
  Machine in `mgr/call_home_agent/proxy`. The module does not use the proxy of the host.
  Then it runs `ceph orch accept call-home-enabled`. Without this word, a health warning
  stays.
- **CEPH-203** The health code `CHA_ERROR_SENDING_REPORT` alone MUST NOT keep the
  cluster from being `present`. It says that IBM cannot be reached. `create` reports it
  in a note.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `ceph.licence` | CEPH-200 | Look for `accept-license` in `ceph log last 100 info cephadm`, then run `apply` again. With FIPS, some images cannot store the acceptance: see the README of `ibm-ceph`. |

## Kinds

- `StorageCluster`; the two fields are in
  `extensions/ibm-ceph/StorageCluster/implementation.yaml`
