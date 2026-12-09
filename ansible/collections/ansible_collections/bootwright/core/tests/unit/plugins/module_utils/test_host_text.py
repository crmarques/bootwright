"""The Python side of bounded host text keeps what Go's HostText keeps and withholds the rest."""

from __future__ import annotations

import pytest

from ansible_collections.bootwright.core.plugins.module_utils.host_text import DEFAULT_BOUND, VALUE_BOUND, host_text, kept


def test_text_inside_its_bound_is_kept_and_anything_else_is_withheld_with_its_length():
    assert host_text("x" * DEFAULT_BOUND) == "x" * DEFAULT_BOUND and host_text("") == "" and host_text(None) == ""
    for value, size in (("x" * (DEFAULT_BOUND + 1), DEFAULT_BOUND + 1), ("\x1b[31m", 5), ("a\x00", 2), ("a\nb", 3), ("a\rb", 3), ("café", 5),
                        ("\ud800", 3)):
        assert host_text(value) == "<withheld: %d bytes>" % size
    assert host_text("x" * VALUE_BOUND, VALUE_BOUND) == "x" * VALUE_BOUND and host_text("x" * 201, VALUE_BOUND) == "<withheld: 201 bytes>"
    assert host_text("<withheld: 20480 bytes>") == "<withheld: 20480 bytes>" and kept("a b~") and not kept("\x7f")


def test_anything_but_text_is_refused():
    for value in (1, True, ["x"], {"a": 1}, b"x"):
        with pytest.raises(ValueError):
            host_text(value)
