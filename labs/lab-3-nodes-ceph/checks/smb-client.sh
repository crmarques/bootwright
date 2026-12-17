#!/usr/bin/env bash
#
# SMB check of lab-3-nodes-ceph: the user smbuser puts, gets and deletes one
# file on the share documents through each named gateway host, and a wrong
# password is refused.
#
# Run on a guest with samba-client:
#     smb-client.sh PASSWORD_FILE SERVER...
# PASSWORD_FILE holds the password of the Secret files-smb-user and nothing
# else. The password reaches smbclient through the environment, never through
# an argument. Each SERVER is the address of a host that runs the smb daemon.
set -euo pipefail
umask 077

(($# >= 2)) || { echo "usage: smb-client.sh PASSWORD_FILE SERVER..." >&2; exit 2; }
password_file=$1
shift
dir=$(mktemp -d /var/tmp/lab-smb.XXXXXXXX)
trap 'rm -rf -- "$dir"' EXIT

PASSWD=$(< "$password_file")
export PASSWD
head -c 1048576 /dev/urandom > "$dir/in"
want=$(sha256sum < "$dir/in")

for server in "$@"; do
  share="//$server/documents"
  smbclient "$share" -U smbuser -c "put $dir/in smb-canary"
  smbclient "$share" -U smbuser -c "get smb-canary $dir/out"
  got=$(sha256sum < "$dir/out")
  [[ $got == "$want" ]] || { echo "the checksum of the read-back from $server differs" >&2; exit 1; }
  smbclient "$share" -U smbuser -c "del smb-canary"
  rm -f -- "$dir/out"
done

if denial=$(PASSWD="wrong-$RANDOM-$RANDOM" smbclient "//$1/documents" -U smbuser -c ls 2>&1); then
  echo "a wrong password was accepted" >&2
  exit 1
fi
grep -qF NT_STATUS_LOGON_FAILURE <<< "$denial" || { echo "the refusal is not a logon failure: $denial" >&2; exit 1; }
echo "smb client check: OK"
