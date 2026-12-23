# Advanced Cluster Management: scenarios

Rules: [Advanced Cluster Management](acm.md).

### ACM-S1 Passive restore behind the active hub

Proves: ACM-5, ACM-6, FLEET-16, FLEET-17.

- Given two selected members behind the active hub
- When the packages render for both hubs
- Then only the active hub gets the policy
- And the passive restore skips managed clusters
- And protection, backup freshness and exclusive authority are verified on a
  live deployment separately
