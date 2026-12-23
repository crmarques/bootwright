# redfish

`redfish` teaches Bootwright physical machines behind a hardware controller that
speaks Redfish.

| Topic | Answer |
| --- | --- |
| Gives | Machines (`MachineProvider`), with the features `firmware`, `restartController` and `trustMedia`. |
| Limits | The BMC is called directly, never through a proxy (MACHINES-17). A BMC that cannot verify the artifact server blocks the Machine (MACHINES-19). `unverified` is set only on the host, never in a default (MACHINES-20). Full certificate slots refuse the import (REDFISH-5). |
| Rights | `network`: it talks to the Redfish API of each BMC (MACHINES-17). |
| On the controller | Nothing more. |
| From the operator | A BMC login, on the host or in the provider defaults. For `certificate` verification, one server certificate per host (REDFISH-1). |
| After an interruption | Nothing of its own: once the stop of the last attempt is admitted (SAFETY-56), the step is observed, then continued or blocked (PLAN-26). |
| A removal leaves | After a media eject, the imported certificate is removed (REDFISH-6). Under `unverified`, the BMC's media check stays off unless `restoreVerification: true` (REDFISH-3). |

The rules are in `redfish.md`.
