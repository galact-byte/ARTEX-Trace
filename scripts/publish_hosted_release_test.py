"""托管发行门禁契约；仅使用虚构回执，不读取或发布真实 Release。"""

import copy
import hashlib
import unittest

import collect_release_packages as release_tools


class HostedReleaseTests(unittest.TestCase):
    def setUp(self):
        self.tag = "v0.5.1"
        self.revision = "a" * 40
        self.notes = "# v0.5.1\n\n发行说明。\n"
        self.run = {"status": "completed", "conclusion": "success", "event": "push", "head_sha": self.revision,
                    "head_branch": self.tag, "path": ".github/workflows/release.yml", "repository": {"full_name": "galact-byte/ARTEX-Trace"}}
        steps = {
            "dependencies": ["Restore and audit locked dependencies", "Verify frontend types and browser harvesting on minimum Node version"],
            "release": ["Verify all native packages against tag source and manifests", "Create verified draft without replacing an existing release"],
            "platforms / contracts": ["Packaging and lifecycle script contracts", "Blank native window detection contracts"],
            "platforms / frontend": ["Test and export shared frontend"],
            "platforms / update-ui": ["Render update states using installed Chromium and simulated API"],
        }
        self.packages = {}
        self.receipts = {}
        self.sums = []
        for system in ("windows", "darwin", "linux"):
            for arch in ("amd64", "arm64"):
                name = f"platforms / {system}-{arch} desktop + web"
                steps[name] = ["Verify embedded frontend source", "Native regressions and real database lifecycle", "Package desktop client and Web server", "Upload verified desktop and Web packages"]
                if system != "linux":
                    steps[name].append("Exercise unmodified packaged binaries")
                else:
                    steps[f"platforms / linux-{arch} clean installation"] = ["Verify package checksums and checker source identity", "Prepare a separate runtime-only Ubuntu environment", "Install real packages and verify the complete lifecycle as an ordinary user"]
                for delivery in ("desktop", "web"):
                    extension = ".zip" if system == "windows" or (system == "darwin" and delivery == "desktop") else ".deb" if delivery == "desktop" else ".tar.gz"
                    stem = f"artex-v0.5.1-{delivery}-{system}-{arch}"
                    package = stem + extension
                    digest = hashlib.sha256(package.encode()).hexdigest()
                    self.packages[package] = digest
                    self.sums.append(f"{digest}  {package}\n")
                    self.receipts[stem + ".build.json"] = {
                        "package": package, "source_revision": self.revision, "system": system, "architecture": arch,
                        "delivery": delivery, "sha256": digest, "cross_compiled": False,
                        "build_host": {"system": system, "architecture": arch},
                        "go_build_info": f"build GOOS={system}\nbuild GOARCH={arch}\nbuild vcs.revision={self.revision}\nbuild vcs.modified=false\n",
                    }
        self.jobs = [{"name": name, "conclusion": "success", "steps": [{"name": step, "conclusion": "success"} for step in names]} for name, names in steps.items()]
        self.manifest = "".join(self.sums).encode()
        self.draft = {"id": 123, "draft": True, "prerelease": False, "tag_name": self.tag, "body": self.notes, "assets": [
            {"id": i, "name": name, "state": "uploaded", "size": 100, "digest": "sha256:" + digest}
            for i, (name, digest) in enumerate(self.packages.items(), 1)
        ]}
        self.draft["assets"].append({"id": 13, "name": "SHA256SUMS", "state": "uploaded", "size": len(self.manifest), "digest": "sha256:" + hashlib.sha256(self.manifest).hexdigest()})

    def verify(self):
        verify = getattr(release_tools, "verify_hosted_release", None)
        self.assertTrue(callable(verify), "Hosted release verification is not implemented; existing Windows-only publisher cannot verify this draft")
        return verify(self.tag, self.revision, self.run, self.jobs, self.draft, self.notes, self.manifest, self.receipts)

    def test_accepts_exact_twelve_native_packages_and_deb_without_downloading_products(self):
        verified = self.verify()
        self.assertEqual(len(verified), 13)
        self.assertIn("artex-v0.5.1-desktop-linux-arm64.deb", verified)
        self.assertEqual(verified["artex-v0.5.1-desktop-linux-amd64.deb"]["sha256"], self.packages["artex-v0.5.1-desktop-linux-amd64.deb"])

    def test_rejects_development_partial_wrong_repository_or_workflow_runs(self):
        for changes in ({"head_sha": "b" * 40}, {"head_branch": "main"}, {"status": "in_progress"}, {"conclusion": "failure"},
                        {"event": "workflow_dispatch"}, {"path": ".github/workflows/build-platforms.yml"}, {"repository": {"full_name": "other/repository"}}):
            with self.subTest(changes=changes):
                original, self.run = self.run, self.run | changes
                with self.assertRaises(ValueError):
                    self.verify()
                self.run = original

    def test_rejects_missing_duplicate_failed_or_skipped_required_jobs(self):
        original = copy.deepcopy(self.jobs)
        for name in [job["name"] for job in original]:
            for conclusion in ("failure", "skipped", "cancelled"):
                with self.subTest(name=name, conclusion=conclusion):
                    self.jobs = copy.deepcopy(original)
                    next(job for job in self.jobs if job["name"] == name)["conclusion"] = conclusion
                    with self.assertRaises(ValueError):
                        self.verify()
            self.jobs = [job for job in copy.deepcopy(original) if job["name"] != name]
            with self.assertRaises(ValueError):
                self.verify()
        self.jobs = original + [copy.deepcopy(original[0])]
        with self.assertRaises(ValueError):
            self.verify()

    def test_rejects_skipped_or_missing_native_and_ui_checks_even_when_job_is_green(self):
        original = copy.deepcopy(self.jobs)
        for index, job in enumerate(original):
            for step_index in range(len(job["steps"])):
                for skipped in (True, False):
                    with self.subTest(job=job["name"], step=step_index, skipped=skipped):
                        self.jobs = copy.deepcopy(original)
                        if skipped:
                            self.jobs[index]["steps"][step_index]["conclusion"] = "skipped"
                        else:
                            self.jobs[index]["steps"].pop(step_index)
                        with self.assertRaises(ValueError):
                            self.verify()

    def test_rejects_changed_public_prerelease_or_mismatched_notes(self):
        original = copy.deepcopy(self.draft)
        for changes in ({"draft": False}, {"prerelease": True}, {"tag_name": "v0.5.0"}, {"body": "different notes"}):
            with self.subTest(changes=changes):
                self.draft = copy.deepcopy(original) | changes
                with self.assertRaises(ValueError):
                    self.verify()

    def test_rejects_missing_extra_duplicate_incomplete_or_tampered_assets(self):
        original = copy.deepcopy(self.draft["assets"])
        mutations = [original[:-1], original + [copy.deepcopy(original[0])], original + [{"name": "unexpected.zip"}]]
        for changes in ({"state": "new"}, {"size": 0}, {"digest": "sha256:" + "0" * 64}, {"digest": None}):
            assets = copy.deepcopy(original)
            assets[0].update(changes)
            mutations.append(assets)
        for assets in mutations:
            with self.subTest(assets=assets[0]):
                self.draft["assets"] = assets
                with self.assertRaises(ValueError):
                    self.verify()

    def test_rejects_duplicate_traversal_extra_and_malformed_checksum_entries(self):
        original = self.manifest
        for manifest in (original + self.sums[0].encode(), original.replace(b"desktop-windows", b"../desktop-windows", 1), original + b"bad line\n", b"", original + ("0" * 64 + "  unexpected.zip\n").encode()):
            with self.subTest(manifest=manifest[:60]):
                self.manifest = manifest
                with self.assertRaises(ValueError):
                    self.verify()

    def test_rejects_wrong_receipt_source_hash_identity_and_cross_build(self):
        name = "artex-v0.5.1-desktop-linux-arm64.build.json"
        original = copy.deepcopy(self.receipts[name])
        for changes in ({"source_revision": "b" * 40}, {"sha256": "0" * 64}, {"architecture": "amd64"}, {"delivery": "web"},
                        {"package": "artex-v0.5.1-desktop-linux-arm64.AppImage"}, {"cross_compiled": True},
                        {"build_host": {"system": "linux", "architecture": "amd64"}}, {"go_build_info": "build GOOS=linux GOARCH=arm64"},
                        {"go_build_info": original["go_build_info"].replace("vcs.modified=false", "vcs.modified=true")}):
            with self.subTest(changes=changes):
                self.receipts[name] = original | changes
                with self.assertRaises(ValueError):
                    self.verify()

    def test_rejects_missing_or_extra_receipts(self):
        original = copy.deepcopy(self.receipts)
        self.receipts.pop(next(iter(self.receipts)))
        with self.assertRaises(ValueError):
            self.verify()
        self.receipts = original | {"unexpected.build.json": {}}
        with self.assertRaises(ValueError):
            self.verify()

    def test_normalizes_windows_line_endings_in_notes(self):
        self.draft["body"] = self.notes.replace("\n", "\r\n")
        self.assertEqual(len(self.verify()), 13)


if __name__ == "__main__":
    unittest.main(verbosity=2)
