# Operations: scenarios

Rules: [operations](operations.md).

### STATE-S35 Who changed what

Proves: STATE-32, STATE-110, STATE-111, STATE-112.

- Given an `apply` that changed the port of the Proxy `egress` and gave a new
  version of the Secret `proxy-login` to it
- When the operator runs `bootwright logs --operation <id> -o json`
- Then one event names the account, the commits and the accepted plan
- And one names the step, the decision and the old and the new port, and the
  Secret only with both version ids
- And one names each call with the vendor's tool, the machine where it worked,
  its result and its duration
- When the controller loses power during a call
- Then the last event of the log names that call and its target

### STATE-S36 The operator decides which logs go

Proves: STATE-34, STATE-41, STATE-113, STATE-121, STATE-122, STATE-123,
STATE-124.

- Given a context with 40 operations of the last two years, among them an old
  one that left a step of the Proxy `egress` unfinished, which `store-01` does
  not need
- When the operator runs `bootwright apply --kind Machine --name store-01`
- Then no log and no retained output goes, whatever their total size is
- When the operator runs `bootwright logs delete --older-than 90d --keep-last
  10`
- Then the question names the operations that ended more than 90 days ago, but
  none of the last ten, and the bytes that become free
- And it names the operation of `egress` as left out, but not one whose failed
  step a later operation finished
- When the operator answers yes
- Then `bootwright logs list` no longer shows the deleted ones
- And `operation show --id` of one of them still gives each outcome, and says
  when and by which account its log was deleted
- And `bootwright logs --operation` for it is refused with `state.no-output`

### STATE-S42 Make room by size

Proves: STATE-121, STATE-122, STATE-123, STATE-125, STATE-126.

- Given a context whose operations hold 6 GiB of retained output, 1 GiB of it
  from an operation that still runs
- When the operator runs `bootwright logs delete --max-size 2Gi --raw`
- Then the retained output of the oldest operations goes until the others that
  do not run hold at most 2 GiB, and every log stays
- And the running operation is named with its 1 GiB, and loses nothing
- When the operator runs `bootwright logs delete --controller --older-than 90d
  --raw`
- Then Bootwright refuses with `cli.usage` and deletes nothing
- When the operator runs it again without `--raw`
- Then the older events of the controller and the older outputs of package
  transactions go, and no log of a context
- And `bootwright logs list --controller` shows what is left, with its size

### STATE-S41 A deletion leaves its trace

Proves: STATE-120, STATE-122, STATE-124, STATE-126.

- Given a context whose activity log goes back two years
- When a timer runs `bootwright logs delete --activity --older-than 365d
  --yes`
- Then the events of the first year are gone, and each younger one is still
  there
- And the newest events are those of this deletion, with the account, the flags
  and the freed bytes
- When somebody runs `bootwright logs delete` without a flag
- Then Bootwright refuses with `cli.usage` and deletes nothing

### STATE-S39 Who restarted the machine?

Proves: STATE-120, STATE-112, ACCESS-48.

- Given that ana ran `bootwright machine power restart --name store-01`, and
  ben opened a session on `store-01` an hour later
- When the operator runs `bootwright logs --activity`
- Then it shows the restart with the account, the time, the hardware
  controller that was called and the result, and after it the session with its
  caller and grant
- And neither shows a password or what ben typed
- When the administrator admitted a new vendor key with `bootwright controller
  trust signer add`
- Then `bootwright logs --controller` shows that change
