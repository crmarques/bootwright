"""The runbook: what a person types to get the same file server."""

import os

from lib import firewall, parts

PULL = """\
id=$(on %(host)s podman pull --quiet --tls-verify=true "%(image)s")
digest=$(on %(host)s podman image inspect --format '{{.Digest}}' "$id")
[[ "%(image)s" != *@* ]] || digest=$(cut -d @ -f 2 <<< "%(image)s")
%(prefix)s_PINNED_IMAGE="%(repository)s@$digest"
"""

WRITE = """\
file="%(file)s"
folder="%(folder)s"
found=$(on %(host)s find "%(units)s" "$folder" -maxdepth 1 \\
  '(' -path "$file" -o -path "$folder/conf" -o -path "$folder/log" ')')
if [ -n "$found" ]; then
  owner=$(on %(host)s head -n 1 "$file")
  [ "$owner" = "%(owner)s" ] ||
    stop "This belongs to somebody else: $file"
fi

certificate=$(cat "%(certificate)s")
authority=$(cat "%(authority)s")
[[ $certificate == *"$authority"* ]] || certificate+=$'\\n'$authority
printf '%%s\\n' "$certificate" > "$FILES/tls.crt"
content=$(cat "$FILES/unit" "$FILES/nginx.conf" "$FILES/tls.crt" | sha256sum | cut -d ' ' -f 1)
sed -i "s|^Label=bootwright.io/content=|&$content|" "$FILES/unit"

on %(host)s install -m 0644 "$FILES/unit" "$file"
on %(host)s install -d -m 0700 "$folder/conf" "$folder/log"
on %(host)s install -m 0600 "$FILES/nginx.conf" "$FILES/tls.crt" "$folder/conf/"
on %(host)s install -m 0600 "%(key)s" "$folder/conf/tls.key"
"""

START = """\
unit="%(unit)s"
source=$(on %(host)s systemctl show --property=FragmentPath --value "$unit.service")
case $source in
  '' | /run/systemd/generator/*) ;;
  *) stop "The unit $unit comes from another file: $source" ;;
esac
owner=$(on %(host)s podman ps --all --filter "name=^$unit$" --format 'owner={{.Label "bootwright.io/owner"}}')
[ -z "$owner" ] || [ "$owner" = "owner=%(mark)s" ] ||
  stop "The container $unit belongs to somebody else."
holder=$(on %(host)s ss -H -l -t -n -p "sport = :%(port)s")
[ -z "$holder" ] || [ -n "$owner" ] || stop "Another program holds the port: $holder"

on %(host)s systemctl daemon-reload
on %(host)s systemctl restart "$unit.service"
%(ready)s
"""

OPEN = """\
unit="%(unit)s"
state=$(on %(host)s systemctl show --property=ActiveState --value firewalld.service)
[ "$state" = active ] || { echo 'firewalld does not run, so nothing is opened.'; exit 0; }
services=$(on %(host)s firewall-cmd --permanent --get-services)
if [[ " $services " == *" $unit "* ]]; then
  owner=$(on %(host)s firewall-cmd --permanent --service="$unit" --get-description)
  [ "$owner" = "%(mark)s" ] || stop "The firewalld service $unit belongs to somebody else."
else
  on %(host)s firewall-cmd --permanent --new-service-from-file="$FILES/service.xml" --name="$unit"
fi

for address in %(addresses)s; do
  getent ahosts "$address" > "$FILES/addresses"
  for ip in $(cut -d ' ' -f 1 "$FILES/addresses" | sort -u); do
    on %(host)s ip -oneline address show to "$ip" > "$FILES/interfaces"
    for interface in $(cut -d ' ' -f 2 "$FILES/interfaces"); do
      [ "$interface" != lo ] || continue
      code=0
      zone=$(on %(host)s firewall-cmd --get-zone-of-interface="$interface") || code=$?
      case $code in
        0) ;;
        2) zone=$(on %(host)s firewall-cmd --get-default-zone) ;;
        *) stop "firewalld does not name the zone of $interface." ;;
      esac
      on %(host)s firewall-cmd --permanent --zone="$zone" --add-service="$unit"
      on %(host)s firewall-cmd --zone="$zone" --add-port="%(port)s/tcp"
    done
  done
done
"""

CHECK = """\
unit="%(unit)s"
owner=$(on %(host)s podman ps --filter "name=^$unit$" --format 'owner={{.Label "bootwright.io/owner"}}')
[ "$owner" = "owner=%(mark)s" ] || stop 'The container of the file server does not run.'
state=$(on %(host)s systemctl show --property=ActiveState --value firewalld.service)
if [ "$state" = active ]; then
  ports=$(on %(host)s firewall-cmd --permanent --service="$unit" --get-ports)
  [ "$ports" = "%(port)s/tcp" ] || stop 'The firewall does not have the opening.'
fi
%(ready)s
"""

# In a file, so that no shell sees the star.
CURL = 'noproxy = "*"\nsilent\nshow-error\nfail\n'


def runbook(call):
    at, prefix, secret = parts.place(call), call.inputs["prefix"], call.spec["tls"]["secretRef"]
    # The bracket of an IPv6 address is a matter of the value.
    urls = {name: "${%s_URL_%s}" % (prefix, name.upper().replace("-", "_").replace(".", "_"))
            for name in parts.addresses(call)}
    words = dict(
        at._asdict(), host=call.spec["machineRef"], prefix=prefix, mark=call.mark, owner=parts.OWNER + call.mark,
        port=call.spec["port"], image=call.spec["config"]["image"], repository="${%s_REPOSITORY}" % prefix,
        units=parts.UNITS, addresses=" ".join('"%s"' % address for address in parts.addresses(call).values()),
        certificate=call.secret_file(secret, "tls.crt"), authority=call.secret_file(secret, "ca.crt"),
        key=call.secret_file(secret, "tls.key"))
    words["ready"] = "\n".join(
        ['[ ! -s "%(authority)s" ] || echo "cacert = %(authority)s" >> "$FILES/curl"' % words]
        + ['retry 120 curl --config "$FILES/curl" "%s/ready"' % url for url in urls.values()])

    if call.inputs["operation"] == "read":
        return {"instructions": [
            {"title": "Check the file server", "files": {"curl": CURL}, "run": CHECK % words,
             "about": "It answers through each of its addresses, with a certificate that is trusted."}]}
    real = call.real
    match = parts.IMAGE_NAME.fullmatch(real.spec["config"]["image"])
    return {
        "programs": ["podman", "systemctl", "curl", "ss", "ip", "getent", "find", "install"],
        "variables": [
            {"name": prefix + "_REPOSITORY", "value": match["repository"], "about": "the image without its tag"},
            *({"name": urls[name][2:-1], "value": url, "about": "the address of the endpoint `%s`" % name}
              for name, url in parts.urls(real, real.spec["port"]).items())],
        "outputs": {"urls": urls, "accessLog": os.path.join(at.log, "access.log")},
        "instructions": [
            {"title": "Pull the image", "makes": [prefix + "_PINNED_IMAGE"], "run": PULL % words,
             "about": "The server later names the image by its digest, so a restart never runs another one."},
            {"title": "Write the files of the server", "run": WRITE % words,
             "about": "The first line of the unit file says to whom the server belongs. "
                      "Only `root` can read the private key.",
             "files": {"unit": parts.unit_file(call, at, "${%s_PINNED_IMAGE}" % prefix, ""),
                       "nginx.conf": parts.configuration(real, call.spec["port"])}},
            {"title": "Start the server", "files": {"curl": CURL}, "run": START % words,
             "about": "systemd runs the container, also after a restart of the host. "
                      "When nothing answers, the journal of the unit says why."},
            {"title": "Open the port in the firewall", "run": OPEN % words,
             "files": {"service.xml": firewall.definition(call.mark, call.spec["port"])},
             "about": "The new service counts from the next start of firewalld, and the port is open until then. "
                      "A reload would drop rules that others added only for now."}]}

