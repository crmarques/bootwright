"""Hold the collection's adapter dispatch to the Go record decoder's admission."""

import json
from pathlib import Path
import sys
import unittest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol as protocol
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

PARITY = ROOT / "internal/adapterprotocol/testdata/decoder_parity.json"
VECTORS = ROOT / "ansible/collections/ansible_collections/bootwright/core/tests/unit/goldens/canonical_json_records.json"


# No spec rule owns the adapter wire format yet, so none is named.
class DecoderParity(unittest.TestCase):
    def cases(self, kind):
        found = json.loads(PARITY.read_text())[kind]
        self.assertTrue(found)
        return found

    def test_warnings_kept_are_the_ones_the_decoder_admits(self):
        for case in self.cases("warning"):
            with self.subTest(case["name"]):
                entry = json.loads(case["json"])
                kept = protocol.warning(entry)
                self.assertEqual(kept is not None, case["accepted"])
                if kept is not None:
                    self.assertEqual(kept, entry)

    def test_progress_kept_is_the_one_the_decoder_admits(self):
        for case in self.cases("progress"):
            with self.subTest(case["name"]):
                value = json.loads(case["json"])
                kept = protocol.progress_of(value)
                self.assertEqual(kept is not None, case["accepted"])
                if kept is not None:
                    self.assertEqual(kept, value)

    def test_a_message_the_decoder_would_refuse_is_clipped_to_one_it_admits(self):
        entry = {"code": "ceph.unready", "message": "caf\u00e9\nnext " + "x" * 2000}
        kept = protocol.warning(entry)
        self.assertEqual(len(kept["message"]), protocol.MAX_WARNING_MESSAGE)
        self.assertTrue(kept["message"].endswith(protocol.TRUNCATED))
        self.assertTrue(all(" " <= character <= "~" for character in kept["message"]))

    def test_the_canonical_encoder_writes_the_bytes_the_decoder_goldens_hold(self):
        vectors = json.loads(VECTORS.read_text())
        self.assertTrue(vectors)
        for vector in vectors:
            with self.subTest(vector["line"]):
                self.assertEqual(canonical(json.loads(vector["line"])).decode("ascii"), vector["line"])


if __name__ == "__main__":
    unittest.main()
