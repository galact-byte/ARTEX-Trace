"""发布入口集成检查：真实临时 Git 仓库，替换仅有的 GitHub 外部边界。"""

import importlib
import json
import pathlib
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import publish_hosted_release_test as fixtures


class HostedPublisherCliTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        self.repo = self.root / "repo"
        self.repo.mkdir()
        self.git("init", "-b", "main")
        self.git("config", "user.email", "fixture@example.invalid")
        self.git("config", "user.name", "Release Fixture")
        fixture = fixtures.HostedReleaseTests()
        fixture.setUp()
        self.fixture = fixture
        (self.repo / "releases").mkdir()
        (self.repo / "releases/v0.5.1.md").write_text(fixture.notes, encoding="utf-8")
        self.git("add", ".")
        self.git("commit", "-m", "fixture")
        self.revision = self.git("rev-parse", "HEAD").strip()
        self.git("tag", "-a", "v0.5.1", "-m", "fixture")
        fixture.run["head_sha"] = self.revision
        for receipt in fixture.receipts.values():
            receipt["go_build_info"] = receipt["go_build_info"].replace(fixture.revision, self.revision)
            receipt["source_revision"] = self.revision
        self.calls = []
        self.artifacts = [{"name": "release-verification-evidence", "size_in_bytes": 8192, "expired": False}]
        self.unexpected_evidence = False
        self.tamper_after_publish = False
        self.mutate_notes_during_download = False
        self.evidence = self.root / "evidence"
        self.arguments = ["--tag", "v0.5.1", "--run-id", "1234", "--repo", str(self.repo), "--evidence", str(self.evidence)]

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.repo, text=True, stderr=subprocess.DEVNULL)

    def github(self, args):
        self.calls.append(args)
        f = self.fixture
        prefix = "repos/galact-byte/ARTEX-Trace/"
        if args[0] == "api":
            endpoint = args[1].removeprefix(prefix)
            if endpoint == "git/ref/tags/v0.5.1":
                return json.dumps({"object": {"type": "tag", "sha": self.git("rev-parse", "v0.5.1").strip()}})
            if endpoint.startswith("git/tags/"):
                return json.dumps({"tag": "v0.5.1", "object": {"type": "commit", "sha": self.revision}})
            if endpoint == "actions/runs/1234":
                return json.dumps(f.run)
            if endpoint.startswith("actions/runs/1234/jobs?"):
                return json.dumps([{"jobs": f.jobs}])
            if endpoint == "releases/tags/v0.5.1":
                return json.dumps(f.draft)
            if endpoint.startswith("releases/123/assets?"):
                return json.dumps([f.draft["assets"]])
            if endpoint.startswith("actions/runs/1234/artifacts?"):
                return json.dumps([{"artifacts": self.artifacts}])
            if endpoint == "releases/latest":
                return json.dumps({"id": 123})
        if args[:2] == ["run", "download"]:
            directory = pathlib.Path(args[args.index("--dir") + 1])
            directory.mkdir(parents=True, exist_ok=True)
            (directory / "SHA256SUMS").write_bytes(f.manifest)
            if self.mutate_notes_during_download:
                (self.repo / "releases/v0.5.1.md").write_text("Changed notes", encoding="utf-8")
                self.git("add", ".")
                self.git("commit", "-m", "updated notes")
            if self.unexpected_evidence:
                (directory / "unexpected.zip").write_bytes(b"not a receipt")
            for name, receipt in f.receipts.items():
                (directory / name).write_text(json.dumps(receipt), encoding="utf-8")
            return ""
        if args[:2] == ["release", "edit"]:
            f.draft["draft"] = False
            if self.tamper_after_publish:
                f.draft["assets"][0]["digest"] = "sha256:" + "0" * 64
            return ""
        raise AssertionError(f"Unexpected external operation: {args}")

    def run_cli(self, extra=()):
        path = pathlib.Path(__file__).with_name("publish_hosted_release.py")
        self.assertTrue(path.is_file(), "Hosted publisher CLI has not been implemented")
        module = importlib.import_module("publish_hosted_release")
        with patch.object(module, "github", side_effect=self.github):
            return module.main(self.arguments + list(extra))

    def test_default_and_explicit_preflight_cannot_publish_or_download_products(self):
        for extra in ((), ("--preflight",)):
            self.run_cli(extra)
        self.assertTrue(self.fixture.draft["draft"])
        self.assertFalse(any(call[0] == "release" for call in self.calls))
        downloads = [call for call in self.calls if call[:2] == ["run", "download"]]
        self.assertEqual(len(downloads), 2)
        self.assertTrue(all(call[call.index("--name") + 1] == "release-verification-evidence" for call in downloads))
        report = json.loads((self.evidence / "ci-release-preflight.json").read_text(encoding="utf-8"))
        self.assertEqual(report["source_commit"], self.revision)
        self.assertEqual(len(report["assets"]), 13)
        self.assertEqual(report["status"], "ci-draft-verified")
        self.assertEqual((self.evidence / "CI-SHA256SUMS").read_bytes(), self.fixture.manifest)
        self.assertEqual(report["jobs"], self.fixture.jobs)

    def test_explicit_publish_rechecks_assets_and_records_readback(self):
        self.run_cli(("--publish",))
        self.assertFalse(self.fixture.draft["draft"])
        self.assertEqual(len([call for call in self.calls if call[:2] == ["release", "edit"]]), 1)
        report = json.loads((self.evidence / "release-published-verification.json").read_text(encoding="utf-8"))
        self.assertEqual(report["status"], "published-and-verified")
        self.assertEqual(len(report["assets"]), 13)

    def test_dirty_or_non_main_workspace_stops_before_network(self):
        (self.repo / "user-data").write_text("retain", encoding="utf-8")
        with self.assertRaises(ValueError):
            self.run_cli()
        self.assertFalse(self.calls)
        (self.repo / "user-data").unlink()
        self.git("checkout", "-b", "other")
        with self.assertRaises(ValueError):
            self.run_cli()
        self.assertFalse(self.calls)

    def test_rejects_non_notes_changes_since_tag(self):
        (self.repo / "changed-source").write_text("changed", encoding="utf-8")
        self.git("add", ".")
        self.git("commit", "-m", "changed source")
        with self.assertRaises(ValueError):
            self.run_cli()
        self.assertFalse(self.calls)

    def test_expired_duplicate_or_oversized_evidence_is_rejected_before_download(self):
        original = self.artifacts[0]
        for artifacts in ([], [original, original], [original | {"expired": True}], [original | {"size_in_bytes": 2097153}]):
            self.artifacts = artifacts
            with self.assertRaises(ValueError):
                self.run_cli(("--publish",))
        self.assertFalse(any(call[:2] == ["run", "download"] or call[0] == "release" for call in self.calls))

    def test_unexpected_evidence_is_rejected_without_publishing(self):
        self.unexpected_evidence = True
        with self.assertRaises(ValueError):
            self.run_cli(("--publish",))
        self.assertFalse(any(call[0] == "release" for call in self.calls))

    def test_notes_commit_race_stops_before_publication(self):
        self.mutate_notes_during_download = True
        with self.assertRaises(ValueError):
            self.run_cli(("--publish",))
        self.assertFalse(any(call[0] == "release" for call in self.calls))

    def test_failed_publication_readback_never_reports_success_or_retries_write(self):
        self.tamper_after_publish = True
        with self.assertRaises(ValueError):
            self.run_cli(("--publish",))
        self.assertEqual(len([call for call in self.calls if call[:2] == ["release", "edit"]]), 1)
        self.assertFalse((self.evidence / "release-published-verification.json").exists())
        self.assertTrue((self.evidence / "publication-attempt.json").is_file())

    def test_ci_or_asset_rejection_never_reaches_publish(self):
        self.fixture.run["conclusion"] = "failure"
        with self.assertRaises(ValueError):
            self.run_cli(("--publish",))
        self.assertFalse(any(call[0] == "release" for call in self.calls))
        self.fixture.run["conclusion"] = "success"
        self.fixture.draft["assets"][0]["digest"] = "sha256:" + "0" * 64
        with self.assertRaises(ValueError):
            self.run_cli(("--publish",))
        self.assertFalse(any(call[0] == "release" for call in self.calls))


if __name__ == "__main__":
    unittest.main(verbosity=2)
