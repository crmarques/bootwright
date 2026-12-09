"""A swept lend stays available to a live copy and leaves on the next lend after it stops."""

import os
from pathlib import Path
import subprocess
import sys

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import lent_custody


@pytest.mark.serial
def test_a_child_keeps_the_lend_after_its_owner_closes_it(tmp_path):
    def stage(directory):
        Path(directory, "auth.json").write_text("synthetic credential", encoding="ascii")

    child = None
    try:
        with lent_custody.lend(stage, str(tmp_path)) as (directory, descriptor):
            auth = Path(directory, "auth.json")
            assert auth.is_file()
            child = subprocess.Popen(
                [sys.executable, "-c", "import sys; sys.stdin.buffer.read(1)"],
                stdin=subprocess.PIPE, pass_fds=(descriptor,),
            )
        assert auth.is_file()
        assert lent_custody.collect(str(tmp_path)) is False
        with lent_custody.lend(stage, str(tmp_path)):
            assert auth.is_file()
        child.kill()
        child.wait(timeout=5)
        assert lent_custody.collect(str(tmp_path)) is True
        assert not auth.exists()
        assert lent_custody.collect(str(tmp_path)) is False
    finally:
        if child is not None:
            if child.poll() is None:
                child.kill()
                child.wait(timeout=5)
            child.stdin.close()


def test_lending_sweeps_a_stage_but_leaves_a_symlink_alone(tmp_path):
    abandoned = tmp_path / ("lend-stage-" + "a" * 32)
    abandoned.mkdir(mode=0o700)
    outside = tmp_path / "foreign"
    outside.mkdir()
    link = tmp_path / ("lend-" + "b" * 32)
    link.symlink_to(outside)
    with lent_custody.lend(lambda _path: None, str(tmp_path)) as (path, _descriptor):
        assert os.path.isdir(path)
        assert not abandoned.exists()
        assert link.is_symlink()
    assert outside.is_dir()
