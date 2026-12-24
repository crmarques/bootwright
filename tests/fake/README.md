# fake

`fake` teaches Bootwright networks and a clock that exist only for its tests. A
build never ships it (HARNESS-8).

| Topic | Answer |
| --- | --- |
| Gives | Networks (`Network`) and time servers (`NTPServer`). |
| Limits | The product listens only on this controller, over `http`. Its machine speaks no SSH: it takes one order per line. |
| Rights | `network`: a network is a store on the product, reached over its API. `host`: the clock works on the machine that `machineRef` names. |
| On the controller | Python 3 for the programs, and the Ansible of Bootwright for the playbooks. |
| From the operator | A login for the product. |
| After an interruption | Nothing of its own: once the stop of the last attempt is admitted (SAFETY-56), the step is observed, then continued or blocked (PLAN-26). |
| A removal leaves | Nothing. |

The two are unlike on purpose. A network has a product with an API, facts of its
own, owned parts, a secret value that it saves before the product needs it, and
a key pair that the product makes and that fills a Secret (SECRETS-97). The
clock runs on a machine, with none of these. The network is a program. The clock
changes its machine with playbooks, a module and a role in `shared/`, and only
reads with a program.

`config.fault` makes the code
break the protocol in one way, so that a test can see that the runner notices
it. `tests/product.py` is the product, and the machine.
