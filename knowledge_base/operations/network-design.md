# How to design the networks of a platform

- **Rules:** NETWORKS-11, NETWORKS-12, NETWORKS-13
- **Source:** design advice, not measured

- Bind every physical port by its MAC address, and tag a VLAN at one point of
  each path.
- Keep storage traffic off the default route of the machine.
- Prove forward and return routing before a cluster gets a member on another
  subnet.
