# LoadBalancer/front: change it in place

<!-- Written once by Bootwright. It is never written again. -->

| Field | Before | Now |
| --- | --- | --- |
| `spec.frontends[https].addresses` | `$FRONT_TARGET_1` | `$FRONT_TARGET_1`, `$FRONT_TARGET_2` |

Open connections end once, and clients connect again.

When you stopped in the middle of this page before, begin again with "Do".

Set the [variables](../README.md#2-set-the-variables) first, once in each shell.

## Look first

### 1. See that nobody changed it since

```sh
page LoadBalancer/front BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 \
  FRONT_TARGET_PORT &&
feed "$(fill before-haproxy.cfg)" on "$BASTION_01" cmp - "$FRONT_FOLDER/haproxy.cfg" &&
echo ok
```

When this fails, follow "Check". If that succeeds, this change is done already. If it fails too, stop: somebody changed the load balancer in another way.

## Do

### 2. See that nobody else has it

It stops when the service is there and belongs to another owner. Then follow no more of this page, and ask who made it.

```sh
page LoadBalancer/front BASTION_01 FRONT_FOLDER OWNER &&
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

### 3. Read which image runs

This change keeps it.

```sh
page LoadBalancer/front BASTION_01 &&
take FRONT_DIGEST on "$BASTION_01" podman inspect --format '{{.ImageDigest}}' \
  bootwright-loadbalancer-front &&
save FRONT_DIGEST &&
echo ok
```

### 4. Write the configuration

```sh
page LoadBalancer/front BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 \
  FRONT_TARGET_PORT FRONT_TARGET_2 FRONT_REPOSITORY FRONT_DIGEST &&
feed "$(fill haproxy.cfg)" on "$BASTION_01" install -D -m 0644 /dev/stdin \
  "$FRONT_FOLDER/haproxy.cfg" &&
on "$BASTION_01" podman run --rm --network none --user 0 --entrypoint /usr/local/sbin/haproxy \
  --volume "$FRONT_FOLDER/haproxy.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro,Z" \
  "$FRONT_REPOSITORY@$FRONT_DIGEST" -c -f /usr/local/etc/haproxy/haproxy.cfg &&
echo ok
```

### 5. Start the service with it

```sh
page LoadBalancer/front BASTION_01 &&
on "$BASTION_01" systemctl restart bootwright-loadbalancer-front.service &&
echo ok
```

## Check

### 6. See that the service runs

```sh
page LoadBalancer/front BASTION_01 &&
prints active on "$BASTION_01" systemctl is-active bootwright-loadbalancer-front.service &&
echo ok
```

### 7. See that it is ours

```sh
page LoadBalancer/front BASTION_01 OWNER &&
prints "$OWNER" on "$BASTION_01" podman inspect --format \
  '{{slice (index .Config.Labels "io.bootwright.owner") 0 36}}' bootwright-loadbalancer-front &&
echo ok
```

### 8. Compare the configuration

```sh
page LoadBalancer/front BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 \
  FRONT_TARGET_PORT FRONT_TARGET_2 &&
feed "$(fill haproxy.cfg)" on "$BASTION_01" cmp - "$FRONT_FOLDER/haproxy.cfg" &&
echo ok
```

### 9. Connect to it

From your host. A web server that does not answer yet is no fault of this page.

```sh
page LoadBalancer/front FRONT_ADDRESS FRONT_PORT &&
nc -z -w 5 "$FRONT_ADDRESS" "$FRONT_PORT" &&
echo ok
```
