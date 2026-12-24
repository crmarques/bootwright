# DNSServer/names

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

| | |
| --- | --- |
| **Makes** | A DNS server on `bastion-01`, with `dnsmasq` |
| **Do first** | [Machine/bastion-01](../Machine/bastion-01.md) |

Begin here, in a shell that has the [variables](../../README.md#2-set-the-variables):

```sh
page build/DNSServer/names
```

## Do

### 1. See that the port is free

It stops when another program holds the port. When the service itself runs already, it goes on.

```sh
need BASTION_01 NAMES_PORT NAMES_ADDRESS &&
{ on "$BASTION_01" systemctl is-active bootwright-dnsserver-names.service > /dev/null 2>&1 ||
  prints '' on "$BASTION_01" ss --no-header --listening --numeric --tcp --udp --processes \
    "sport = :$NAMES_PORT and ( src = $NAMES_ADDRESS or src = 0.0.0.0 or src = [::] )"; } &&
echo ok
```

### 2. Install `podman`

It stops when the version is older than 5.0: such a one does not know `Entrypoint=` in a unit.

```sh
need BASTION_01 &&
on "$BASTION_01" dnf install --assumeyes podman &&
matches '^podman version ([5-9]|[1-9][0-9]+)\.' on "$BASTION_01" podman --version &&
echo ok
```

### 3. Write the configuration

```sh
need BASTION_01 NAMES_FOLDER NAMES_ADDRESS NAMES_PORT NAMES_RECORD_1_NAME NAMES_RECORD_1_ADDRESS &&
on "$BASTION_01" install -D -m 0644 /dev/stdin "$NAMES_FOLDER/dnsmasq.conf" < "$(fill dnsmasq.conf)" &&
echo ok
```

### 4. Write the unit of the container

The first file and the label name the owner. By them, Bootwright knows the service as its own.

```sh
need BASTION_01 NAMES_FOLDER OWNER PASS NAMES_IMAGE &&
on "$BASTION_01" install -D -m 0600 /dev/stdin "$NAMES_FOLDER/.owner" < "$(fill .owner)" &&
on "$BASTION_01" install -D -m 0644 /dev/stdin \
  /etc/containers/systemd/bootwright-dnsserver-names.container < "$(fill bootwright-dnsserver-names.container)" &&
echo ok
```

### 5. Start the service

The first start downloads the image. This can take some minutes.

```sh
need BASTION_01 &&
on "$BASTION_01" systemctl daemon-reload &&
on "$BASTION_01" systemctl restart bootwright-dnsserver-names.service &&
echo ok
```

### 6. Open the firewall

Only on a machine where the firewall runs. Open connections stay.

```sh
need BASTION_01 OWNER PASS NAMES_PORT NAMES_ADDRESS &&
answer on "$BASTION_01" firewall-cmd --state &&
if [ $ANSWER = yes ]; then
  { on "$BASTION_01" firewall-cmd --permanent --info-service=bootwright-dnsserver-names > /dev/null 2>&1 ||
    on "$BASTION_01" firewall-cmd --permanent --new-service=bootwright-dnsserver-names; } &&
  on "$BASTION_01" firewall-cmd --permanent --service=bootwright-dnsserver-names \
    "--set-description=$OWNER/$PASS" &&
  on "$BASTION_01" firewall-cmd --permanent --service=bootwright-dnsserver-names \
    "--add-port=$NAMES_PORT/udp" "--add-port=$NAMES_PORT/tcp" &&
  NAMES_LINKS=$(on "$BASTION_01" ip -json address show to "$NAMES_ADDRESS") &&
  save NAMES_LINKS &&
  NAMES_INTERFACE=$(value NAMES_LINKS | jq --raw-output --exit-status '.[0].ifname') &&
  save NAMES_INTERFACE &&
  NAMES_ZONE=$(on "$BASTION_01" firewall-cmd "--get-zone-of-interface=$NAMES_INTERFACE" ||
    on "$BASTION_01" firewall-cmd --get-default-zone) &&
  save NAMES_ZONE &&
  on "$BASTION_01" firewall-cmd --permanent "--zone=$NAMES_ZONE" \
    --add-service=bootwright-dnsserver-names &&
  on "$BASTION_01" firewall-cmd --reload
fi &&
echo ok
```

## Check

### 7. See that the service runs

```sh
need BASTION_01 &&
prints active on "$BASTION_01" systemctl is-active bootwright-dnsserver-names.service &&
echo ok
```

### 8. See that it is ours

```sh
need BASTION_01 OWNER &&
prints "$OWNER" on "$BASTION_01" podman inspect --format \
  '{{slice (index .Config.Labels "io.bootwright.owner") 0 36}}' bootwright-dnsserver-names &&
echo ok
```

### 9. Compare the configuration

```sh
need BASTION_01 NAMES_FOLDER NAMES_ADDRESS NAMES_PORT NAMES_RECORD_1_NAME NAMES_RECORD_1_ADDRESS &&
on "$BASTION_01" cmp - "$NAMES_FOLDER/dnsmasq.conf" < "$(fill dnsmasq.conf)" &&
echo ok
```

### 10. Ask it for a name

Over UDP and over TCP, from your host.

```sh
need NAMES_PORT NAMES_ADDRESS NAMES_RECORD_1_NAME NAMES_RECORD_1_ADDRESS &&
prints "$NAMES_RECORD_1_ADDRESS" dig +short -p "$NAMES_PORT" "@$NAMES_ADDRESS" \
  "$NAMES_RECORD_1_NAME" A &&
prints "$NAMES_RECORD_1_ADDRESS" dig +short +tcp -p "$NAMES_PORT" "@$NAMES_ADDRESS" \
  "$NAMES_RECORD_1_NAME" A &&
echo ok
```

### 11. Keep where clients reach it

```sh
need NAMES_ADDRESS NAMES_PORT &&
NAMES_ENDPOINTS=$(printf %s '{"clients":"'"$NAMES_ADDRESS":"$NAMES_PORT"'"}') &&
save NAMES_ENDPOINTS &&
echo ok
```
