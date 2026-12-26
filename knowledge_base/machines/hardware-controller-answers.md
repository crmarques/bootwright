# A hardware controller answers 200 with an `error`, or 400 for a missing right

- **Rules:** REDFISH-1, REDFISH-16, REDFISH-17, REDFISH-18, MACHINES-12, MACHINES-99
- **Source:** "seen" means on real iBMC controllers of xFusion/Huawei, firmware
  3.08.05.85 and 3.08.06.71. No other vendor was ever seen on hardware: iDRAC, iLO,
  Supermicro and OpenBMC are unknown.
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/redfish_control.py`
  and `redfish_discovery.py` beside it

## Status codes that mean something else (seen)

| Answer | Meaning |
| --- | --- |
| 200 with an `error` object and the message id `Base.1.0.Success` | Success. iBMC does this for `ComputerSystem.Reset` and `Manager.Reset`. |
| 400 with `<registry>.PropertyModificationNeedPrivilege` | The account lacks a right. It is no error in the request. |
| 403 with `Base.1.0.InsufficientPrivilege` | The same, for the import of a certificate authority |
| 501 with `PropertyModificationNotSupported` | The property is read-only, for example `VirtualMedia.VerifyCertificate`. Other controllers may say 400 or 405. |
| 412 to a `PATCH` of `Boot` | See below |

So decide by the message id and never by the presence of `error`.

## Rights of the account

- HTTP Basic on every request is enough. No session was ever needed, and a session token
  gives no other rights (DSP0266).
- The right for virtual media is not the right "Security Configuration". The fixed roles
  Operator and Common User of iBMC lack the second one. A `GET` of the service still
  answers 200, so reading proves no right to write.
- A loop that repeats every failure sent one wrong password four times. That can lock
  the account.

## A proxy looks like a refusal

`urllib` of Python reads `https_proxy` by itself, and it ignores a CIDR in `no_proxy`.
The 403 of the proxy then looks like one of the controller. For a BMC, use an opener
with an empty proxy table: `ProxyHandler({})`.

## `ETag` and 412

- Some firmware answers 412 to a `PATCH` without `If-Match`. Take the tag from the
  header `ETag`, else from `@odata.etag` (read in documents). Whether iBMC needs it is
  not known. It sends the header, so send it back.
- Seen: one iBMC answered 412 to the kept tag and also to `*`, while others of the same
  model accepted the same request. The old code then read again and sent again after 5
  and 10 seconds. The reason is assumed: the tag changes while the state of the machine
  changes.

## Links in answers

- One address can serve several systems, for example in a blade chassis. The first
  member of `Systems` can be the wrong server.
- All links that were seen were relative. One that names another host would get the
  login.

## TLS of the controller

- Its clock is often wrong. A certificate for a server that a BMC contacts should be
  valid from one day ago.
- From Python 3.13 on, the default context is strict: an old certificate of a BMC can
  fail there and pass with an older Python. An older Python needs the self-signed root
  in the bundle, not only the issuing authority.
- A refused certificate is an answer. Do not treat it as "no answer" and wait.

## YAML

Write `"On"` and `"Off"` in quotes. Without them, a YAML 1.1 reader makes booleans of
these power states.
