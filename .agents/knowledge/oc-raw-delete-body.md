# `oc delete --raw` sends a DeleteOptions body

Observed 2026-12-08 for audit 010 WP8.64 (online add-on removal, B769).

A plain `oc delete <kind> <name>` carries no precondition, so it can delete an
object that replaced the one a receipt names. The uid precondition travels
only in a `DeleteOptions` body.

- `oc` vendors upstream `k8s.io/kubectl`: `openshift/oc` `release-4.18`
  pins `k8s.io/kubectl v0.31.1`. In both `release-4.18` and `release-4.21`,
  `vendor/k8s.io/kubectl/pkg/cmd/delete/delete.go` runs
  `rawhttp.RawDelete(restClient, o.IOStreams, o.Raw, o.Filenames[0])` when
  `--raw` is given with one `-f`, and `vendor/k8s.io/kubectl/pkg/rawhttp/raw.go`
  builds `restClient.Delete().RequestURI(url).Body(data)`, `data` being
  standard input for `-f -`. So `oc delete --raw <path> -f -` sends standard
  input as the DELETE body.
- `--raw` refuses `--output`, a URL file and more than one file, and needs a
  URL path, not a kind: the plural is read from the served discovery document
  (`oc get --raw /api/v1` or `/apis/<group>/<version>`), never guessed.
- A failed raw request prints `Error from server (<Reason>): ...`, so
  `NotFound` and `Conflict` (a failed uid precondition) are read by status
  reason, never by message.

The oldest release this build plans is 4.18. A release whose vendored
`kubectl` lacks this path must refuse the online removal rather than delete
without the precondition.
