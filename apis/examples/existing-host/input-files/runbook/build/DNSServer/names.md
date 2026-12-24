# DNSServer/names

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

| | |
| --- | --- |
| **Makes** | A DNS server on `bastion-01`, with `dnsmasq` |
| **Do first** | [Machine/bastion-01](../Machine/bastion-01.md) |

Set the [variables](../../README.md#2-set-the-variables) first, once in each shell.

## Do

### 1. See that nobody else has it

It stops when the service is there and belongs to another owner. Then follow no more of this page, and ask who made it.

```sh
page build/DNSServer/names BASTION_01 NAMES_FOLDER OWNER &&
answer 1 on "$BASTION_01" test '!' -e "$NAMES_FOLDER/.owner" &&
{ [ $ANSWER = yes ] ||
  prints "$OWNER" on "$BASTION_01" head --bytes=36 "$NAMES_FOLDER/.owner"; } &&
answer 1 on "$BASTION_01" test '!' -e /etc/containers/systemd/bootwright-dnsserver-names.container &&
{ [ $ANSWER = yes ] ||
  prints "io.bootwright.owner=$OWNER" on "$BASTION_01" grep --only-matching \
    'io.bootwright.owner=[^/]*' /etc/containers/systemd/bootwright-dnsserver-names.container; } &&
echo ok
```

### 2. See that the port is free

It stops when another program holds the port. When the service itself runs already, it goes on.

```sh
page build/DNSServer/names BASTION_01 NAMES_PORT NAMES_ADDRESS &&
answer 3,4 on "$BASTION_01" systemctl is-active bootwright-dnsserver-names.service &&
{ [ $ANSWER = yes ] ||
  prints '' on "$BASTION_01" ss --no-header --listening --numeric --tcp --udp --processes \
    "sport = :$NAMES_PORT and ( src = $NAMES_ADDRESS or src = 0.0.0.0 or src = [::] )"; } &&
echo ok
```

### 3. Install `podman`

It stops when the version is older than 5.0: such a one does not know `Entrypoint=` in a unit.

```sh
page build/DNSServer/names BASTION_01 &&
on "$BASTION_01" dnf install --assumeyes podman &&
matches '^podman version ([5-9]|[1-9][0-9]+)\.' on "$BASTION_01" podman --version &&
echo ok
```

### 4. Say whose it is

This file and a label of the container name the owner. By them, Bootwright knows the service as its own.

```sh
page build/DNSServer/names BASTION_01 NAMES_FOLDER OWNER PASS &&
feed "$(fill .owner)" on "$BASTION_01" install -D -m 0600 /dev/stdin "$NAMES_FOLDER/.owner" &&
echo ok
```

### 5. Write the configuration

```sh
page build/DNSServer/names BASTION_01 NAMES_FOLDER NAMES_ADDRESS NAMES_PORT NAMES_RECORD_1_NAME \
  NAMES_RECORD_1_ADDRESS &&
feed "$(fill dnsmasq.conf)" on "$BASTION_01" install -D -m 0644 /dev/stdin \
  "$NAMES_FOLDER/dnsmasq.conf" &&
echo ok
```

### 6. Write the unit of the container

```sh
page build/DNSServer/names BASTION_01 NAMES_IMAGE OWNER PASS NAMES_FOLDER &&
feed "$(fill bootwright-dnsserver-names.container)" on "$BASTION_01" install -D -m 0644 /dev/stdin \
  /etc/containers/systemd/bootwright-dnsserver-names.container &&
echo ok
```

### 7. Start the service

The first start downloads the image. This can take some minutes.

```sh
page build/DNSServer/names BASTION_01 &&
on "$BASTION_01" systemctl daemon-reload &&
on "$BASTION_01" systemctl restart bootwright-dnsserver-names.service &&
echo ok
```

### 8. Open the firewall

Only on a machine where the firewall runs. Open connections stay.

```sh
page build/DNSServer/names BASTION_01 OWNER PASS NAMES_PORT NAMES_ADDRESS &&
answer 3,4 on "$BASTION_01" systemctl is-active firewalld.service &&
if [ $ANSWER = yes ]; then
  answer 101 on "$BASTION_01" firewall-cmd --permanent --info-service=bootwright-dnsserver-names &&
  { [ $ANSWER = yes ] ||
    on "$BASTION_01" firewall-cmd --permanent --new-service=bootwright-dnsserver-names; } &&
  on "$BASTION_01" firewall-cmd --permanent --service=bootwright-dnsserver-names \
    "--set-description=$OWNER/$PASS" &&
  on "$BASTION_01" firewall-cmd --permanent --service=bootwright-dnsserver-names \
    "--add-port=$NAMES_PORT/udp" "--add-port=$NAMES_PORT/tcp" &&
  take NAMES_LINKS on "$BASTION_01" ip -json address show to "$NAMES_ADDRESS" &&
  save NAMES_LINKS &&
  take NAMES_INTERFACE feed "$(raw NAMES_LINKS)" jq --raw-output --exit-status '.[0].ifname' &&
  save NAMES_INTERFACE &&
  { take NAMES_ZONE on "$BASTION_01" firewall-cmd "--get-zone-of-interface=$NAMES_INTERFACE" ||
    { said_no 2 && take NAMES_ZONE on "$BASTION_01" firewall-cmd --get-default-zone; }; } &&
  save NAMES_ZONE &&
  on "$BASTION_01" firewall-cmd --permanent "--zone=$NAMES_ZONE" \
    --add-service=bootwright-dnsserver-names &&
  on "$BASTION_01" firewall-cmd --reload
fi &&
echo ok
```

## Check

### 9. See that the service runs

```sh
page build/DNSServer/names BASTION_01 &&
prints active on "$BASTION_01" systemctl is-active bootwright-dnsserver-names.service &&
echo ok
```

### 10. See that it is ours

```sh
page build/DNSServer/names BASTION_01 OWNER &&
prints "$OWNER" on "$BASTION_01" podman inspect --format \
  '{{slice (index .Config.Labels "io.bootwright.owner") 0 36}}' bootwright-dnsserver-names &&
echo ok
```

### 11. Compare the configuration

```sh
page build/DNSServer/names BASTION_01 NAMES_FOLDER NAMES_ADDRESS NAMES_PORT NAMES_RECORD_1_NAME \
  NAMES_RECORD_1_ADDRESS &&
feed "$(fill dnsmasq.conf)" on "$BASTION_01" cmp - "$NAMES_FOLDER/dnsmasq.conf" &&
echo ok
```

### 12. Ask it for a name

Over UDP and over TCP, from your host.

```sh
page build/DNSServer/names NAMES_PORT NAMES_ADDRESS NAMES_RECORD_1_NAME NAMES_RECORD_1_ADDRESS &&
prints "$NAMES_RECORD_1_ADDRESS" dig +short -p "$NAMES_PORT" "@$NAMES_ADDRESS" \
  "$NAMES_RECORD_1_NAME" A &&
prints "$NAMES_RECORD_1_ADDRESS" dig +short +tcp -p "$NAMES_PORT" "@$NAMES_ADDRESS" \
  "$NAMES_RECORD_1_NAME" A &&
echo ok
```

### 13. Keep where clients reach it

```sh
page build/DNSServer/names NAMES_ADDRESS NAMES_PORT &&
take NAMES_ENDPOINTS printf %s '{"clients":"'"$NAMES_ADDRESS":"$NAMES_PORT"'"}' &&
save NAMES_ENDPOINTS &&
echo ok
```
