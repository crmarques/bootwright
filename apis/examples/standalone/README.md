# A single time service

This example runs one time server on an existing controller. No Bootwright
build reads these files yet. They use the [definitions](../../README.md).

## What it needs

- A controller with an address that the clients reach.
- A check of who may reach UDP port 123 there.

## Files

| File in `input-files/` | Holds |
| --- | --- |
| `environment.yaml` | The domain. |
| `controller.yaml` | The controller and its address. |
| `time.yaml` | The time server, with `extension: chrony`. |

`plan.golden` is the plan that today's repository records for this example.

## Run it

Replace the documentation address with the controller's address.

```sh
bootwright controller install
bootwright validate --from-dir input-files
bootwright context init --name lab --from-dir input-files
bootwright context use --name lab
bootwright apply --kind NTPServer --name time --dry-run
bootwright apply --kind NTPServer --name time
```

Check that the address answers a time request. To change the upstream servers,
set `spec.upstreamSources` in `time.yaml`, run
`bootwright git update --from-dir input-files --local`, then `diff` and
`apply`. To retire the service, review
`bootwright destroy --kind NTPServer --name time --dry-run` first.
