# Virtual media ends with `ConnectionFailed`, `ConnectionOccupied` or a 400

- **Rules:** REDFISH-19, REDFISH-20, REDFISH-21, REDFISH-22, REDFISH-23, CALLS-27,
  MACHINES-107
- **Source:** "seen" means on real iBMC controllers of xFusion/Huawei, firmware
  3.08.05.85 and 3.08.06.71. The rest is marked.
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/redfish_control.py`

## The insert (seen)

- The body that works is exactly
  `{"Image": "<url>", "Inserted": true, "TransferProtocolType": "HTTPS"}`. iBMC requires
  `TransferProtocolType`.
- `VerifyCertificate` in the body gives 400 `Base.1.0.ActionParameterUnknown`, although
  the device shows a property with this name.
- An address with `http://` gives 400 `ActionParameterValueFormatError`: iBMC takes
  HTTPS, NFS or CIFS, never plain HTTP.
- The answer is 202 with `Location: /redfish/v1/TaskService/Tasks/<n>/Monitor`. Without
  `/Monitor` it is the task. A failed task has `TaskState` `Exception`, `TaskStatus`
  `Warning`, and **`Messages` is one object, not a list**. No completed task was ever
  captured. So the device decides, not the task.

## What the device shows (seen)

- The same CD is listed under the system and under the manager, with two addresses. An
  older note says that the list of the system answered 404 on some firmware.
- iBMC drops a port that is not the default one: `https://a:8443/x.iso` reads back as
  `https://a/x.iso`.
- An empty device can lack `Inserted` completely. `ConnectedVia: NotConnected` without
  an `Image` means empty; `URI`, `Applet` and `Oem` mean occupied. A client that also
  asked for `Inserted: false` refused real machines (that this field was missing is
  derived from the code).
- An eject answers 202. In the same second the device still shows the medium. An insert
  right then ends with `ConnectionOccupied`.

## `ConnectionFailed`: the controller could not fetch the medium

| Cause that was found | What works |
| --- | --- |
| The controller could not resolve or reach the host **name** | An address with the IP |
| The web server answered 404: the file had another SELinux label than its folder | `chcon --reference`, see [nginx](../services/nginx-image.md) |
| The controller does not trust the certificate of the web server | See below |
| **Old state in the controller** | Restart the controller |

The last one: three controllers opened one clean TLS 1.3 connection, sent one `HEAD`
that got 200, and never sent a `GET`. Each new try failed. Other machines with the same
firmware and settings worked. No repetition helped, only a restart of the controller, by
hand in its console or with `POST {"ResetType": "ForceRestart"}` to the action
`Manager.Reset`. The answer is 200 with an `error` object and `Base.1.0.Success`. Give
it up to 10 minutes to answer again. The power of the server does not change. Do not do
it while the controller serves several systems or holds a medium.

Weaker TLS ciphers on the web server never helped. The connection had been TLS 1.3 all
the time.

**What proves that the machine reads the medium:** the insert alone shows only one
`HEAD` in the log of the web server. After the power is on, the reading shows as many
`GET` with status 206 and ranges of 2,048 bytes, from the address of the controller. So
the server must support ranges, and a `HEAD` proves nothing.

## Trust in the web server

- iBMC: `HttpsTransferCertVerification` in the `SecurityService` of the manager decides
  (linked only below `Oem.<vendor>`). The flag of the device does not count then. In
  every capture it was `false`: the controller fetches without a check, and that needs
  no write.
- The import of an authority (`ImportRemoteHttpsServerRootCA`) needs the **issuer**, not
  the certificate of the server. Slots 5 to 8 are for file transfer. With
  `"Usage": "FileTransfer"` it has no recorded success. An older form with a fixed
  `RootCertId` 8 worked, with an account that had the right.
- An old program changed the setting, failed, and saved the changed value as "the
  original" at its second try. So the check stayed off for ever. Save the original once,
  before the first change.
- An RSA-2048 certificate with the IP in the subject alternative names and `serverAuth`
  is proven for a whole transfer. Other key types are not.

## Not known

- How long an image of 1 GB takes. It was never measured. Small images are safer.
- Whether some xFusion units need the vendor's action `VmmControl` with `Connect`. An
  old note says so. The standard action worked on all units that were seen.
