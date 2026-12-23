# distribution

`distribution` teaches Bootwright image registries with CNCF Distribution, as a
container on a machine.

| Topic | Answer |
| --- | --- |
| Gives | Image registries (`Registry`), with the feature `fill`. It requires the extension `host-services`. |
| Limits | The service uses the Machine's network, so the bind address and port are real sockets (HOST-SERVICES-1). A changed image digest needs a new trust decision (HOST-SERVICES-3). An image login or trust bundle without `image` is refused (HOST-SERVICES-4). A removal deletes the images that it holds (HOST-SERVICES-7). |
| Rights | `host`: it needs network and root on the Machine that `machineRef` names, to run the container, its systemd unit and firewalld (HOST-SERVICES-1, HOST-SERVICES-5). |
| On the controller | Nothing more. A missing `podman` is installed on the Machine of the service (SERVICES-4). |
| From the operator | The rules require no login or license. For your own image, an optional login and CA bundle (SERVICES-68). |
| After an interruption | A continuation or recovery reuses the image digest (HOST-SERVICES-3). Only the observation of the step shows whether the container still runs. |
| A removal leaves | Images (HOST-SERVICES-7) and installed packages (SERVICES-4). |

The rules are in `distribution.md`, and in `host-services.md` of the extension
`host-services`.
