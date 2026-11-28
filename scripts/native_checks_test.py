"""Verify native diagnostic selection without compiling or starting a database."""
import contextlib
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location('native_checks', Path(__file__).with_name('native_checks.py'))
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class NativeChecksTests(unittest.TestCase):
    def commands(self, arguments):
        environment = {'ARTEX_PG_DSN': 'isolated-test-database'}

        @contextlib.contextmanager
        def database():
            yield environment

        with patch.object(MODULE, 'database', database), patch.object(MODULE, 'run') as run:
            MODULE.main(arguments)
            return run.call_args_list, environment

    def test_diagnostics_always_receive_isolated_database(self):
        commands, environment = self.commands(['--diagnostics'])
        self.assertEqual(len(commands), 3)
        for command in commands:
            self.assertIs(command.kwargs['env'], environment)
            self.assertEqual(command.args[:4], ('go', 'test', '-p', '1'))
            self.assertNotIn('./...', command.args)
        self.assertIn('TestCaptureTaskImportRejectsInvalidSourceBeforeWritingTraffic', commands[0].args)
        self.assertIn('TestPortableDatabaseUnicodeInstallation|TestPortableStartFailureReconcilesLaunchedServer', commands[1].args)
        self.assertIn('./server', commands[2].args)
        self.assertIn('TestChatUnavailableReasonDistinguishesStates|TestResolveChatAgentHonoursConversationProfile|TestCoreTaskLifecyclePG', commands[2].args)

    def test_default_still_runs_full_regressions_desktop_and_vet(self):
        commands, environment = self.commands([])
        self.assertEqual(len(commands), 5)
        self.assertIn('./...', commands[0].args)
        self.assertEqual(commands[1].args[4:6], ('-tags', 'desktop'))
        self.assertEqual(commands[2].args, ('go', 'vet', './...'))
        self.assertEqual(commands[3].args[:4], ('go', 'vet', '-tags', 'desktop'))
        self.assertIn('scripts/platform_build_test.py', commands[4].args)
        for command in commands[:4]:
            self.assertIs(command.kwargs['env'], environment)


if __name__ == '__main__':
    unittest.main(verbosity=2)
