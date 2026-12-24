# example-adc

`example-adc` teaches Bootwright load balancers on an appliance of another
vendor, reached over its API. `adc` is the word of the trade for such a device.

| Topic | Answer |
| --- | --- |
| Gives | Load balancers (`LoadBalancer`), without a Machine (SERVICES-74). |
| Limits | One object for each set of addresses: each frontend listens on every address of its object. The network team installs, licenses and upgrades the appliance. |
| Rights | `network`: the API of the appliance, and the addresses that clients dial. |
| On the controller | Nothing more. |
| From the operator | A login with rights in one partition, and that partition. |
| After an interruption | `act` converges: it reads what the partition holds and completes it. |
| A removal leaves | Everything on the appliance that Bootwright did not make. |
