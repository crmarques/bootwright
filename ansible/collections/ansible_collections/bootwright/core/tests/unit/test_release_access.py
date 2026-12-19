import os
from pathlib import Path
import importlib.util
import tempfile

import pytest


# Proves: OS-55
def test_only_the_installed_key_is_removed():
    worker = Path(__file__).resolve().parents[2] / "roles/managedos_install_anaconda/files/release_access.py"
    spec = importlib.util.spec_from_file_location("release_access", worker)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    release = module.release
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        marker = root / "marker"
        marker.write_text("owned")
        keys = root / ".ssh/authorized_keys"
        keys.parent.mkdir()
        keys.write_text("ssh-ed25519 installed\nssh-ed25519 independent\n")
        with pytest.raises(ValueError):
            release(root, os.getuid(), marker, "other", "ssh-ed25519 installed")
        release(root, os.getuid(), marker, "owned", "ssh-ed25519 installed")
        assert not marker.exists()
        assert keys.read_text() == "ssh-ed25519 independent\n"
