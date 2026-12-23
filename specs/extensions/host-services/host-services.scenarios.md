# Host services: scenarios

Rules: [Host services](host-services.md).

### HOST-SERVICES-S1 The artifact server on the controller

Proves: HOST-SERVICES-1, HOST-SERVICES-5, SERVICES-12.

- Given a managed ArtifactServer on the controller with a generated
  certificate
- When the operator runs `bootwright apply`
- Then Bootwright builds one marked container under one marked unit, with an
  owned firewall service for TCP 8443

### HOST-SERVICES-S2 A managed DNS server behind firewalld

Proves: HOST-SERVICES-5, HOST-SERVICES-6, HOST-SERVICES-7, SERVICES-10,
SERVICES-11.

- Given a managed DNSServer on an installed Machine whose endpoint address is
  on an interface in zone `internal`, and firewalld running
- When the operator runs `bootwright apply`
- Then Bootwright creates the firewall service named after the unit, marked in
  its description, with UDP and TCP 53, and adds it to `internal` permanently
  and at runtime
- And it reads the service back, records zone and ports, and leaves every other
  zone and firewall service, SSH included, unchanged
- And the same holds when the Machine is `provided`: the ports belong to the
  declared service, so no other port or firewall service changes
- And with firewalld stopped, the service is recorded with the note
  `services.firewall-inactive`, and firewalld stays stopped
- And `bootwright destroy` takes the service out of `internal` and deletes it

### SERVICES-S14 A service image on a registry that asks for a login

Proves: SERVICES-68, HOST-SERVICES-4.

- Given a managed `Proxy` whose `config.image` names a private registry, with
  `imageCredentialsRef` and `imageTrustBundleRef` naming a login and a CA Secret
- When the operator runs `bootwright apply`
- Then the pull on the Machine uses that login and that anchor for the registry
  of the image only, and no request, state or log holds their values
- Given instead that `imageCredentialsRef` is declared with no image
- Then `bootwright validate` refuses the object
