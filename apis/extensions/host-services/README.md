# host-services

`host-services` holds what the extensions of services on a machine share. No
object names it, and `extension add` never asks for it by itself.

| Topic | Answer |
| --- | --- |
| Gives | The roles that run a service as a container. `chrony`, `distribution`, `dnsmasq`, `haproxy`, `mirror-registry`, `nginx` and `squid` require it. |
| Limits | It has no interface. |
| Rights | None: each extension that requires it states its own. |
| On the controller | Nothing more. |
| From the operator | Nothing. |
| After an interruption | A continuation or recovery reuses the image digest (HOST-SERVICES-3). Only the observation of the step shows whether the container still runs. |
| A removal leaves | Images (HOST-SERVICES-7) and installed packages (SERVICES-4). |

The rules are in `host-services.md`.
