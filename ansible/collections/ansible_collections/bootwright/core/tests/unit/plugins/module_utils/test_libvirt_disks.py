"""Exercise disk ownership at the native descriptor and crash-replay boundary."""

from contextlib import contextmanager, nullcontext
import os
from pathlib import Path
import shutil

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import libvirt_disks as disks


CREATOR = "op-" + "d" * 32
FOREIGN_CREATOR = "op-" + "e" * 32


@pytest.fixture
def fixture(tmp_path, monkeypatch):
    images, lock = tmp_path / "images", tmp_path / "locks"
    directory = images / "alpha" / "machines" / "guest"
    request = {
        "directory": str(directory),
        "uuid": "923271b2-3270-8744-9425-432b6d3cca25",
        "disks": [{"name": "root", "path": str(directory / "root.qcow2"), "sizeGiB": 1}],
        "identity": {"context": "alpha", "object": "guest", "ownershipId": "ctx-" + "c" * 32},
    }

    @contextmanager
    def parent_of_machine(path, _owners, *, create, **_options):
        # Treat the isolated pytest fixture directory as the trusted starting point.
        assert path == str(directory.parent)
        parent = Path(path)
        if create:
            parent.mkdir(parents=True, exist_ok=True)
        if not parent.exists():
            yield None
            return
        descriptor = os.open(parent, disks.held_directory.DIRECTORY)
        try:
            yield descriptor
        finally:
            os.close(descriptor)

    monkeypatch.setattr(disks.held_directory, "hold", parent_of_machine)
    return request, directory, {"images": str(images), "lock_root": str(lock), "create_image": mock_image, "hold": unchecked_image}


def unchecked_image(_directory, _lock, _name):
    return nullcontext(lambda: None)


def mock_image(descriptor, _lock, _size):
    os.write(descriptor, b"synthetic image")


def test_apply_publishes_and_reopens_the_exact_owned_inode(fixture):
    request, directory, options = fixture
    assert disks.run(request, CREATOR, "proved", **options) == {"changed": False, "held": False, "disks": []}
    assert disks.run(request, CREATOR, "present", **options)["changed"]
    root = directory / "root.qcow2"
    inode = root.stat().st_ino
    assert disks.run(request, CREATOR, "proved", **options)["disks"] == [root.name]
    assert not disks.run(request, CREATOR, "present", **options)["changed"]
    assert root.stat().st_ino == inode
    with pytest.raises(disks.Refused, match="does not carry this apply"):
        disks.run(request, FOREIGN_CREATOR, "absent", **options)
    assert root.exists()
    assert disks.run(request, CREATOR, "absent", **options)["changed"]
    assert not disks.run(request, CREATOR, "absent", **options)["changed"]
    assert not directory.exists()


@pytest.mark.parametrize("state", ["proved", "present", "absent"])
def test_a_preexisting_same_name_directory_and_disk_are_preserved(fixture, state):
    request, directory, options = fixture
    directory.mkdir(parents=True, mode=0o711)
    root = directory / "root.qcow2"
    root.write_bytes(b"foreign")
    with pytest.raises(disks.Refused, match="does not carry this apply"):
        disks.run(request, CREATOR, state, **options)
    assert root.read_bytes() == b"foreign"


def test_copying_the_xattr_to_another_disk_cannot_certify_it(fixture):
    request, directory, options = fixture
    disks.run(request, CREATOR, "present", **options)
    root = directory / "root.qcow2"
    copy = directory.parent / "other.qcow2"
    copy.write_bytes(b"foreign")
    os.setxattr(copy, disks.MARK, os.getxattr(root, disks.MARK))
    copy.replace(root)
    with pytest.raises(disks.Refused, match="present disk does not carry"):
        disks.run(request, CREATOR, "absent", **options)
    assert root.read_bytes() == b"foreign"


def test_retry_replaces_only_the_owned_stage_of_an_interrupted_image(fixture):
    request, directory, options = fixture

    def interrupted(descriptor, lock, size):
        mock_image(descriptor, lock, size)
        raise OSError("synthetic stop after the image write")

    with pytest.raises(OSError, match="synthetic stop"):
        disks.run(request, CREATOR, "present", **dict(options, create_image=interrupted))
    assert disks.run(request, CREATOR, "proved", **options) == {"changed": False, "held": True, "disks": []}
    assert disks.run(request, CREATOR, "present", **options)["changed"]
    assert sorted(entry.name for entry in directory.iterdir()) == ["root.qcow2"]


@pytest.mark.parametrize("kind", ["symbolic", "hard"])
def test_an_unexpected_link_cannot_be_published_or_retired(fixture, tmp_path, kind):
    request, directory, options = fixture
    disks.run(request, CREATOR, "present", **options)
    root = directory / "root.qcow2"
    foreign = tmp_path / "foreign.qcow2"
    foreign.write_bytes(b"outside")
    root.unlink()
    if kind == "symbolic":
        root.symlink_to(foreign)
    else:
        os.link(foreign, root)
    with pytest.raises(disks.Refused, match="unsafe entry"):
        disks.run(request, CREATOR, "absent", **options)
    assert foreign.read_bytes() == b"outside"
    assert root.exists()


@pytest.mark.skipif(not shutil.which("qemu-img") or not shutil.which("qemu-io"), reason="local QEMU image tools are required")
def test_the_root_replacement_fences_writers_to_both_inodes(fixture):
    request, directory, options = fixture
    images, lock_root = options["images"], options["lock_root"]
    disks.run(request, CREATOR, "present", images=images, lock_root=lock_root)
    path, sizes, owner = disks.claim(request, CREATOR, images)
    guarded = []

    def try_writer(directory_fd, name):
        image = "/proc/self/fd/%d/%s" % (directory_fd, name)
        return disks.bounded_process.run(["/usr/bin/qemu-io", "-f", "qcow2", "-c", "info", image], timeout=5, limit=4096,
                                         environment={"LC_ALL": "C", "PATH": "/usr/bin:/usr/sbin"}, pass_fds=(directory_fd,))

    lock = disks.host_lock.hold(disks.LOCK, CREATOR, root=lock_root)
    try:
        with disks.disk_directory(path, owner) as (_parent, held, _name):
            def verify():
                for name in ("root.qcow2", disks.stage_of("root.qcow2")):
                    result = try_writer(held, name)
                    assert result.code != 0 and b"lock" in result.stderr
                    guarded.append(name)

            disks.publish_image(held, lock, "root.qcow2", sizes["root.qcow2"], owner, verify_replacement=verify,
                                reset_mark=CREATOR + "/test-reset")
            assert try_writer(held, "root.qcow2").code == 0
    finally:
        disks.host_lock.release(lock)
    assert len(guarded) == 2
    assert os.getxattr(directory / "root.qcow2", disks.RESET_MARK) == (CREATOR + "/test-reset").encode("ascii")


@pytest.mark.parametrize("state", ("proved", "present", "absent"))
def test_an_existing_unmarked_directory_stage_is_never_adopted_or_deleted(fixture, state):
    request, directory, options = fixture
    staged = directory.with_name(disks.stage_of(directory.name))
    staged.mkdir(parents=True, mode=0o700)
    inode = staged.stat().st_ino
    with pytest.raises(disks.Refused, match="prepared Machine disk directory has another owner"):
        disks.run(request, CREATOR, state, **options)
    assert staged.stat().st_ino == inode and not directory.exists()


@pytest.mark.parametrize("state", ("proved", "present", "absent"))
def test_an_existing_unmarked_image_stage_is_never_adopted_or_deleted(fixture, state):
    request, directory, options = fixture
    disks.run(request, CREATOR, "present", **options)
    (directory / "root.qcow2").unlink()
    staged = directory / disks.stage_of("root.qcow2")
    staged.touch(mode=0o600)
    inode = staged.stat().st_ino
    with pytest.raises(disks.Refused, match="staged disk does not belong to this apply"):
        disks.run(request, CREATOR, state, **options)
    assert staged.stat().st_ino == inode and staged.read_bytes() == b""


@pytest.mark.parametrize("field", ("no-dependencies", "implicit-backing", "implicit-data-file"))
def test_only_a_marked_header_without_implicit_dependencies_is_standalone(fixture, field):
    request, directory, options = fixture
    disks.run(request, CREATOR, "present", **options)
    root = directory / "root.qcow2"
    header = bytearray(104)
    header[:8] = bytes.fromhex("514649fb00000003")
    if field == "implicit-backing":
        header[15] = 104
    if field == "implicit-data-file":
        header[79] = 4
    root.write_bytes(header)
    assert disks.standalone_image(str(root), request["identity"]["ownershipId"], CREATOR, "alpha", "guest",
                                  request["uuid"], images=options["images"]) == (field == "no-dependencies")


def test_an_existing_marked_image_stage_is_fenced_and_not_recreated(fixture):
    request, directory, options = fixture
    disks.run(request, CREATOR, "present", **options)
    path, sizes, owner = disks.claim(request, CREATOR, options["images"])
    witness = CREATOR + "/reset-step"
    lock = disks.host_lock.hold(disks.LOCK, CREATOR, root=options["lock_root"])
    try:
        with disks.disk_directory(path, owner) as (_parent, held, _leaf):
            stage = disks.stage_image(held, lock, "root.qcow2", sizes["root.qcow2"], owner, witness, mock_image)
            inode = (directory / stage).stat().st_ino
            with pytest.raises(disks.Refused, match="another disk action"):
                disks.stage_image(held, lock, "root.qcow2", sizes["root.qcow2"], owner, witness + "-other", mock_image)
            seen = []

            def hold(_directory, _lock, name):
                seen.append(name)
                return unchecked_image(_directory, _lock, name)

            def do_not_rewrite(*_args):
                pytest.fail("a named staged image must never be rewritten")

            disks.publish_image(held, lock, "root.qcow2", sizes["root.qcow2"], owner,
                                verify_replacement=lambda: None, reset_mark=witness, create_image=do_not_rewrite, hold=hold)
            assert set(seen) == {"root.qcow2", stage}
            assert (directory / "root.qcow2").stat().st_ino == inode and not (directory / stage).exists()
    finally:
        disks.host_lock.release(lock)


def test_apply_cannot_rename_a_reused_stage_without_an_unused_proof(fixture):
    request, directory, options = fixture
    path, sizes, owner = disks.claim(request, CREATOR, options["images"])
    lock = disks.host_lock.hold(disks.LOCK, CREATOR, root=options["lock_root"])
    try:
        with disks.disk_directory(path, owner, create=True) as (_parent, held, _leaf):
            stage = disks.stage_image(held, lock, "root.qcow2", sizes["root.qcow2"], owner, "", mock_image)
        inode = (directory / stage).stat().st_ino
    finally:
        disks.host_lock.release(lock)
    with pytest.raises(disks.Refused, match="did not prove the prepared image unused"):
        disks.run(request, CREATOR, "present", verify_staging=lambda: False, **options)
    assert (directory / stage).stat().st_ino == inode and not (directory / "root.qcow2").exists()
    assert disks.run(request, CREATOR, "present", verify_staging=lambda: True, **options)["changed"]
    assert not (directory / stage).exists() and (directory / "root.qcow2").stat().st_ino == inode
