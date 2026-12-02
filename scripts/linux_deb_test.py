"""Validate the actual Debian archive, without substituting a product executable."""

import pathlib
import subprocess
import sys
import tempfile
import unittest


@unittest.skipUnless(sys.platform == "linux", "Debian archives require native Linux tools and POSIX symlinks")
class LinuxDebTests(unittest.TestCase):
    def setUp(self):
        import linux_deb
        self.deb = linux_deb
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        self.stage = self.root / "stage"
        self.stage.mkdir()
        for name in ("artex", "pgsql/bin/postgres", "skills/README.txt", ".env.example", "licenses/NOTICE.txt"):
            path = self.stage / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"packaging fixture, not a runnable product\n")
            path.chmod(0o755 if name in ("artex", "pgsql/bin/postgres") else 0o644)
        self.output = self.root / "artex.deb"

    def build(self, version="v0.5.1", arch="amd64"):
        self.deb.build_deb(self.stage, self.output, version, arch)
        payload, control = self.root / "payload", self.root / "control"
        subprocess.run(["dpkg-deb", "-x", str(self.output), str(payload)], check=True)
        subprocess.run(["dpkg-deb", "-e", str(self.output), str(control)], check=True)
        return payload, control

    def test_archive_declares_native_architecture_runtime_dependencies_and_fixed_resources(self):
        payload, _ = self.build(arch="arm64")
        fields = subprocess.check_output(["dpkg-deb", "-f", str(self.output)], text=True)
        for expected in ("Package: artex-trace", "Version: 0.5.1", "Architecture: arm64", "libgtk-4-1", "libwebkitgtk-6.0-4", "apparmor"):
            self.assertIn(expected, fields)
        self.assertEqual((payload / "opt/artex-trace/artex").read_bytes(), (self.stage / "artex").read_bytes())
        self.assertEqual((payload / "opt/artex-trace/artex").stat().st_mode & 0o777, 0o755)
        self.assertTrue((payload / "opt/artex-trace/pgsql/bin/postgres").is_file())
        self.assertTrue((payload / "opt/artex-trace/skills/README.txt").is_file())
        self.assertFalse((payload / "home").exists())
        self.assertFalse((payload / "root").exists())
        desktop = (payload / "usr/share/applications/artex-trace.desktop").read_text(encoding="utf-8")
        self.assertIn("Exec=/opt/artex-trace/artex\n", desktop)
        self.assertIn("Terminal=false", desktop)
        self.assertNotIn("sudo", desktop)

    def test_exact_profile_and_maintainer_lifecycle_preserve_global_protection(self):
        payload, control = self.build()
        policy = (payload / "etc/apparmor.d/artex-trace").read_text(encoding="utf-8")
        self.assertIn("profile artex-trace /opt/artex-trace/artex flags=(default_allow)", policy)
        self.assertIn("userns,", policy)
        self.assertNotIn("/**", policy)
        self.assertNotIn("unconfined", policy)
        self.assertEqual((control / "conffiles").read_text(encoding="utf-8").strip(), "/etc/apparmor.d/artex-trace")
        for name in ("preinst", "postinst", "postrm"):
            hook = control / name
            self.assertEqual(hook.stat().st_mode & 0o777, 0o755)
            subprocess.run(["sh", "-n", str(hook)], check=True)
            text = hook.read_text(encoding="utf-8")
            for forbidden in ("sysctl -w", "--no-sandbox", "DISABLE_SANDBOX", "rm -rf", "/home/", "systemctl stop apparmor"):
                self.assertNotIn(forbidden, text)
        self.assertIn("/usr/sbin/apparmor_parser -r", (control / "postinst").read_text())
        self.assertIn("/usr/sbin/apparmor_parser -R", (control / "postrm").read_text())
        self.assertIn("24.04", (control / "preinst").read_text())

    def test_preserves_internal_relative_runtime_library_links(self):
        link = self.stage / "pgsql/bin/pg_ctl"
        link.symlink_to("postgres")
        payload, _ = self.build()
        installed = payload / "opt/artex-trace/pgsql/bin/pg_ctl"
        self.assertTrue(installed.is_symlink())
        self.assertEqual(installed.readlink(), pathlib.Path("postgres"))
        self.assertEqual(installed.read_bytes(), (self.stage / "pgsql/bin/postgres").read_bytes())

    def test_rejects_linked_attachment_executable_even_within_payload(self):
        binary = self.stage / "artex"
        binary.rename(self.stage / "artex-real")
        binary.symlink_to("artex-real")
        with self.assertRaises(ValueError):
            self.deb.build_deb(self.stage, self.output, "v0.5.1", "amd64")
        self.assertFalse(self.output.exists())

    def test_debian_versions_sort_development_before_formal_release(self):
        version = self.deb.debian_version("dev-platforms-123")
        subprocess.run(["dpkg", "--compare-versions", version, "lt", "0.5.1"], check=True)
        self.assertEqual(self.deb.debian_version("v0.5.1-rc.1"), "0.5.1~rc.1")
        for value in ("../bad", "v1\nDepends: injected", "-x", "", "v1;id"):
            with self.subTest(value=value), self.assertRaises(ValueError):
                self.deb.debian_version(value)

    def test_rejects_unknown_architecture_existing_output_and_linked_payload(self):
        with self.assertRaises(ValueError):
            self.deb.build_deb(self.stage, self.output, "v0.5.1", "386")
        self.assertFalse(self.output.exists())
        link = self.stage / "linked"
        link.symlink_to(self.stage / "artex")
        with self.assertRaises(ValueError):
            self.deb.build_deb(self.stage, self.output, "v0.5.1", "amd64")
        self.assertFalse(self.output.exists())
        link.unlink()
        self.output.write_bytes(b"retain")
        with self.assertRaises(ValueError):
            self.deb.build_deb(self.stage, self.output, "v0.5.1", "amd64")
        self.assertEqual(self.output.read_bytes(), b"retain")


if __name__ == "__main__":
    unittest.main(verbosity=2)
