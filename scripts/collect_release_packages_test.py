"""Release aggregation contracts; fixtures never contain executable products."""

import hashlib
import importlib.util
import json
import pathlib
import tempfile
import unittest


class ReleasePackageTests(unittest.TestCase):
    def setUp(self):
        script = pathlib.Path(__file__).with_name("collect_release_packages.py")
        self.assertTrue(script.is_file(), "Cross-platform release verification is not implemented")
        spec = importlib.util.spec_from_file_location("collect_release_packages", script)
        self.release = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.release)
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        self.source = self.root / "artifacts"
        self.destination = self.root / "dist"
        self.version = "v0.5.1"
        self.revision = "a" * 40
        self.packages = []
        for system in ("windows", "darwin", "linux"):
            for arch in ("amd64", "arm64"):
                directory = self.source / f"{system}-{arch}-packages"
                directory.mkdir(parents=True)
                sums = []
                for delivery in ("desktop", "web"):
                    extension = ".zip" if system == "windows" or (system == "darwin" and delivery == "desktop") else ".AppImage" if delivery == "desktop" else ".tar.gz"
                    package = f"artex-{self.version}-{delivery}-{system}-{arch}{extension}"
                    path = directory / package
                    path.write_bytes(package.encode())
                    digest = hashlib.sha256(path.read_bytes()).hexdigest()
                    receipt = {"package": package, "sha256": digest, "source_revision": self.revision, "system": system, "architecture": arch, "delivery": delivery, "build_host": {"system": system, "architecture": arch}, "cross_compiled": False}
                    path.with_name(path.name.removesuffix(extension) + ".build.json").write_text(json.dumps(receipt), encoding="utf-8")
                    sums.append(f"{digest}  {package}\n")
                    self.packages.append(path)
                (directory / "SHA256SUMS").write_text("".join(sums), encoding="utf-8")

    def collect(self):
        return self.release.collect(self.source, self.destination, self.version, self.revision)

    def test_collects_twelve_verified_native_packages_with_one_manifest(self):
        self.collect()
        manifest = (self.destination / "SHA256SUMS").read_text(encoding="utf-8").splitlines()
        self.assertEqual(len(manifest), 12)
        self.assertEqual(len(list(self.destination.iterdir())), 13)
        for package in self.packages:
            self.assertEqual((self.destination / package.name).read_bytes(), package.read_bytes())
            self.assertIn(f"{hashlib.sha256(package.read_bytes()).hexdigest()}  {package.name}", manifest)

    def test_rejects_missing_package_without_partial_output(self):
        self.packages[0].unlink()
        with self.assertRaises(ValueError):
            self.collect()
        self.assertFalse(self.destination.exists())

    def test_rejects_tampered_package_without_partial_output(self):
        self.packages[0].write_bytes(b"tampered")
        with self.assertRaises(ValueError):
            self.collect()
        self.assertFalse(self.destination.exists())

    def test_rejects_changed_manifest_even_with_valid_receipt(self):
        manifest = self.packages[0].parent / "SHA256SUMS"
        manifest.write_text(manifest.read_text(encoding="utf-8").replace(hashlib.sha256(self.packages[0].read_bytes()).hexdigest(), "0" * 64), encoding="utf-8")
        with self.assertRaises(ValueError):
            self.collect()

    def test_rejects_receipts_from_wrong_source_or_non_native_build(self):
        receipt_path = next(self.source.rglob("*.build.json"))
        original = json.loads(receipt_path.read_text(encoding="utf-8"))
        for changes in (
            {"source_revision": "b" * 40},
            {"cross_compiled": True},
            {"build_host": {"system": "linux", "architecture": "386"}},
            {"architecture": "386"},
            {"sha256": "0" * 64},
            {"package": "../other.zip"},
        ):
            with self.subTest(changes=changes):
                receipt_path.write_text(json.dumps(original | changes), encoding="utf-8")
                with self.assertRaises(ValueError):
                    self.collect()
                self.assertFalse(self.destination.exists())
        receipt_path.write_text(json.dumps(original), encoding="utf-8")

    def test_rejects_missing_receipt(self):
        next(self.source.rglob("*.build.json")).unlink()
        with self.assertRaises(ValueError):
            self.collect()

    def test_rejects_unexpected_package(self):
        (self.packages[0].parent / "unverified.zip").write_bytes(b"not verified")
        with self.assertRaises(ValueError):
            self.collect()

    def test_refuses_existing_destination(self):
        self.destination.mkdir()
        sentinel = self.destination / "user-file"
        sentinel.write_bytes(b"retain")
        with self.assertRaises(ValueError):
            self.collect()
        self.assertEqual(sentinel.read_bytes(), b"retain")


if __name__ == "__main__":
    unittest.main(verbosity=2)
