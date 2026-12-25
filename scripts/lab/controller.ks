# The answers for the install of the controller of the lab: a RHEL as a customer has it.
text
cdrom
eula --agreed
poweroff
lang en_US.UTF-8
keyboard us
timezone UTC --utc
timesource --ntp-server=192.0.2.5
network --bootproto=static --device=eno1 --ip=192.0.2.10 --netmask=255.255.255.0 --gateway=192.0.2.1 --nameserver=192.0.2.2 --hostname=controller.example.test --activate
rootpw --lock
user --name=admin --groups=wheel --lock
sshkey --username=admin "@KEY@"
selinux --enforcing
firewall --enabled --service=ssh
services --enabled=sshd,chronyd
ignoredisk --only-use=sda
zerombr
clearpart --all --initlabel
autopart --type=lvm --nohome
bootloader --append="console=tty0 console=ttyS0"

%packages
@^minimal-environment
chrony
tar
%end

%post
echo 'admin ALL=(ALL) NOPASSWD: ALL' > /etc/sudoers.d/admin
chmod 0440 /etc/sudoers.d/admin
# The packages of this host come from the DVD in its drive.
mkdir -p /mnt/dvd
echo '/dev/disk/by-label/RHEL-9-8-0-BaseOS-x86_64 /mnt/dvd iso9660 ro,nofail 0 0' >> /etc/fstab
for name in BaseOS AppStream; do
cat >> /etc/yum.repos.d/dvd.repo <<END
[dvd-$name]
name=RHEL 9.8 $name from the DVD
baseurl=file:///mnt/dvd/$name
gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-redhat-release
END
done
%end
