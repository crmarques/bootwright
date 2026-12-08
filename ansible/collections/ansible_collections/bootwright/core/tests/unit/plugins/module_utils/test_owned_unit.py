"""One owned unit's files: published and linked only on change, reloaded only then, recovered after a cut-off and never foreign."""

import os

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import owned_unit
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import systemd_links

NAME = "bootwright-lab-host-example.service"
MARK = ("# Bootwright owned example: ctx-" + "c" * 32 + " " + NAME + "\n").encode()
WANTS = "multi-user.target.wants"


class Systemd:
    """systemd as the helper reads it: NeedDaemonReload while the files changed since the last reload (systemd.unit(5))."""

    def __init__(self, root):
        self.root = root
        self.calls = []
        self.fail = ""
        self.state = "inactive"
        self.misdirect = None
        self.loaded = self.snapshot()

    def snapshot(self):
        path, link = self.root / NAME, self.root / WANTS / NAME
        return (path.read_bytes() if path.exists() else None, link.is_symlink())

    def run(self, argv, **kwargs):
        assert kwargs["check_rc"] is False and argv[0] == owned_unit.SYSTEMCTL
        self.calls.append(argv[1:])
        if argv[1] == self.fail:
            return 1, "", "injected"
        linked = systemd_links.emulate(argv, self.root, self.misdirect)
        if linked is not None:
            return linked
        if argv[1] == "daemon-reload":
            self.loaded = self.snapshot()
        if argv[1] == "show" and argv[2] == "--property=LoadState":
            return 0, ("loaded" if self.loaded[0] is not None else "not-found") + "\n", ""
        if argv[1] == "show" and argv[2] == "--property=NeedDaemonReload":
            return 0, "yes\n" if self.loaded[0] is not None and self.snapshot() != self.loaded else "no\n", ""
        if argv[1] == "show":
            return 0, self.state + "\n", ""
        if argv[1] == "reset-failed":
            self.state = "inactive"
        return 0, "", ""

    def reloads(self):
        return self.calls.count(["daemon-reload"])


def unit(root, body="[Service]\nType=oneshot\n\n[Install]\nWantedBy=multi-user.target\n"):
    return owned_unit.unit(NAME, MARK, MARK + body.encode(), WANTS, str(root), os.geteuid())


def test_converge_publishes_links_and_reloads_once_then_nothing(tmp_path):
    systemd = Systemd(tmp_path)
    assert owned_unit.converge(systemd.run, unit(tmp_path))
    assert (tmp_path / NAME).read_bytes() == unit(tmp_path).content
    assert os.readlink(tmp_path / WANTS / NAME) == str(tmp_path / NAME)
    assert oct((tmp_path / NAME).stat().st_mode & 0o777) == "0o644"
    assert systemd.reloads() == 1
    assert not owned_unit.converge(systemd.run, unit(tmp_path))
    assert systemd.reloads() == 1


def test_changed_content_is_republished_and_reloaded(tmp_path):
    systemd = Systemd(tmp_path)
    owned_unit.converge(systemd.run, unit(tmp_path))
    assert owned_unit.converge(systemd.run, unit(tmp_path, "[Service]\nType=simple\n"))
    assert systemd.reloads() == 2


@pytest.mark.parametrize("cut", ["daemon-reload", "after-publish"])
def test_a_cut_off_apply_completes_on_the_next(tmp_path, cut, monkeypatch):
    systemd = Systemd(tmp_path)
    owned_unit.converge(systemd.run, unit(tmp_path))
    changed = unit(tmp_path, "[Service]\nType=simple\n")
    if cut == "daemon-reload":
        systemd.fail = "daemon-reload"
        with pytest.raises(ValueError):
            owned_unit.converge(systemd.run, changed)
        systemd.fail = ""
    else:
        monkeypatch.setattr(owned_unit, "reload", lambda *arguments: (error for error in ()).throw(KeyboardInterrupt()))
        with pytest.raises(KeyboardInterrupt):
            owned_unit.converge(systemd.run, changed)
        monkeypatch.undo()
    assert not owned_unit.converge(systemd.run, changed)
    assert systemd.calls[-1] == ["daemon-reload"] and systemd.snapshot() == systemd.loaded


def test_a_cut_off_between_publication_and_link_links_and_reloads_next(tmp_path, monkeypatch):
    systemd = Systemd(tmp_path)
    monkeypatch.setattr(owned_unit, "link", lambda *arguments: (error for error in ()).throw(KeyboardInterrupt()))
    with pytest.raises(KeyboardInterrupt):
        owned_unit.converge(systemd.run, unit(tmp_path))
    monkeypatch.undo()
    assert owned_unit.converge(systemd.run, unit(tmp_path))
    assert (tmp_path / WANTS / NAME).is_symlink() and systemd.reloads() == 1


@pytest.mark.parametrize("collision", ["mark", "symlink", "wants", "dropin", "mode"])
def test_a_foreign_unit_refuses_before_any_change(tmp_path, collision):
    systemd = Systemd(tmp_path)
    path = tmp_path / NAME
    if collision == "mark":
        path.write_bytes(b"# another tool\n[Service]\n")
    elif collision == "symlink":
        path.symlink_to(tmp_path / "outside")
    elif collision == "wants":
        owned_unit.converge(systemd.run, unit(tmp_path))
        (tmp_path / WANTS / NAME).unlink()
        (tmp_path / WANTS / NAME).symlink_to(tmp_path / "other.service")
    elif collision == "dropin":
        (tmp_path / (NAME + ".d")).mkdir()
    else:
        path.write_bytes(unit(tmp_path).content)
        path.chmod(0o666)
    before = sorted(str(entry) for entry in tmp_path.rglob("*"))
    calls = list(systemd.calls)
    for action in (owned_unit.converge, owned_unit.remove):
        with pytest.raises((ValueError, OSError)):
            action(systemd.run, unit(tmp_path))
    assert sorted(str(entry) for entry in tmp_path.rglob("*")) == before
    assert systemd.calls == calls


def test_a_stage_a_killed_publication_left_is_swept_and_no_other(tmp_path):
    systemd = Systemd(tmp_path)
    own = tmp_path / (owned_unit.stage_prefix(NAME) + "0" * 24)
    own.write_bytes(b"partial")
    other = tmp_path / (owned_unit.stage_prefix("bootwright-other-host-example.service") + "0" * 24)
    other.write_bytes(b"in flight")
    owned_unit.converge(systemd.run, unit(tmp_path))
    assert not own.exists() and other.exists()
    own.write_bytes(b"partial")
    assert not owned_unit.converge(systemd.run, unit(tmp_path))
    assert not own.exists() and other.exists()


def test_directories_are_synced_after_publication_and_link(tmp_path, monkeypatch):
    synced = []
    real = os.fsync
    monkeypatch.setattr(os, "fsync", lambda fd: synced.append(os.readlink("/proc/self/fd/%d" % fd)) or real(fd))
    owned_unit.converge(Systemd(tmp_path).run, unit(tmp_path))
    assert str(tmp_path) in synced and str(tmp_path / WANTS) in synced


def test_remove_takes_back_link_and_file_and_repeats_as_a_no_op(tmp_path):
    systemd = Systemd(tmp_path)
    owned_unit.converge(systemd.run, unit(tmp_path))
    assert owned_unit.remove(systemd.run, unit(tmp_path))
    assert not (tmp_path / NAME).exists() and not (tmp_path / WANTS / NAME).is_symlink()
    reloads = systemd.reloads()
    assert not owned_unit.remove(systemd.run, unit(tmp_path))
    assert systemd.reloads() == reloads


def test_a_removal_cut_off_before_its_reload_reloads_on_the_next(tmp_path):
    systemd = Systemd(tmp_path)
    owned_unit.converge(systemd.run, unit(tmp_path))
    systemd.fail = "daemon-reload"
    with pytest.raises(ValueError):
        owned_unit.remove(systemd.run, unit(tmp_path))
    systemd.fail = ""
    assert not owned_unit.remove(systemd.run, unit(tmp_path))
    assert systemd.snapshot() == systemd.loaded == (None, False)


def test_remove_clears_a_failed_state(tmp_path):
    systemd = Systemd(tmp_path)
    owned_unit.converge(systemd.run, unit(tmp_path))
    systemd.state = "failed"
    assert owned_unit.remove(systemd.run, unit(tmp_path))
    assert ["reset-failed", NAME] in systemd.calls


@pytest.mark.parametrize("arguments", [
    ("other/" + NAME, MARK, MARK, WANTS),
    (NAME, b"# no newline", b"# no newline", WANTS),
    (NAME, b"# names another unit\n", b"# names another unit\n", WANTS),
    (NAME, MARK, b"[Unit]\n" + MARK, WANTS),
    (NAME, MARK, MARK, "multi-user.target"),
])
def test_an_unvalidated_unit_is_refused(arguments):
    with pytest.raises(ValueError):
        owned_unit.unit(*arguments)


def test_the_owned_unit_is_enabled_and_disabled_by_systemctl_without_a_reload(tmp_path):
    """Native tool first: systemctl enables and disables; the helper only proves the link it left."""
    systemd = Systemd(tmp_path)
    owned_unit.converge(systemd.run, unit(tmp_path))
    assert ["enable", "--no-reload", NAME] in systemd.calls
    assert os.readlink(tmp_path / WANTS / NAME) == str(tmp_path / NAME)
    owned_unit.remove(systemd.run, unit(tmp_path))
    assert ["disable", "--no-reload", NAME] in systemd.calls
    assert not os.path.lexists(tmp_path / WANTS / NAME) and not (tmp_path / NAME).exists()


def test_an_enable_that_leaves_another_link_refuses(tmp_path):
    systemd = Systemd(tmp_path)
    systemd.misdirect = "/usr/lib/systemd/system/" + NAME
    with pytest.raises(ValueError, match="systemctl enable"):
        owned_unit.converge(systemd.run, unit(tmp_path))
    assert systemd.reloads() == 0


def test_a_disable_that_leaves_the_link_refuses_before_the_file_goes(tmp_path):
    systemd = Systemd(tmp_path)
    owned_unit.converge(systemd.run, unit(tmp_path))
    systemd.fail = "disable"
    with pytest.raises(ValueError, match="systemctl disable"):
        owned_unit.remove(systemd.run, unit(tmp_path))
    assert (tmp_path / NAME).exists()


def test_a_foreign_link_without_the_unit_file_refuses_and_stays(tmp_path):
    """Review: a link to another target where the unit file is absent is foreign, never removed."""
    systemd = Systemd(tmp_path)
    (tmp_path / WANTS).mkdir()
    os.symlink("/usr/lib/systemd/system/" + NAME, tmp_path / WANTS / NAME)
    with pytest.raises(ValueError, match="not this context's"):
        owned_unit.remove(systemd.run, unit(tmp_path))
    with pytest.raises(ValueError, match="not this context's"):
        owned_unit.converge(systemd.run, unit(tmp_path))
    assert os.readlink(tmp_path / WANTS / NAME) == "/usr/lib/systemd/system/" + NAME


def test_a_dangling_owned_link_is_removed_without_systemctl(tmp_path):
    systemd = Systemd(tmp_path)
    owned_unit.converge(systemd.run, unit(tmp_path))
    (tmp_path / NAME).unlink()
    assert owned_unit.remove(systemd.run, unit(tmp_path))
    assert not os.path.lexists(tmp_path / WANTS / NAME)
    assert ["disable", "--no-reload", NAME] not in systemd.calls


@pytest.mark.parametrize("line", ["Alias=other.service", "Also=other.service"])
def test_a_unit_whose_install_section_names_another_unit_is_refused(tmp_path, line):
    body = "[Service]\nType=oneshot\n\n[Install]\nWantedBy=multi-user.target\n%s\n" % line
    with pytest.raises(ValueError, match="Alias"):
        unit(tmp_path, body)


def test_a_brand_new_unit_cut_off_before_its_reload_reloads_next(tmp_path, monkeypatch):
    systemd = Systemd(tmp_path)
    monkeypatch.setattr(owned_unit, "reload", lambda *arguments: (error for error in ()).throw(KeyboardInterrupt()))
    with pytest.raises(KeyboardInterrupt):
        owned_unit.converge(systemd.run, unit(tmp_path))
    monkeypatch.undo()
    owned_unit.converge(systemd.run, unit(tmp_path))
    assert systemd.reloads() == 1
