# tuned-profile

Sets the TuneD profile of a machine, for example `throughput-performance` for storage
hosts. It delivers nothing.

| Step | Does |
| --- | --- |
| `profile` | The program `set-profile.py`, over SSH as described below |

The program:

1. Looks at `tuned-adm active` and at the service. When the profile is active already,
   it changes nothing.
2. Refuses a profile that `tuned-adm list` does not show.
3. Runs `systemctl enable --now tuned` and `tuned-adm profile <profile>`.
4. Waits until `tuned-adm active` shows exactly this profile, then runs `tuned-adm
   verify`. A setting that differs is a note, not an error: some hardware does not have
   it.

## What must exist before

The package `tuned` on the machine, which the standard install of RHEL has.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | `systemd` starts `tuned`, which sets the profile at each start. |
| Change | `tuned-adm profile <name>`. `tuned-adm recommend` names the standard one. |
| Renew | Nothing |
| Upgrade | With the packages of the machine |
| Restore | The same command after a new install |

Vendor:
[TuneD](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/monitoring_and_managing_system_status_and_performance/getting-started-with-tuned_monitoring-and-managing-system-status-and-performance).

## Owner mark and removal

`/etc/bootwright/tuned-profile.json` on the machine, with the former profile. `remove`
brings back this profile, unless a person chose another one meanwhile.
