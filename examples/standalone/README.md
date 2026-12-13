# A single time service

This [blueprint](input-files) uses an existing controller and one managed
time server. Replace the documentation address with an address already
assigned to the controller. Provide the approved image, check who may
reach UDP 123 and verify the controller prerequisites before applying.

The [CLI contract](../../specs/cli/commands.md) describes this workflow.
The [offline service test](../../internal/cli/service_test.go) substitutes
synthetic service responses. Live controller acceptance is pending.

```sh
bootwright validate --from-dir input-files
bootwright context init --name lab --from-dir input-files
bootwright context use --name lab
bootwright apply --kind NTPServer --name time --dry-run
bootwright apply --kind NTPServer --name time
```

The service requires the controller. Verify a time response on the named
endpoint. Check upstream synchronization separately if clients need it.
A second apply should report zero writes. Expect no remote repository,
engine or repository sync timer.

For a later change, set `spec.managed.upstreamSources` in [time.yaml](input-files/time.yaml)
to reachable sources. Commit the complete input tree with
`bootwright context update --from-dir input-files --local`, review
`bootwright diff --observe` and apply again. Back up the context and
independent recovery material. After a restore, verify the endpoint and
exercise another blueprint change. To retire the service, review
`bootwright destroy --kind NTPServer --name time --dry-run` first. Keep the
provided controller and its existing resources.
