# Decisions of mirror-registry

- **Extension:** `mirror-registry`
- **Owns:** Choices about this product that had real alternatives

Status: `A` accepted, `D` decided, `P` proposed. † means "form proposed": the
owner stated the intent, not yet the form.

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-217 | A | One registry for the images of Red Hat and of IBM, set up by Red Hat's installer `mirror-registry` (the owner, 2026-12-23). | Three containers of Quay with files that Bootwright writes: no vendor supports that on one machine. |
| DEC-218 | D | The installer runs in an account of its own, with a password that is thrown away with the empty database. The API then makes the two declared users. † | The declared password as an option of the installer: every account of the Machine can read it there. The registry as installed: everyone can pull and sign up. The installer as root: it asks for an SSH login as root. |
