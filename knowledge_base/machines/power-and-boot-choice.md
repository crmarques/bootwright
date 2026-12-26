# A server is on, but it starts the old system instead of the medium

- **Rules:** REDFISH-24, REDFISH-25, REDFISH-26, MACHINES-107, CALLS-27
- **Source:** "seen" means on real iBMC controllers of xFusion/Huawei, firmware
  3.08.05.85 and 3.08.06.71
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/redfish_control.py`

## The choice of the boot device (seen)

- `PATCH` of the system with
  `{"Boot": {"BootSourceOverrideEnabled": "Once", "BootSourceOverrideTarget": "Cd"}}`.
  Read both values back.
- **`PowerState` says `On` minutes before the firmware reads `Once`.** iBMC reads the
  choice live while the firmware starts. In one run `Hdd` was written a few seconds
  after the power came on, so the old disk started. The run failed much later, at the
  SSH login.
- `Once` ends by itself. After an install, the machine starts its disk when the
  installer wrote an UEFI entry for it.
- When the choice is ignored, the old system starts and answers on port 22. Only a new
  SSH host key that was made for this install tells the two apart.
- One iBMC refused the choice `Hdd` with 412 after the install, while others took it
  ([answers](hardware-controller-answers.md)).

## Power (seen)

- iBMC offers `On`, `ForceOff`, `GracefulShutdown`, `ForceRestart`, `Nmi`,
  `ForcePowerCycle` and `PowerCycle`, but not `ForceOn`. The list is in
  `ResetType@Redfish.AllowableValues`, else behind `@Redfish.ActionInfo`.
- One machine answered 204 to `Reset` with `On` and stayed off. So read `PowerState`.
  `On` was there at the second read, after about 4 seconds.
- `On` only says that the chassis has power. It proves no start.
- A physical server needed more than 600 seconds until a live system from the medium
  answered on port 22. A limit of 1,800 seconds was enough.

## Proof, from weak to strong

1. `PowerState` is `On`: no proof.
2. The web server sees `GET` with ranges from the controller: the firmware reads the
   medium ([virtual media](virtual-media.md)).
3. A Kickstart ends with `poweroff`, so `Off` after `On` means that the installer ended.
   An old system that a person shuts down looks the same.
4. SSH answers with the host key that was made for this install.

## Firmware settings

The old code could write `Bios` settings, Secure Boot and the boot mode. No such write
was ever confirmed on hardware. What its reviews found: a reset also applies the waiting
changes of other people.

A TPM in `TrustedModules[]` with `InterfaceType` `TPM2_0` and `Status.State` `Enabled`
is there. When the list lacks it, nothing is proved. Old keys in a TPM can stop an
encrypted install, and only a person can clear them in the firmware.
