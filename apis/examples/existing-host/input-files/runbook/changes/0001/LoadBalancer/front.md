# LoadBalancer/front: change it in place

<!-- Written once by Bootwright. It is never written again. -->

| Field | Before | Now |
| --- | --- | --- |
| `spec.frontends[https].addresses` | `$FRONT_TARGET_1` | `$FRONT_TARGET_1`, `$FRONT_TARGET_2` |

Open connections end once, and clients connect again.

When you stopped in the middle of this page before, begin again with "Do".

Begin here, in a shell that has the [variables](../README.md#2-set-the-variables):

```sh
page LoadBalancer/front
```

## Look first

### 1. See that nobody changed it since

```sh
need BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 FRONT_TARGET_PORT &&
on "$BASTION_01" cmp - "$FRONT_FOLDER/haproxy.cfg" < "$(fill before-haproxy.cfg)" &&
echo ok
```

When this fails, follow "Check". If that succeeds, this change is done already. If it fails too, stop: somebody changed the load balancer in another way.

## Do

### 2. Read which image runs

This change keeps it.

```sh
need BASTION_01 &&
FRONT_DIGEST=$(on "$BASTION_01" podman inspect --format '{{.ImageDigest}}' bootwright-loadbalancer-front) &&
save FRONT_DIGEST &&
echo ok
```

### 3. Write the configuration

```sh
need BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 FRONT_TARGET_PORT \
  FRONT_TARGET_2 FRONT_REPOSITORY FRONT_DIGEST &&
on "$BASTION_01" install -D -m 0644 /dev/stdin "$FRONT_FOLDER/haproxy.cfg" < "$(fill haproxy.cfg)" &&
on "$BASTION_01" podman run --rm --network none --user 0 --entrypoint /usr/local/sbin/haproxy \
  --volume "$FRONT_FOLDER/haproxy.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro,Z" \
  "$FRONT_REPOSITORY@$FRONT_DIGEST" -c -f /usr/local/etc/haproxy/haproxy.cfg &&
echo ok
```

### 4. Start the service with it

```sh
need BASTION_01 &&
on "$BASTION_01" systemctl restart bootwright-loadbalancer-front.service &&
echo ok
```

## Check

### 5. See that the service runs

```sh
need BASTION_01 &&
prints active on "$BASTION_01" systemctl is-active bootwright-loadbalancer-front.service &&
echo ok
```

### 6. See that it is ours

```sh
need BASTION_01 OWNER &&
prints "$OWNER" on "$BASTION_01" podman inspect --format \
  '{{slice (index .Config.Labels "io.bootwright.owner") 0 36}}' bootwright-loadbalancer-front &&
echo ok
```

### 7. Compare the configuration

```sh
need BASTION_01 FRONT_FOLDER FRONT_ADDRESS FRONT_PORT FRONT_TARGET_1 FRONT_TARGET_PORT \
  FRONT_TARGET_2 &&
on "$BASTION_01" cmp - "$FRONT_FOLDER/haproxy.cfg" < "$(fill haproxy.cfg)" &&
echo ok
```

### 8. Connect to it

From your host. A web server that does not answer yet is no fault of this page.

```sh
need FRONT_ADDRESS FRONT_PORT &&
nc -z -w 5 "$FRONT_ADDRESS" "$FRONT_PORT" &&
echo ok
```
