"""Regression checks for native product lifecycle verification."""
import json
import pathlib
import sys
import tempfile
import unittest

import update_product_smoke as smoke
from update_product_smoke import process_ids


class DatabaseEnvironmentTests(unittest.TestCase):
    def test_restarted_desktop_uses_current_port_without_changing_parent_environment(self):
        with tempfile.TemporaryDirectory() as directory:
            data = pathlib.Path(directory)
            state = data / 'portable-postgres' / 'cluster.json'
            state.parent.mkdir()
            parent = {'ARTEX_PG_DSN': 'original'}
            for port in (15432, 25432):
                state.write_text(json.dumps({'port': port, 'password': 'test password'}), encoding='utf-8')
                result = smoke.database_environment(parent, data, desktop=True)
                self.assertIn(f'@127.0.0.1:{port}/artex?', result['ARTEX_PG_DSN'])
                self.assertIn('test%20password', result['ARTEX_PG_DSN'])
            self.assertEqual(parent['ARTEX_PG_DSN'], 'original')


@unittest.skipUnless(sys.platform == 'win32', 'Requires native Windows process enumeration')
class ProcessEnumerationTests(unittest.TestCase):
    def test_no_matching_product_is_an_empty_result_not_a_command_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            self.assertEqual(process_ids(pathlib.Path(directory) / 'artex.exe'), [])


if __name__ == '__main__':
    unittest.main()
