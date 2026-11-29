"""Native Windows regression for the product verifier's process cleanup."""
import pathlib
import sys
import tempfile
import unittest

from update_product_smoke import process_ids


@unittest.skipUnless(sys.platform == 'win32', 'Requires native Windows process enumeration')
class ProcessEnumerationTests(unittest.TestCase):
    def test_no_matching_product_is_an_empty_result_not_a_command_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            self.assertEqual(process_ids(pathlib.Path(directory) / 'artex.exe'), [])


if __name__ == '__main__':
    unittest.main()
