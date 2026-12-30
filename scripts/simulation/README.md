# Simulation

The real program `bootwright`, with the real extensions and add-ons, builds the example
[`cloud-platform`](../../examples/cloud-platform/README.md) on your computer. Only what is
outside of the program is a stand-in: hardware, hosts, products and servers. So it shows
what no test of one extension can: what one unit hands to the next, their order, and
whether `plan` and `capture` agree with the whole platform afterwards.

A stand-in proves nothing about a product. For that there is the [lab](../lab/README.md),
and in the end the hardware.

## Use

```
make simulate                                  # everything
make simulate ONLY='StorageCluster/*'          # these units and what they need
make simulate SCENARIO=hand                    # the world stands, and you type the commands
```

It ends with `Good.`, or with what was wrong, the log of the unit that failed, and every
line `ODD:` for something that a stand-in did not expect. `simulate.py --keep FOLDER`
also gives you all logs and the files of all machines.

It needs no root, no network, and 4 GB of free memory. Everything takes about 15 minutes.
These programs must be there: `unshare`, `ip`, `python3` with `yaml`, `openssl`, `ssh`,
`gpg`, `git`, `podman`, `mkksiso`, `nmstatectl`, `helm`, `kustomize`, and `oc` or
`kubectl`.

## How it works

Everything runs in namespaces of its own, with a new root in memory. In there, your
computer is the controller of the example at its address, and one Python process is the
rest of the world. It has the addresses of a machine only while the machine runs.

| File | Plays |
| --- | --- |
| `simulate.py`, `scenarios.py` | Nothing. They start the box and the program |
| `box.py` | The namespaces and the root of the controller |
| `inputs.py` | The person who fills in the example, with invented secrets |
| `world.py` | What all stand-ins share: one state, names, certificates, servers |
| `outside.py` | DNS, time, directory, sign-on, proxy and the internet behind it |
| `controller.py` | `podman`, `systemd` and `mkksiso` of the controller |
| `machines.py` | Physical hosts: disks, power, hardware controller, and what `ssh` meets |
| `rhel.py` | The installer of RHEL, a host with it, and the Satellite |
| `storage.py` | Ceph: hosts, pools, gateways, users and buckets as one cluster |
| `openshift.py` | `openshift-install`, and the machines that start its medium |
| `cluster.py` | One OpenShift cluster: its API, its nodes and its router |
| `products.py` | What the operators of the add-ons bring, and when each thing is ready |
| `virtual.py` | OpenShift Virtualization. Its machines become the nodes of another cluster |
| `fleet.py` | What clusters do with each other: management with backups, security, mesh |
| `git.py` | GitLab with a real Git behind it, its database and Redis, and Argo CD |

A stand-in is the fake of the tests of its extension wherever there is one, so both learn
from what a real product did. When a stand-in is wrong, correct it there.
