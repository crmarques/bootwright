# DNSServer/names

<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->

| | |
| --- | --- |
| Makes | A DNS server on `bastion-01`, at `192.0.2.20` port 53, with `dnsmasq` |
| Do first | [Machine/bastion-01](../Machine/bastion-01.md) |

If the instructions under "Check" succeed, this page is done.

## Do

1. See that no other program holds the port on this address.

   ```sh
   on bastion-01 ss --listening --numeric --tcp --udp --processes 'sport = :53 and ( src = 192.0.2.20 or src = 0.0.0.0 or src = [::] )'
   ```

   It prints only the line with the names of the columns. When you follow this page again, the service itself is there. Stop when it names another program.

2. Install `podman`. Nothing changes when it is there.

   ```sh
   on bastion-01 dnf install --assumeyes podman
   ```

3. Read its version.

   ```sh
   on bastion-01 podman --version
   ```

   It prints 5.0.0 or a newer one. An older one does not know `Entrypoint=` in a unit: stop, and run `dnf upgrade podman` there first.

4. Mark the folder of the service with its owner.

   ```sh
   have owner operation &&
   fill "$PAGES/build/DNSServer/names/.owner" owner operation | on bastion-01 install -D -m 0600 /dev/stdin /var/lib/bootwright-hosted/lab/services/DNSServer/names/.owner
   ```

5. Write the configuration.

   ```sh
   on bastion-01 install -D -m 0644 /dev/stdin /var/lib/bootwright-hosted/lab/services/DNSServer/names/dnsmasq.conf < "$PAGES/build/DNSServer/names/dnsmasq.conf"
   ```

6. Write the unit of the container.

   ```sh
   have owner operation &&
   fill "$PAGES/build/DNSServer/names/bootwright-dnsserver-names.container" owner operation | on bastion-01 install -D -m 0644 /dev/stdin /etc/containers/systemd/bootwright-dnsserver-names.container
   ```

7. Let the service manager read the unit.

   ```sh
   on bastion-01 systemctl daemon-reload
   ```

8. Start the service. The first start downloads the image.

   ```sh
   on bastion-01 systemctl restart bootwright-dnsserver-names.service
   ```

9. See whether the firewall runs.

   ```sh
   on bastion-01 firewall-cmd --state
   ```

   It prints `running`. Otherwise do not start it, and go on with "Check".

10. Make an opening in the firewall for this service. The answer `NAME_CONFLICT` says that it is there already: go on.

    ```sh
    on bastion-01 firewall-cmd --permanent --new-service=bootwright-dnsserver-names
    ```

11. Mark it with its owner.

    ```sh
    have owner operation &&
    on bastion-01 firewall-cmd --permanent --service=bootwright-dnsserver-names --set-description="$(value owner)"/"$(value operation)"
    ```

12. Give it the ports.

    ```sh
    on bastion-01 firewall-cmd --permanent --service=bootwright-dnsserver-names --add-port=53/udp --add-port=53/tcp
    ```

13. Read which interface has the address.

    ```sh
    keep outputs/DNSServer/names/addresses on bastion-01 ip -json address show to 192.0.2.20
    ```

14. Keep its name.

    ```sh
    have outputs/DNSServer/names/addresses &&
    keep outputs/DNSServer/names/interface jq --raw-output --exit-status '.[0].ifname' < "$RUN/outputs/DNSServer/names/addresses"
    ```

15. Read the default zone.

    ```sh
    keep outputs/DNSServer/names/zone on bastion-01 firewall-cmd --get-default-zone
    ```

16. Read the zone of this interface. When the answer is the error `no zone`, go on: the default zone holds.

    ```sh
    have outputs/DNSServer/names/interface &&
    keep outputs/DNSServer/names/zone on bastion-01 firewall-cmd --get-zone-of-interface="$(value outputs/DNSServer/names/interface)"
    ```

17. Use the opening in that zone.

    ```sh
    have outputs/DNSServer/names/zone &&
    on bastion-01 firewall-cmd --permanent --zone="$(value outputs/DNSServer/names/zone)" --add-service=bootwright-dnsserver-names
    ```

18. Load the firewall again. Open connections stay.

    ```sh
    on bastion-01 firewall-cmd --reload
    ```

## Check

19. See that the service runs.

    ```sh
    on bastion-01 systemctl is-active bootwright-dnsserver-names.service
    ```

    It prints `active`.

20. Read the mark of its owner.

    ```sh
    on bastion-01 podman inspect --format '{{index .Config.Labels "io.bootwright.owner"}}' bootwright-dnsserver-names
    ```

    It prints what `value owner` prints, a `/`, and the id of the pass that made it.

21. Compare the configuration with the one of this page.

    ```sh
    on bastion-01 cmp - /var/lib/bootwright-hosted/lab/services/DNSServer/names/dnsmasq.conf < "$PAGES/build/DNSServer/names/dnsmasq.conf"
    ```

    It prints nothing.

22. Ask it for a declared name over UDP.

    ```sh
    dig +short @192.0.2.20 bastion-01.example.test A
    ```

    It prints `192.0.2.20`.

23. Ask it for a declared name over TCP.

    ```sh
    dig +short +tcp @192.0.2.20 bastion-01.example.test A
    ```

    It prints `192.0.2.20`.

24. Keep where clients reach it.

    ```sh
    keep outputs/DNSServer/names/endpoints printf %s '{"clients":"192.0.2.20:53"}'
    ```
