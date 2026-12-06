"""The runner protocol writer frames, bounds and acknowledges on fixed descriptors."""

import json
import os
import unittest
from unittest.mock import patch

from ansible_collections.bootwright.core.plugins.module_utils import controller_channel


class Channel:
    """Binds the fixed descriptors 3 and 4 to pipes for one exchange."""

    def __init__(self, response=b"proceed\n"):
        self.response = response
        self.saved = {}

    def __enter__(self):
        result_read, result_write = os.pipe()
        authorization_read, authorization_write = os.pipe()
        os.write(authorization_write, self.response)
        os.close(authorization_write)
        self.result = result_read
        for descriptor, replacement in ((3, result_write), (4, authorization_read)):
            try:
                self.saved[descriptor] = os.dup(descriptor)
            except OSError:
                self.saved[descriptor] = None
            os.dup2(replacement, descriptor)
            os.close(replacement)
        return self

    def written(self):
        os.close(3)
        data = b""
        while True:
            part = os.read(self.result, 65536)
            if not part:
                return data
            data += part

    def __exit__(self, *_):
        for descriptor, original in self.saved.items():
            if original is None:
                os.close(descriptor)
                continue
            os.dup2(original, descriptor)
            os.close(original)
        os.close(self.result)
        return False


class ControllerChannel(unittest.TestCase):
    def test_message_is_canonical_and_newline_framed(self):
        with Channel() as channel:
            controller_channel.emit({"phase": "loaded", "b": 1, "a": 2})
            written = channel.written()
        self.assertTrue(written.endswith(b"\n"))
        self.assertEqual(written.count(b"\n"), 1)
        # Canonical form is sorted, compact and ASCII, so the reader on the
        # other side can compare bytes rather than parsed values.
        self.assertEqual(written, b'{"a":2,"b":1,"phase":"loaded"}\n')
        self.assertEqual(json.loads(written), {"a": 2, "b": 1, "phase": "loaded"})

    def test_non_ascii_is_escaped_rather_than_emitted_raw(self):
        with Channel() as channel:
            controller_channel.emit({"phase": "loaded", "name": "café"})
            written = channel.written()
        self.assertEqual(written, b'{"name":"caf\\u00e9","phase":"loaded"}\n')

    def test_oversized_message_refuses_before_any_write(self):
        with Channel() as channel:
            with self.assertRaises(ValueError):
                controller_channel.emit({"phase": "loaded", "pad": "x" * 65536})
            self.assertEqual(channel.written(), b"")

    def test_acknowledgement_accepts_the_nonce_written_in_the_record(self):
        ack = b"proceed 0123456789abcdef\n"
        # Each exchange reads one line. Another line is left for its own
        # exchange and will have to identify that exchange's record.
        for accepted in (ack, ack + b"proceed fedcba9876543210\n"):
            with self.subTest(response=accepted):
                record = {"phase": "loaded"}
                with patch.object(controller_channel.os, "urandom", return_value=bytes.fromhex("0123456789abcdef")):
                    with Channel(response=accepted) as channel:
                        controller_channel.emit(record, acknowledge=True)
                        written = channel.written()
                self.assertEqual(json.loads(written), {"ack": "0123456789abcdef", "phase": "loaded"})
                self.assertEqual(record, {"phase": "loaded"})

    def test_emit_refuses_an_acknowledgement_for_another_record(self):
        for refused in (b"proceed fedcba9876543210\n", b"proceed\n", b"",
                        b"proceed 0123456789abcdefxx\n", b"proceed 0123456789abcdef"):
            with self.subTest(response=refused):
                with patch.object(controller_channel.os, "urandom", return_value=bytes.fromhex("0123456789abcdef")):
                    with Channel(response=refused):
                        with self.assertRaisesRegex(ValueError, "^authorization$"):
                            controller_channel.emit({"phase": "loaded"}, acknowledge=True)

    def test_unacknowledged_message_never_reads_authorization(self):
        with Channel(response=b"stop\n") as channel:
            controller_channel.emit({"phase": "completed"})
            self.assertEqual(channel.written(), b'{"phase":"completed"}\n')


if __name__ == "__main__":
    unittest.main()
