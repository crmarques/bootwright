# RHEL vendor tools

- **Extension:** `rhel`
- **Owns:** The vendor tool and document of each effect that
  [updates](updates.md) has on a RHEL host
- **Related:** [updates](updates.md), [RHEL installs](install.md)

## Tools

The tools of an install are in [install](install.md).

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Register in the installer | The Kickstart `rhsm` command with `--organization`, `--activation-key`, `--rhsm-baseurl`, `--proxy`, and for a Satellite `--server-hostname` with the `not-satellite:` prefix. | [Kickstart commands](https://pykickstart.readthedocs.io/en/latest/kickstart-docs.html) |
| Trust a Satellite, in the installer and on the installed system (OS-29, RHEL-56) | Its CA bundle in `/etc/rhsm/ca/`, and the RHSM settings `server.hostname`, `server.prefix`, `server.port`, `server.insecure=0`, `rhsm.baseurl` and `rhsm.repo_ca_cert`. | [Changing a subscription service](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/10/html/automatically_installing_rhel/changing-a-subscription-service) |
| Set the registration proxy (RHEL-27) | `server.proxy_hostname` and `server.proxy_port` of `rhsm.conf`, with `subscription-manager config` | [Register with command line tools](https://docs.redhat.com/en/documentation/subscription_central/1-latest/html/getting_started_with_rhel_system_registration/assembly-basic-reg-rhel-cli) |
| Register a clone, read and remove a registration | `subscription-manager register`, `subscription-manager identity`, `subscription-manager unregister`. | [Register with command line tools](https://docs.redhat.com/en/documentation/subscription_central/1-latest/html/getting_started_with_rhel_system_registration/assembly-basic-reg-rhel-cli) |
| Move a registration to another Satellite (RHEL-48) | `subscription-manager unregister`, `config` and `refresh`; the RHSM D-Bus method `RegisterWithActivationKeys` | [Register with command line tools](https://docs.redhat.com/en/documentation/subscription_central/1-latest/html/getting_started_with_rhel_system_registration/assembly-basic-reg-rhel-cli), [RHSM D-Bus objects](https://www.candlepinproject.org/docs/subscription-manager/dbus_objects.html) |
| Change the content view (RHEL-36) | `subscription-manager environments --list` and `--set`, then `refresh` | [Content view environments](https://docs.redhat.com/en/documentation/red_hat_satellite/6.19/html/managing_content/managing-content-views-and-content-view-environments) |
| Set the release of the content during the install (RHEL-57) | The DNF variable `releasever`, as the file `/etc/dnf/vars/releasever` of the installer | [DNF configuration](https://dnf.readthedocs.io/en/latest/conf_ref.html) |
| Pin the release | `subscription-manager release --set` or `--unset`; on a system without registration, the `releasever` variable of dnf. | [Tie a system to a minor release](https://access.redhat.com/solutions/238533), [DNF commands](https://dnf.readthedocs.io/en/latest/command_ref.html) |
| Update the packages | `dnf upgrade --refresh`; in `rhel-update` the DNF Python API, `upgrade_all` and `do_transaction`, then a reboot | [DNF commands](https://dnf.readthedocs.io/en/latest/command_ref.html), [DNF base API](https://dnf.readthedocs.io/en/latest/api_base.html) |
| FIPS mode | The installer boot option `fips=1`; the state is read from `/proc/sys/crypto/fips_enabled`. | [Switching RHEL to FIPS mode](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/security_hardening/switching-rhel-to-fips-mode_security-hardening) |
| Encrypt the root disk | LUKS2 encryption of the Kickstart; `clevis luks bind` with the `tpm2` pin. | [Kickstart commands](https://pykickstart.readthedocs.io/en/latest/kickstart-docs.html), [Policy-based decryption](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/security_hardening/configuring-automated-unlocking-of-encrypted-volumes-using-policy-based-decryption_security-hardening) |
| Set the time servers (OS-63) | `/etc/chrony.conf`, `systemctl enable` and `restart` of `chronyd`, `timedatectl` | [RHEL time synchronization](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/configuring_basic_system_settings/configuring-time-synchronization_configuring-basic-system-settings), [chrony.conf(5)](https://chrony-project.org/doc/latest/chrony.conf.html) |
| Set the host name (OS-64) | `hostnamectl set-hostname` | [hostnamectl](https://www.freedesktop.org/software/systemd/man/latest/hostnamectl.html) |
| Limit the SSH sources (OS-65) | firewalld rich rules with `firewall-cmd` | [Rich language](https://firewalld.org/documentation/man-pages/firewalld.richlanguage.html), [firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html) |
| Set and observe the tuning profile | `tuned-adm profile` and `tuned-adm active` | [TuneD](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/8/html/monitoring_and_managing_system_status_and_performance/getting-started-with-tuned_monitoring-and-managing-system-status-and-performance) |
