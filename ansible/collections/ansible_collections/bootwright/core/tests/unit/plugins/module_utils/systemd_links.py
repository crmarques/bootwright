"""systemctl enable and disable as they change a unit directory, for the fakes of the owned unit tests.

`systemctl enable --no-reload NAME` links NAME into the wants directory of each
WantedBy= of its [Install] section and reloads nothing; `disable` removes those
links (systemctl(1), systemd.unit(5) [Install]).
"""

from __future__ import annotations

import os
import pathlib

SYSTEMCTL = "/usr/bin/systemctl"


def wanted_by(unit):
    targets = []
    for line in unit.read_text(encoding="utf-8").splitlines():
        if line.startswith("WantedBy="):
            targets.extend(line[len("WantedBy="):].split())
    return targets


def emulate(argv, root, misdirect=None):
    """The answer of an enable or disable argv against root, or None for any other argv.

    misdirect, when set, is where a broken enable points its link instead."""
    if argv[0] != SYSTEMCTL or argv[1] not in ("enable", "disable"):
        return None
    root = pathlib.Path(root)
    unit = root / argv[-1]
    if not unit.exists():
        return 1, "", "Failed to %s unit: Unit file %s does not exist.\n" % (argv[1], argv[-1])
    for target in wanted_by(unit):
        link = root / (target + ".wants") / argv[-1]
        if argv[1] == "enable" and not os.path.lexists(link):
            link.parent.mkdir(mode=0o755, exist_ok=True)
            os.symlink(misdirect or str(unit), link)
        elif argv[1] == "disable" and link.is_symlink():
            link.unlink()
    return 0, "", ""
