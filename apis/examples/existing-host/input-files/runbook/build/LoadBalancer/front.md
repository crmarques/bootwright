# LoadBalancer/front

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

| | |
| --- | --- |
| Makes | A load balancer on `bastion-01`, at `192.0.2.20` port 443, with `haproxy` |
| Do first | [Machine/bastion-01](../Machine/bastion-01.md) |

If the instructions under "Check" succeed, this page is done.

## Do

1. Read the digest of the image `docker.io/library/haproxy:3.0.8`. What follows uses exactly these bytes.

   ```sh
   keep outputs/LoadBalancer/front/digest skopeo inspect --no-tags --format '{{.Digest}}' docker://docker.io/library/haproxy:3.0.8
   ```

2. See that no other program holds the port on this address.

   ```sh
   on bastion-01 ss --listening --numeric --tcp --udp --processes 'sport = :443 and ( src = 192.0.2.20 or src = 0.0.0.0 or src = [::] )'
   ```

   It prints only the line with the names of the columns. When you follow this page again, the service itself is there. Stop when it names another program.

3. Install `podman`. Nothing changes when it is there.

   ```sh
   on bastion-01 dnf install --assumeyes podman
   ```

4. Read its version.

   ```sh
   on bastion-01 podman --version
   ```

   It prints 5.0.0 or a newer one. An older one does not know `Entrypoint=` in a unit: stop, and run `dnf upgrade podman` there first.

5. Mark the folder of the service with its owner.

   ```sh
   have owner operation &&
   fill "$PAGES/build/LoadBalancer/front/.owner" owner operation | on bastion-01 install -D -m 0600 /dev/stdin /var/lib/bootwright-hosted/lab/services/LoadBalancer/front/.owner
   ```

6. Write the configuration.

   ```sh
   on bastion-01 install -D -m 0644 /dev/stdin /var/lib/bootwright-hosted/lab/services/LoadBalancer/front/haproxy.cfg < "$PAGES/build/LoadBalancer/front/haproxy.cfg"
   ```

7. Let the program check it.

   ```sh
   have outputs/LoadBalancer/front/digest &&
   on bastion-01 podman run --rm --network none --user 0 --entrypoint /usr/local/sbin/haproxy --volume /var/lib/bootwright-hosted/lab/services/LoadBalancer/front/haproxy.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro,Z docker.io/library/haproxy@"$(value outputs/LoadBalancer/front/digest)" -c -f /usr/local/etc/haproxy/haproxy.cfg
   ```

   It ends without an error. A warning is no error.

8. Write the unit of the container.

   ```sh
   have outputs/LoadBalancer/front/digest owner operation &&
   fill "$PAGES/build/LoadBalancer/front/bootwright-loadbalancer-front.container" outputs/LoadBalancer/front/digest owner operation | on bastion-01 install -D -m 0644 /dev/stdin /etc/containers/systemd/bootwright-loadbalancer-front.container
   ```

9. Let the service manager read the unit.

   ```sh
   on bastion-01 systemctl daemon-reload
   ```

10. Start the service. The first start downloads the image.

    ```sh
    on bastion-01 systemctl restart bootwright-loadbalancer-front.service
    ```

11. See whether the firewall runs.

    ```sh
    on bastion-01 firewall-cmd --state
    ```

    It prints `running`. Otherwise do not start it, and go on with "Check".

12. Make an opening in the firewall for this service. The answer `NAME_CONFLICT` says that it is there already: go on.

    ```sh
    on bastion-01 firewall-cmd --permanent --new-service=bootwright-loadbalancer-front
    ```

13. Mark it with its owner.

    ```sh
    have owner operation &&
    on bastion-01 firewall-cmd --permanent --service=bootwright-loadbalancer-front --set-description="$(value owner)"/"$(value operation)"
    ```

14. Give it the ports.

    ```sh
    on bastion-01 firewall-cmd --permanent --service=bootwright-loadbalancer-front --add-port=443/tcp
    ```

15. Read which interface has the address.

    ```sh
    keep outputs/LoadBalancer/front/addresses on bastion-01 ip -json address show to 192.0.2.20
    ```

16. Keep its name.

    ```sh
    have outputs/LoadBalancer/front/addresses &&
    keep outputs/LoadBalancer/front/interface jq --raw-output --exit-status '.[0].ifname' < "$RUN/outputs/LoadBalancer/front/addresses"
    ```

17. Read the default zone.

    ```sh
    keep outputs/LoadBalancer/front/zone on bastion-01 firewall-cmd --get-default-zone
    ```

18. Read the zone of this interface. When the answer is the error `no zone`, go on: the default zone holds.

    ```sh
    have outputs/LoadBalancer/front/interface &&
    keep outputs/LoadBalancer/front/zone on bastion-01 firewall-cmd --get-zone-of-interface="$(value outputs/LoadBalancer/front/interface)"
    ```

19. Use the opening in that zone.

    ```sh
    have outputs/LoadBalancer/front/zone &&
    on bastion-01 firewall-cmd --permanent --zone="$(value outputs/LoadBalancer/front/zone)" --add-service=bootwright-loadbalancer-front
    ```

20. Load the firewall again. Open connections stay.

    ```sh
    on bastion-01 firewall-cmd --reload
    ```

## Check

21. See that the service runs.

    ```sh
    on bastion-01 systemctl is-active bootwright-loadbalancer-front.service
    ```

    It prints `active`.

22. Read the mark of its owner.

    ```sh
    on bastion-01 podman inspect --format '{{index .Config.Labels "io.bootwright.owner"}}' bootwright-loadbalancer-front
    ```

    It prints what `value owner` prints, a `/`, and the id of the pass that made it.

23. Compare the configuration with the one of this page.

    ```sh
    on bastion-01 cmp - /var/lib/bootwright-hosted/lab/services/LoadBalancer/front/haproxy.cfg < "$PAGES/build/LoadBalancer/front/haproxy.cfg"
    ```

    It prints nothing.

24. Open a connection from your host.

    ```sh
    nc -z -w 5 192.0.2.20 443
    ```

    It ends without an error. A web server that does not answer yet is no fault of this page.
