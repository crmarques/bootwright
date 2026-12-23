# haproxy

`haproxy` teaches Bootwright load balancers with HAProxy, as a container on a
machine.

| Topic | Answer |
| --- | --- |
| Gives | Load balancers (`LoadBalancer`). It requires the extension `host-services`. |
| Limits | The service uses the Machine's network, so the bind address and port are real sockets (HOST-SERVICES-1). A changed image digest needs a new trust decision (HOST-SERVICES-3). An image login or trust bundle without `image` is refused (HOST-SERVICES-4). Two or more Machines share the addresses with keepalived: one serves at a time, and an open connection ends when they move (HAPROXY-2). Nothing decides between two Machines that no longer see each other (HAPROXY-6). |
| Rights | `host`: it needs network and root on each Machine that `machineRefs` names, to run the containers, their systemd units and firewalld, and to let HAProxy listen on an address that has not moved there yet (HOST-SERVICES-1, HOST-SERVICES-5, HAPROXY-4). |
| On the controller | Nothing more. A missing `podman` is installed on the Machine of the service (SERVICES-4). |
| From the operator | The rules require no login or license. For your own image, an optional login and CA bundle (SERVICES-68). |
| After an interruption | A continuation or recovery reuses the image digest (HOST-SERVICES-3). Only the observation of the step shows whether the container still runs. |
| A removal leaves | Images (HOST-SERVICES-7) and installed packages (SERVICES-4). |

The rules are in `haproxy.md`, and in `host-services.md` of the extension
`host-services`.
