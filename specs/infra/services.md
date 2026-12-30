# Services

- **Area:** `services` (rules `SERVICES-n`, codes `services.*`)
- **Owns:** What Bootwright does with services that others run, and the artifact server
  on the controller with its access log
- **Related:** [networks](networks.md), [os](os.md), [controller](controller.md),
  [calls](../core/calls.md), [trust](../trust/trust.md),
  [safety](../lifecycle/safety.md)

## Model

### Services that others run

These kinds only describe what is there. Machines and clusters get the addresses, and
Bootwright looks whether the service answers.

| Kind | It answers when |
| --- | --- |
| `DNSServer` | It answers a query for the name of a declared Machine, also with "no such name". |
| `NTPServer` | It sends the time. |
| `Proxy` | It answers an HTTP request, also with a refusal. |
| `Registry` | `GET /v2/` gives 200 or 401 over verified TLS, and 200 with the declared login. |
| `LDAPServer` | The TLS connection to one of its URLs stands. |
| `OIDCProvider` | Its discovery document names exactly the declared `issuerURL`. |

### The artifact server

An **ArtifactServer** gives files over HTTPS to machines that have no system yet. It
always runs on the controller. An extension starts the program, and the core fills the
folder.

```
/var/lib/bootwright/services/<context>/<name>/
  served/<random path>/   the medium and the private files of one install
  building/<random path>  a publication that is not ready yet, or the name of its unit
  log/access.log          every request; `wait` reads the reports of installers here
```

| When | What happens |
| --- | --- |
| Before an install | Its files are built beside `served/`, then they appear there in one step, below a new random path of 64 hexadecimal digits. |
| During it | The hardware controller reads the medium. The installer fetches its private files and sends its report. Both leave lines in the access log. |
| After it, also a failed one | The path and its files go. |

## Rules

### Services that others run

- **SERVICES-2** Bootwright MUST NOT start, change, configure or fill a service that
  others run. It opens a connection to one only to check it or to use it.
- **SERVICES-76** Before the first effect, `plan` and `apply` MUST look at each service
  that the units of the command use: its name resolves, its port answers, its
  certificate chains to the declared authority, and it answers as the table says. They
  show all results together.
- **SERVICES-77** A wrong answer MUST refuse the command (`services.wrong`): another
  certificate, a refused login or another issuer. No answer MUST give a note
  (`services.no-answer`), because the controller can stand in another network than the
  machines. The question for consent comes after the note.

### Which endpoint

- **SERVICES-78** `machineRef` of an `ArtifactServer` MUST name the Machine with
  `access.local` (`input.invalid`).
- **SERVICES-44** A field that uses an `ArtifactServer` with several endpoints and names
  no `endpointRef` MUST be refused (`input.invalid`).

### The server

- **SERVICES-36** The artifact server MUST serve only HTTPS, on the declared port, with
  the declared certificate.
- **SERVICES-42** Before the start, `create` MUST check the certificate
  (`services.certificate`): the key belongs to it, it is valid today, it is no authority
  itself, and it covers the address of every endpoint.
- **SERVICES-8** When another program holds the port, `create` MUST refuse before any
  effect and name the program (`safety.foreign`).
- **SERVICES-79** The server MUST answer only `GET` and `HEAD`. It gives a file by its
  full path, and 404 for everything else. It never lists a folder.
- **SERVICES-14** `create` and `read` MUST count the server as `present` only after the
  server answered a request through each endpoint, with the certificate verified against
  the declared authority. SERVICES-41 proves the files later.
- **SERVICES-10** While the firewall of the controller runs, `create` MUST open the
  declared port in the zones of the endpoint addresses, now and for the next start, with
  an opening that has the owner mark. It changes no other rule.
- **SERVICES-11** While the firewall does not run, Bootwright MUST NOT start it, and
  MUST give a note (`services.firewall-off`).

### Publishing

- **SERVICES-80** The core MUST build a publication in a private folder on the same file
  system, and set owner, mode and SELinux label of every file there. Then it moves the
  folder into place in one step. The label is a copy of the label of `served/` (`chcon
  --reference`), never the default of the path. No program gets the random path as an
  argument.
- **SERVICES-41** Before a machine starts, the core MUST fetch the first byte of each
  published file through the declared endpoint, with verified TLS. When no report of an
  installer came, the message of a later failure says that this proves the server, not
  the way from the hardware controller or from the machine. The installer of a cluster
  gives no such report. When it ends with a reason of its own, nothing is added.
- **SERVICES-40** The core MUST remove a publication when its flow ends, whatever the
  outcome. A command that starts removes what an interrupted one left. When none is
  left, it empties the access log.

### The access log

- **SERVICES-81** The server MUST write each request to the access log as one line with
  one JSON object. All values are strings. The log is readable for `root` only, because
  it holds random paths.

  | Member | Holds |
  | --- | --- |
  | `time` | The end of the request, as RFC 3339 with time zone |
  | `client` | The IP address of the client |
  | `method` | For example `GET` |
  | `path` | The path of the request, decoded, without the query |
  | `query` | Everything after the first `?`, exactly as it was sent, or `""` |
  | `range` | The header `Range`, or `""` |
  | `status` | The status of the answer, for example `206` |
  | `bytes` | The bytes of the body that were sent |
- **SERVICES-82** The server MUST log every request below `<random path>/report/`, and
  at least the first requests of each connection for a file. It can leave out the many
  small reads of a medium that follow.
- **SERVICES-83** A request `GET <random path>/report/<stage>?<message>` MUST get the
  status 204, up to a query of 6,000 bytes. `<stage>` is one word of the letters `a` to
  `z`. The path needs no file.
- **SERVICES-84** A reader of the log MUST skip a line that is no JSON object, and use
  only lines whose path lies below its own random path.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `services.wrong` | SERVICES-77 | Compare the named object with the service: address, authority, login, issuer. |
| `services.no-answer` | SERVICES-77: a note | Check that the service runs. Go on when only the controller cannot reach it. |
| `services.certificate` | SERVICES-42 | Give the named Secret a certificate that covers the endpoints, with its key. |
| `services.firewall-off` | SERVICES-11: a note | Nothing. When you start the firewall, open the named port. |

## Kinds

- [ArtifactServer](../../apis/core/ArtifactServer.yaml)
- [DNSServer](../../apis/core/DNSServer.yaml),
  [NTPServer](../../apis/core/NTPServer.yaml), [Proxy](../../apis/core/Proxy.yaml),
  [Registry](../../apis/core/Registry.yaml),
  [LDAPServer](../../apis/core/LDAPServer.yaml),
  [OIDCProvider](../../apis/core/OIDCProvider.yaml)
