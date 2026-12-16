"""Exercise first enrollment, retries and unsafe lifecycle homes offline."""

import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import machine_key as keys

KEY = b"ssh-ed25519 Zml4dHVyZQ=="


# Proves: ACCESS-19, ACCESS-20, ACCESS-22.
class Enrollment(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.home = Path(scratch.name)
        self.ssh = self.home / ".ssh"
        self.file = self.ssh / "authorized_keys"

    def test_first_use_and_retry(self):
        self.assertEqual(keys.install(self.home, KEY), "installed")
        self.assertEqual(self.ssh.stat().st_mode & 0o777, 0o700)
        self.assertEqual(self.file.stat().st_mode & 0o777, 0o600)
        self.assertEqual(self.file.read_bytes(), KEY + b"\n")
        self.assertEqual(keys.install(self.home, KEY), "present")
        self.assertEqual(self.file.read_bytes(), KEY + b"\n")

    def test_preserve_other_keys_and_restrictions(self):
        self.ssh.mkdir()
        original = b"# existing entry\nssh-ed25519 b3RoZXI="
        self.file.write_bytes(original)
        self.assertEqual(keys.install(self.home, KEY), "installed")
        self.assertEqual(self.file.read_bytes(), original + b"\n" + KEY + b"\n")
        for prefix, expected in [(b"", "present"), (b'restrict,command="echo ok" ', "restricted")]:
            data = prefix + KEY + b" label\n"
            self.file.write_bytes(data)
            self.assertEqual(keys.install(self.home, KEY), expected)
            self.assertEqual(self.file.read_bytes(), data)

    def test_refuse_unsafe_paths(self):
        self.home.chmod(0o770)
        self.assertEqual(keys.install(self.home, KEY), "home")
        self.home.chmod(0o700)
        with patch.object(keys.os, "geteuid", return_value=os.getuid() + 1):
            self.assertEqual(keys.install(self.home, KEY), "home")
        self.assertFalse(self.ssh.exists())
        self.ssh.symlink_to(self.home)
        self.assertEqual(keys.install(self.home, KEY), "directory")
        self.ssh.unlink()
        self.ssh.mkdir()
        other = self.home / "unrelated"
        other.write_bytes(b"unchanged")
        self.file.symlink_to(other)
        self.assertEqual(keys.install(self.home, KEY), "file")
        self.file.unlink()
        os.link(other, self.file)
        self.assertEqual(keys.install(self.home, KEY), "file")
        self.assertEqual(other.read_bytes(), b"unchanged")

    def test_interruption_preserves_original(self):
        self.ssh.mkdir()
        self.file.write_bytes(b"original")
        with patch.object(keys.os, "replace", side_effect=OSError):
            self.assertEqual(keys.install(self.home, KEY), "file")
        self.assertEqual(self.file.read_bytes(), b"original")
        self.assertEqual(list(self.ssh.iterdir()), [self.file])

    def test_privileges_dropped_before_open(self):
        calls = []
        user = "service"
        home = os.path.join("/home", user)
        entry = keys.pwd.struct_passwd((user, "x", 2000, 3000, "", home, "/bin/sh"))
        with (patch.object(keys.pwd, "getpwnam", return_value=entry),
              patch.object(keys.os, "setgroups", lambda groups: calls.append(groups)),
              patch.object(keys.os, "setresgid", lambda *args: calls.append(args)),
              patch.object(keys.os, "setresuid", lambda *args: calls.append(args)),
              patch.object(keys, "install", lambda *args: calls.append(args))):
            for uid, key in [(0, KEY), (2001, KEY), (2000, KEY + b"\nextra")]:
                self.assertEqual(keys.as_owner(user, uid, key.decode()), "identity")
            self.assertEqual(calls, [])
            keys.as_owner(user, 2000, KEY.decode())
            self.assertEqual(calls, [[], (3000,) * 3, (2000,) * 3, (home, KEY)])


if __name__ == "__main__":
    unittest.main()
