# LoadBalancer/front

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

| | |
| --- | --- |
| **Makes** | A load balancer on `bastion-01`, with `haproxy` |
| **Do first** | [Machine/bastion-01](../Machine/bastion-01.md) |

Set the [variables](../../README.md#2-set-the-variables) first, once in each shell.

## Do

### 1. See that nobody else has it

It stops when the service is there and belongs to another owner. Then follow no more of this page, and ask who made it.

```sh
page build/LoadBalancer/front BASTION_01 FRONT_FOLDER OWNER &&
answer 1 on "$BASTION_01" test '!' -e "$FRONT_FOLDER/.owner" &&
{ [ $ANSWER = yes ] ||
  prints "$OWNER" on "$BASTION_01" head --bytes=36 "$FRONT_FOLDER/.owner"; } &&
answer 1 on "$BASTION_01" test '!' -e \
  /etc/containers/systemd/bootwright-loadbalancer-front.container &&
{ [ $ANSWER = yes ] ||
  prints "io.bootwright.owner=$OWNER" on "$BASTION_01" grep --only-matching \
    'io.bootwright.owner=[^/]*' /etc/containers/systemd/bootwright-loadbalancer-front.container; } &&
echo ok
```

### 2. Read which image the tag names today

What follows uses exactly these bytes.

```sh
page build/LoadBalancer/front FRONT_IMAGE &&
take FRONT_DIGEST skopeo inspect --no-tags --format '{{.Digest}}' "docker://$FRONT_IMAGE" &&
save FRONT_DIGEST &&
echo ok
```

### 3. See that the port is free

It stops when another program holds the port. When the service itself runs already, it goes on.

```sh
page build/LoadBalancer/front BASTION_01 FRONT_PORT FRONT_ADDRESS &&
answer 3,4 on "$BASTION_01" systemctl is-active bootwright-loadbalancer-front.service &&
{ [ $ANSWER = yes ] ||
  prints '' on "$BASTION_01" ss --no-header --listening --numeric --tcp --udp --processes \
    "sport = :$FRONT_PORT and ( src = $FRONT_ADDRESS or src = 0.0.0.0 or src = [::] )"; } &&
echo ok
```

### 4. Install `podman`

It stops when the version is older than 5.0: such a one does not know `Entrypoint=` in a unit.

```sh
page build/LoadBalancer/front BASTION_01 &&
on "$BASTION_01" dnf install --assumeyes podman &&
matches '^podman version ([5-9]|[1-9][0-9]+)\.' on "$BASTION_01" podman --version &&
echo ok
```

### 5. Say whose it is

This file and a label of the container name the owner. By them, Bootwright knows the service as its own.

```sh
page build/LoadBalancer/front BASTION_01 FRONT_FOLDER OWNER PASS &&
feed "$(fill .owner)" on "$BASTION_01" install -D -m 0600 /dev/stdin "$FRONT_FOLDER/.owner" &&
echo ok
```

### 6. Write the configuration

```sh
page build/LoadBalancer/front BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 \
  FRONT_TARGET_PORT FRONT_TARGET_2 FRONT_REPOSITORY FRONT_DIGEST &&
feed "$(fill haproxy.cfg)" on "$BASTION_01" install -D -m 0644 /dev/stdin \
  "$FRONT_FOLDER/haproxy.cfg" &&
on "$BASTION_01" podman run --rm --network none --user 0 --entrypoint /usr/local/sbin/haproxy \
  --volume "$FRONT_FOLDER/haproxy.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro,Z" \
  "$FRONT_REPOSITORY@$FRONT_DIGEST" -c -f /usr/local/etc/haproxy/haproxy.cfg &&
echo ok
```

### 7. Write the unit of the container

```sh
page build/LoadBalancer/front BASTION_01 FRONT_REPOSITORY FRONT_DIGEST OWNER PASS FRONT_FOLDER &&
feed "$(fill bootwright-loadbalancer-front.container)" on "$BASTION_01" install -D -m 0644 \
  /dev/stdin /etc/containers/systemd/bootwright-loadbalancer-front.container &&
echo ok
```

### 8. Start the service

The first start downloads the image. This can take some minutes.

```sh
page build/LoadBalancer/front BASTION_01 &&
on "$BASTION_01" systemctl daemon-reload &&
on "$BASTION_01" systemctl restart bootwright-loadbalancer-front.service &&
echo ok
```

### 9. Open the firewall

Only on a machine where the firewall runs. Open connections stay.

```sh
page build/LoadBalancer/front BASTION_01 OWNER PASS FRONT_PORT FRONT_ADDRESS &&
answer 3,4 on "$BASTION_01" systemctl is-active firewalld.service &&
if [ $ANSWER = yes ]; then
  answer 101 on "$BASTION_01" firewall-cmd --permanent --info-service=bootwright-loadbalancer-front &&
  { [ $ANSWER = yes ] ||
    on "$BASTION_01" firewall-cmd --permanent --new-service=bootwright-loadbalancer-front; } &&
  on "$BASTION_01" firewall-cmd --permanent --service=bootwright-loadbalancer-front \
    "--set-description=$OWNER/$PASS" &&
  on "$BASTION_01" firewall-cmd --permanent --service=bootwright-loadbalancer-front \
    "--add-port=$FRONT_PORT/tcp" &&
  take FRONT_LINKS on "$BASTION_01" ip -json address show to "$FRONT_ADDRESS" &&
  save FRONT_LINKS &&
  take FRONT_INTERFACE feed "$(raw FRONT_LINKS)" jq --raw-output --exit-status '.[0].ifname' &&
  save FRONT_INTERFACE &&
  { take FRONT_ZONE on "$BASTION_01" firewall-cmd "--get-zone-of-interface=$FRONT_INTERFACE" ||
    { said_no 2 && take FRONT_ZONE on "$BASTION_01" firewall-cmd --get-default-zone; }; } &&
  save FRONT_ZONE &&
  on "$BASTION_01" firewall-cmd --permanent "--zone=$FRONT_ZONE" \
    --add-service=bootwright-loadbalancer-front &&
  on "$BASTION_01" firewall-cmd --reload
fi &&
echo ok
```

## Check

### 10. See that the service runs

```sh
page build/LoadBalancer/front BASTION_01 &&
prints active on "$BASTION_01" systemctl is-active bootwright-loadbalancer-front.service &&
echo ok
```

### 11. See that it is ours

```sh
page build/LoadBalancer/front BASTION_01 OWNER &&
prints "$OWNER" on "$BASTION_01" podman inspect --format \
  '{{slice (index .Config.Labels "io.bootwright.owner") 0 36}}' bootwright-loadbalancer-front &&
echo ok
```

### 12. Compare the configuration

```sh
page build/LoadBalancer/front BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 \
  FRONT_TARGET_PORT FRONT_TARGET_2 &&
feed "$(fill haproxy.cfg)" on "$BASTION_01" cmp - "$FRONT_FOLDER/haproxy.cfg" &&
echo ok
```

### 13. Connect to it

From your host. A web server that does not answer yet is no fault of this page.

```sh
page build/LoadBalancer/front FRONT_ADDRESS FRONT_PORT &&
nc -z -w 5 "$FRONT_ADDRESS" "$FRONT_PORT" &&
echo ok
```
