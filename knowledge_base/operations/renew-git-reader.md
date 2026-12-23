# Renewing the Git login of a GitOps engine by hand

- **Rules:** ENGINE-48, ARGOCD-12, ARGOCD-13
- **Source:** the handover guide of main; the fields of the output template
  were tried with `oc` on a local object, the procedure was not rehearsed

The login is a repository `Secret` in the engine namespace. A managed one
carries the grant id and the renewal date as annotations. This lists them
without showing a password:

```sh
oc -n "$namespace" get secret \
  -l argocd.argoproj.io/secret-type=repository \
  -o 'go-template={{range .items}}{{.metadata.name}} {{.data.url | base64decode}}{{with .metadata.annotations}} {{index . "bootwright.io/git-reader-id"}} {{index . "bootwright.io/git-reader-expires-at"}}{{end}}{{"\n"}}{{end}}'
```

1. Write down the grant id that the Secret shows now: step 3 overwrites it.
   Check identity, scope and renewal date at the Git service. For an external
   Git service use its credential inventory.
2. Issue a new login, store it safely, and keep the old one active:
   - GitLab: a [project deploy token](https://docs.gitlab.com/api/deploy_tokens/)
     with only `read_repository`, for this engine and project.
   - Gitea: a restricted collaborator that reads this repository alone, and a
     token for it (`gitea admin user generate-access-token`).
3. With the platform's secret tooling, replace `username` and `password`
   together in the
   [repository Secret](https://argo-cd.readthedocs.io/en/latest/operator-manual/declarative-setup/).
   Keep the URL, the repository label and TLS verification. Update the id and
   expiry annotations in the same operation. Never put the password in Git, in
   command arguments or in logs.
4. Force a repository refresh and verify that a new protected commit reaches the
   intended cluster. Check that other projects stay unreadable.
5. Revoke the old grant by the id from step 1, and verify a second fresh fetch.

Repeat for every reader. Retire the controller's grants separately, once no
client needs them.

For a CA change, give the repo servers both the old and the new authority
before the certificates change.
