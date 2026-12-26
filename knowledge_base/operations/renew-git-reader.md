# Renewing the Git login of a GitOps engine by hand

- **Rules:** ENGINE-24, ENGINE-65, ARGOCD-12, GITLAB-31, GIT-87, SECRETS-111
- **Source:** the documents of GitLab and Argo CD. The first command was tried with `oc`
  on a local object. Nobody rehearsed the whole way.

The hand-over makes one deploy token per project, with the name `bootwright-read`, the
user name `git`, the scope `read_repository` and no end. So you renew it only when
somebody could have read it, or when your own rules demand it. With `managed: false`,
the login is your own, and it can have an end: then the Applications become `Unknown`
with an authentication error, and the cluster goes on as it is.

On each cluster, the login is a Secret `repository-<GitRepository>` in the namespace of
Argo CD (`openshift-gitops`). This lists them without a password:

```sh
oc -n "$namespace" get secret \
  -l argocd.argoproj.io/secret-type=repository \
  -o 'go-template={{range .items}}{{.metadata.name}} {{.data.url | base64decode}}{{"\n"}}{{end}}'
```

1. In GitLab, make a second [deploy
   token](https://docs.gitlab.com/user/project/deploy_tokens/) of this project: user
   name `git`, only `read_repository`. GitLab shows its value once. Leave the old one
   active.
2. On **every** cluster that reads this repository, change `password` in the Secret.
   Leave `url`, `username` and the label. Never put the password into Git or on the
   command line, where every account sees it. Take a file that only you can read and
   that has no line end at its end:
   `oc set data secret/<name> -n "$namespace" --from-file=password=<file>`.
3. Set the annotation `argocd.argoproj.io/refresh=hard` on one Application of this
   repository, and look that `status.sync.revision` is the newest commit and that
   `ComparisonError` is gone. A read from your own machine proves nothing about the
   cluster.
4. Revoke the old token. Then do step 3 again.
5. Bootwright does not know the new value. Store it with `bootwright secret set`, so
   that a later `apply` does not use the old one. For the name, see
   `bootwright secret list`.

## A new authority of the Git server

Add the new authority to the ConfigMap `argocd-tls-certs-cm`, under the host name,
**before** the server gets the new certificate. Keep the old one until then. The repo
server needs some time to see the change.
