"""执行真实工作流的发布命令，仅隔离 GitHub 写操作。"""

import os
import pathlib
import re
import subprocess
import tempfile
import textwrap
import unittest


class FrontendReleaseCoverageTests(unittest.TestCase):
    def test_release_runs_every_frontend_library_test(self):
        root = pathlib.Path(__file__).resolve().parents[1]
        workflow = (root / ".github/workflows/build-platforms.yml").read_text(encoding="utf-8")
        command = next(line for line in workflow.splitlines() if "node --test" in line)
        patterns = command.split("node --test", 1)[1].rstrip(")").split()
        covered = {path.resolve() for pattern in patterns for path in (root / "web").glob(pattern)}
        tests = {path.resolve() for path in (root / "web/src/lib").rglob("*.test.mjs")}
        self.assertTrue(tests, "Expected frontend regression tests")
        self.assertEqual(tests - covered, set(), "Release omits frontend regression tests")


class ReleaseNotesTests(unittest.TestCase):
    def test_latest_release_notes_do_not_repeat_page_title(self):
        releases = pathlib.Path(__file__).resolve().parents[1] / "releases"
        latest = max(releases.glob("v[0-9]*.md"), key=lambda p: tuple(map(int, re.findall(r"\d+", p.stem))))
        self.assertNotRegex(latest.read_text(encoding="utf-8"), r"(?m)^#\s+ARTEX Trace\b",
                            "GitHub already renders the release title above the body")


class AutomaticUpdateReleaseGateTests(unittest.TestCase):
    def test_publication_requires_native_packages_and_product_update_regression(self):
        root = pathlib.Path(__file__).resolve().parents[1]
        release = (root / ".github/workflows/release.yml").read_text(encoding="utf-8")
        reusable = (root / ".github/workflows/automatic-update-check.yml").read_text(encoding="utf-8")
        self.assertIn("  workflow_call:", reusable)
        self.assertRegex(release, r"(?s)  automatic_updates:\n.*?uses: ./\.github/workflows/automatic-update-check.yml\n    with:\n      phase: full")
        publication = release.split("\n  release:\n", 1)[1]
        self.assertIn("needs: [platforms, automatic_updates]", publication)


@unittest.skipIf(os.name == "nt", "Release workflow uses the Ubuntu Bash runner")
class ReleaseWorkflowTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        workflow = pathlib.Path(__file__).resolve().parents[1] / ".github/workflows/release.yml"
        blocks = re.findall(r"^        run: \|\n((?:          .*\n|[ \t]*\n)+)", workflow.read_text(encoding="utf-8"), re.MULTILINE)
        commands = [textwrap.dedent(block) for block in blocks if "gh release create " in block]
        self.assertEqual(len(commands), 1, "Expected one release creation command")
        self.script = commands[0]
        (self.root / "dist").mkdir()
        (self.root / "dist/SHA256SUMS").write_text("fixture\n", encoding="utf-8")
        (self.root / "dist/artex-fixture.zip").write_bytes(b"not an executable product")
        (self.root / "releases").mkdir()
        (self.root / "releases/v0.5.2.md").write_text("## 修复\n\n发行说明。\n", encoding="utf-8")
        binary = self.root / "bin"
        binary.mkdir()
        gh = binary / "gh"
        gh.write_text('#!/bin/sh\nprintf "%s\\n" "$@" >> "$CALL_LOG"\nexit "${GH_EXIT:-0}"\n', encoding="utf-8")
        gh.chmod(0o755)
        self.log = self.root / "calls.txt"
        self.env = os.environ | {"PATH": str(binary) + os.pathsep + os.environ["PATH"], "RELEASE_VERSION": "v0.5.2", "CALL_LOG": str(self.log)}

    def run_release(self):
        return subprocess.run(["bash", "-e", "-c", self.script], cwd=self.root, env=self.env, capture_output=True, text=True)

    def test_default_publishes_formal_release_with_verified_tag_and_maintained_notes(self):
        result = self.run_release()
        self.assertEqual(result.returncode, 0, result.stderr)
        arguments = self.log.read_text(encoding="utf-8").splitlines()
        self.assertEqual(arguments[:3], ["release", "create", "v0.5.2"])
        self.assertIn("--verify-tag", arguments)
        self.assertNotIn("--draft", arguments, "Successful verified release must not stop as a draft")
        self.assertNotIn("--prerelease", arguments)
        self.assertNotIn("--clobber", arguments)
        self.assertIn("dist/SHA256SUMS", arguments)
        self.assertIn("dist/artex-fixture.zip", arguments)
        self.assertEqual(arguments[arguments.index("--notes-file") + 1], "releases/v0.5.2.md")

    def test_github_failure_propagates_without_retry_or_replacing_existing_assets(self):
        self.env["GH_EXIT"] = "17"
        result = self.run_release()
        self.assertEqual(result.returncode, 17)
        arguments = self.log.read_text(encoding="utf-8").splitlines()
        self.assertEqual(arguments.count("create"), 1)
        self.assertNotIn("delete", arguments)
        self.assertNotIn("--clobber", arguments)


if __name__ == "__main__":
    unittest.main(verbosity=2)
