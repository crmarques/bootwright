# A module that reads its own source fails with a syntax error

- **Source:** seen with the code on main

Ansible imports module utilities from a ZIP. `inspect.getsource` then rebuilds
the lines through `linecache`, which splits at literal Unicode line and
paragraph separators (U+2028, U+2029). So a string that holds them becomes
invalid Python. Write them as ASCII escapes.

A worker that loads its source only in a forked child can fail in a clean
interpreter while the in-process test passes. Test it under `python -I`.
