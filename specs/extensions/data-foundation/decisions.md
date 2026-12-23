# Decisions of data-foundation

- **Extension:** `data-foundation`
- **Owns:** Choices about this product that had real alternatives

Status: `A` accepted, `D` decided, `P` proposed. † means "form proposed": the
owner stated the intent, not yet the form.

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-16 | A | Use the vendor's export script of the admitted release; track created users and guard keys. | A hand-kept hash list; managing users that existed. |
| DEC-84 | A | Site recovery is qualified apart. GitOps manages FDF and ACM Metro-DR; operators authorize recovery. | One fixed topology; failover by Bootwright. |
