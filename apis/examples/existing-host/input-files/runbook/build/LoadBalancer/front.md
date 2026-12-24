# LoadBalancer/front

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

| | |
| --- | --- |
| **Makes** | A load balancer on `bastion-01`, with `haproxy` |
| **Do first** | [Machine/bastion-01](../Machine/bastion-01.md) |

Begin here, in a shell that has the [variables](../../README.md#2-set-the-variables):

```sh
page build/LoadBalancer/front
```

## Do

### 1. Read which image the tag names today

What follows uses exactly these bytes.

```sh
need FRONT_IMAGE &&
FRONT_DIGEST=$(skopeo inspect --no-tags --format '{{.Digest}}' "docker://$FRONT_IMAGE") &&
save FRONT_DIGEST &&
echo ok
```

### 2. See that the port is free

It stops when another program holds the port. When the service itself runs already, it goes on.

```sh
need BASTION_01 FRONT_PORT FRONT_ADDRESS &&
{ on "$BASTION_01" systemctl is-active bootwright-loadbalancer-front.service > /dev/null 2>&1 ||
  prints '' on "$BASTION_01" ss --no-header --listening --numeric --tcp --udp --processes \
    "sport = :$FRONT_PORT and ( src = $FRONT_ADDRESS or src = 0.0.0.0 or src = [::] )"; } &&
echo ok
```

### 3. Install `podman`

It stops when the version is older than 5.0: such a one does not know `Entrypoint=` in a unit.

```sh
need BASTION_01 &&
on "$BASTION_01" dnf install --assumeyes podman &&
matches '^podman version ([5-9]|[1-9][0-9]+)\.' on "$BASTION_01" podman --version &&
echo ok
```

### 4. Write the configuration

```sh
need BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 FRONT_TARGET_PORT \
  FRONT_TARGET_2 FRONT_REPOSITORY FRONT_DIGEST &&
on "$BASTION_01" install -D -m 0644 /dev/stdin "$FRONT_FOLDER/haproxy.cfg" < "$(fill haproxy.cfg)" &&
on "$BASTION_01" podman run --rm --network none --user 0 --entrypoint /usr/local/sbin/haproxy \
  --volume "$FRONT_FOLDER/haproxy.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro,Z" \
  "$FRONT_REPOSITORY@$FRONT_DIGEST" -c -f /usr/local/etc/haproxy/haproxy.cfg &&
echo ok
```

### 5. Write the unit of the container

The first file and the label name the owner. By them, Bootwright knows the service as its own.

```sh
need BASTION_01 FRONT_FOLDER OWNER PASS FRONT_REPOSITORY FRONT_DIGEST &&
on "$BASTION_01" install -D -m 0600 /dev/stdin "$FRONT_FOLDER/.owner" < "$(fill .owner)" &&
on "$BASTION_01" install -D -m 0644 /dev/stdin \
  /etc/containers/systemd/bootwright-loadbalancer-front.container < "$(fill bootwright-loadbalancer-front.container)" &&
echo ok
```

### 6. Start the service

The first start downloads the image. This can take some minutes.

```sh
need BASTION_01 &&
on "$BASTION_01" systemctl daemon-reload &&
on "$BASTION_01" systemctl restart bootwright-loadbalancer-front.service &&
echo ok
```

### 7. Open the firewall

Only on a machine where the firewall runs. Open connections stay.

```sh
need BASTION_01 OWNER PASS FRONT_PORT FRONT_ADDRESS &&
answer on "$BASTION_01" firewall-cmd --state &&
if [ $ANSWER = yes ]; then
  { on "$BASTION_01" firewall-cmd --permanent --info-service=bootwright-loadbalancer-front > /dev/null 2>&1 ||
    on "$BASTION_01" firewall-cmd --permanent --new-service=bootwright-loadbalancer-front; } &&
  on "$BASTION_01" firewall-cmd --permanent --service=bootwright-loadbalancer-front \
    "--set-description=$OWNER/$PASS" &&
  on "$BASTION_01" firewall-cmd --permanent --service=bootwright-loadbalancer-front \
    "--add-port=$FRONT_PORT/tcp" &&
  FRONT_LINKS=$(on "$BASTION_01" ip -json address show to "$FRONT_ADDRESS") &&
  save FRONT_LINKS &&
  FRONT_INTERFACE=$(value FRONT_LINKS | jq --raw-output --exit-status '.[0].ifname') &&
  save FRONT_INTERFACE &&
  FRONT_ZONE=$(on "$BASTION_01" firewall-cmd "--get-zone-of-interface=$FRONT_INTERFACE" ||
    on "$BASTION_01" firewall-cmd --get-default-zone) &&
  save FRONT_ZONE &&
  on "$BASTION_01" firewall-cmd --permanent "--zone=$FRONT_ZONE" \
    --add-service=bootwright-loadbalancer-front &&
  on "$BASTION_01" firewall-cmd --reload
fi &&
echo ok
```

## Check

### 8. See that the service runs

```sh
need BASTION_01 &&
prints active on "$BASTION_01" systemctl is-active bootwright-loadbalancer-front.service &&
echo ok
```

### 9. See that it is ours

```sh
need BASTION_01 OWNER &&
prints "$OWNER" on "$BASTION_01" podman inspect --format \
  '{{slice (index .Config.Labels "io.bootwright.owner") 0 36}}' bootwright-loadbalancer-front &&
echo ok
```

### 10. Compare the configuration

```sh
need BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 FRONT_TARGET_PORT \
  FRONT_TARGET_2 &&
on "$BASTION_01" cmp - "$FRONT_FOLDER/haproxy.cfg" < "$(fill haproxy.cfg)" &&
echo ok
```

### 11. Connect to it

From your host. A web server that does not answer yet is no fault of this page.

```sh
need FRONT_ADDRESS FRONT_PORT &&
nc -z -w 5 "$FRONT_ADDRESS" "$FRONT_PORT" &&
echo ok
```
