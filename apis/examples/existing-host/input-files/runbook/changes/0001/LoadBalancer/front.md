# LoadBalancer/front: change

<!-- Written once by Bootwright. It is never written again. -->

| Field | Before | Now |
| --- | --- | --- |
| `spec.frontends[https].addresses` | `192.0.2.31` | `192.0.2.31`, `192.0.2.32` |

This changes the load balancer in place. Open connections end once, and clients connect again.

## Look first

1. Compare the configuration with the one from before this change.

   ```sh
   on bastion-01 cmp - /var/lib/bootwright-hosted/lab/services/LoadBalancer/front/haproxy.cfg < "$PAGES/LoadBalancer/front/before-haproxy.cfg"
   ```

   It prints nothing: go on. When it prints a difference, follow "Check". If that succeeds, this change is done already. If it fails too, stop: somebody changed the load balancer in another way. When you stopped in the middle of this page before, skip this and begin again with "Do".

## Do

2. Read the image that runs, so that this change keeps it.

   ```sh
   keep outputs/LoadBalancer/front/digest on bastion-01 podman inspect --format '{{.ImageDigest}}' bootwright-loadbalancer-front
   ```

3. Write the configuration.

   ```sh
   on bastion-01 install -D -m 0644 /dev/stdin /var/lib/bootwright-hosted/lab/services/LoadBalancer/front/haproxy.cfg < "$PAGES/LoadBalancer/front/haproxy.cfg"
   ```

4. Let the program check it.

   ```sh
   have outputs/LoadBalancer/front/digest &&
   on bastion-01 podman run --rm --network none --user 0 --entrypoint /usr/local/sbin/haproxy --volume /var/lib/bootwright-hosted/lab/services/LoadBalancer/front/haproxy.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro,Z docker.io/library/haproxy@"$(value outputs/LoadBalancer/front/digest)" -c -f /usr/local/etc/haproxy/haproxy.cfg
   ```

   It ends without an error. A warning is no error.

5. Start the service with it.

   ```sh
   on bastion-01 systemctl restart bootwright-loadbalancer-front.service
   ```

## Check

6. See that the service runs.

   ```sh
   on bastion-01 systemctl is-active bootwright-loadbalancer-front.service
   ```

   It prints `active`.

7. Read the mark of its owner.

   ```sh
   on bastion-01 podman inspect --format '{{index .Config.Labels "io.bootwright.owner"}}' bootwright-loadbalancer-front
   ```

   It prints what `value owner` prints, a `/`, and the id of the pass that made it.

8. Compare the configuration with the one of this page.

   ```sh
   on bastion-01 cmp - /var/lib/bootwright-hosted/lab/services/LoadBalancer/front/haproxy.cfg < "$PAGES/LoadBalancer/front/haproxy.cfg"
   ```

   It prints nothing.

9. Open a connection from your host.

   ```sh
   nc -z -w 5 192.0.2.20 443
   ```

   It ends without an error. A web server that does not answer yet is no fault of this page.
