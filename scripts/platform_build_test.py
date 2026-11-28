import contextlib
import importlib.util
import io
import json
import pathlib
import plistlib
import tarfile
import tempfile
import types
import unittest
import zipfile
from unittest import mock


SPEC = importlib.util.spec_from_file_location(
    "platform_build", pathlib.Path(__file__).with_name("platform_build.py")
)
build = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(build)


class PlatformPackagingTests(unittest.TestCase):
    def test_target_names_keep_platform_architecture_and_delivery_separate(self):
        for system in ("windows", "darwin", "linux"):
            for arch in ("amd64", "arm64"):
                for kind in ("desktop", "web"):
                    self.assertEqual(
                        build.package_name("dev-platforms-1", kind, system, arch),
                        f"artex-dev-platforms-1-{kind}-{system}-{arch}",
                    )

    def test_unsupported_or_unsafe_names_are_rejected(self):
        for values in (
            ("../release", "desktop", "linux", "amd64"),
            ("version", "server", "linux", "amd64"),
            ("version", "desktop", "freebsd", "amd64"),
            ("version", "desktop", "linux", "386"),
        ):
            with self.subTest(values=values), self.assertRaises(ValueError):
                build.package_name(*values)

    def test_web_targets_allow_cross_compilation_without_desktop_dependencies(self):
        for system in ("windows", "darwin", "linux"):
            for arch in ("amd64", "arm64"):
                self.assertEqual(
                    build.resolve_target("web", system, arch, "windows", "amd64"),
                    (system, arch),
                )

    def test_unix_desktop_still_requires_its_native_system_toolchain(self):
        for system in ("darwin", "linux"):
            with self.assertRaisesRegex(ValueError, "native"):
                build.resolve_target("desktop", system, "amd64", "windows", "amd64")
        self.assertEqual(
            build.resolve_target("desktop", "windows", "arm64", "windows", "amd64"),
            ("windows", "arm64"),
        )

    def test_cross_built_unix_archive_has_executable_entry_points(self):
        with tempfile.TemporaryDirectory() as temp:
            root = pathlib.Path(temp)
            source = root / "package"
            source.mkdir()
            for name in ("artex", "start.sh", "config.example.json"):
                (source / name).write_text("fixture", encoding="utf-8")
                (source / name).chmod(0o644)
            archive = root / "web.tar.gz"
            build.archive_tree(source, archive, "package")
            with tarfile.open(archive) as bundle:
                self.assertEqual(bundle.getmember("package/artex").mode & 0o111, 0o111)
                self.assertEqual(bundle.getmember("package/start.sh").mode & 0o111, 0o111)
                self.assertEqual(bundle.getmember("package/config.example.json").mode & 0o111, 0)

    def test_checksum_manifest_keeps_one_entry_per_package(self):
        import hashlib

        with tempfile.TemporaryDirectory() as temp:
            root = pathlib.Path(temp)
            archive = root / "web.zip"
            archive.write_bytes(b"package fixture")
            expected = hashlib.sha256(archive.read_bytes()).hexdigest()
            manifest = root / "SHA256SUMS"
            manifest.write_text("old  web.zip\nold  web.zip\nother  desktop.zip\n", encoding="utf-8")
            build.write_checksum(archive)
            build.write_checksum(archive)
            self.assertEqual(
                sorted(manifest.read_text(encoding="utf-8").splitlines()),
                sorted([expected + "  web.zip", "other  desktop.zip"]),
            )

    def test_macos_package_records_requested_version_in_actual_bundle(self):
        for version, short_version, bundle_version in (
            ("v0.5.1", "0.5.1", "0.5.1"),
            ("v0.6.2-rc.1", "0.6.2", "0.6.2"),
            ("dev-platforms-87", "0.0.0", "87"),
        ):
            with self.subTest(version=version), tempfile.TemporaryDirectory() as temp:
                root = pathlib.Path(temp)
                for name in ("LICENSE", "README.md", "THIRD_PARTY_NOTICES.md", "wails/LICENSE"):
                    path = root / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text("fixture", encoding="utf-8")
                (root / "config.example.json").write_text("{}", encoding="utf-8")
                (root / "skills").mkdir()
                (root / "licenses").mkdir()
                postgres = root / "runtime"
                for name in ("bin/initdb", "bin/pg_ctl", "bin/postgres", "share/postgres.bki", "COPYRIGHT"):
                    path = postgres / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text("runtime fixture", encoding="utf-8")
                (postgres / "lib").mkdir()
                revision = "a" * 40

                def tool_output(*command):
                    if command == ("go", "env", "GOARCH"):
                        return "arm64"
                    if command[:3] == ("go", "list", "-m"):
                        return str(root / "wails")
                    if command[:3] == ("go", "version", "-m"):
                        return f"GOOS=darwin GOARCH=arm64 vcs.revision={revision}"
                    if command == ("git", "rev-parse", "HEAD"):
                        return revision
                    self.fail(f"Unexpected external command: {command}")

                def external_tool(*command, **kwargs):
                    if command[:2] == ("go", "build"):
                        pathlib.Path(command[command.index("-o") + 1]).write_bytes(b"binary fixture")
                    elif command[0] == "codesign":
                        pass
                    elif command[0] == "ditto":
                        app, archive = map(pathlib.Path, command[-2:])
                        with zipfile.ZipFile(archive, "x") as bundle:
                            for path in app.rglob("*"):
                                if path.is_file():
                                    bundle.write(path, str(path.relative_to(app.parent)))
                    else:
                        self.fail(f"Unexpected external command: {command}")

                arguments = types.SimpleNamespace(kind="desktop", system="darwin", arch="arm64", version=version, postgres=str(postgres), webview=None)
                with mock.patch.object(build, "ROOT", root), mock.patch.object(build.sys, "platform", "darwin"), mock.patch.dict(build.os.environ, {"RUNNER_TEMP": str(root / "temp")}), mock.patch.object(build, "output", side_effect=tool_output), mock.patch.object(build, "run", side_effect=external_tool), contextlib.redirect_stdout(io.StringIO()):
                    build.build(arguments)
                archive = root / "dist" / f"artex-{version}-desktop-darwin-arm64.zip"
                with zipfile.ZipFile(archive) as bundle:
                    info = plistlib.loads(bundle.read("ARTEX Trace.app/Contents/Info.plist"))
                self.assertEqual(info["CFBundleShortVersionString"], short_version)
                self.assertEqual(info["CFBundleVersion"], bundle_version)
                self.assertEqual(info["CFBundleGetInfoString"], version)

    def test_update_manifest_excludes_data_configuration_and_runtimes(self):
        import hashlib

        with tempfile.TemporaryDirectory() as temp:
            root = pathlib.Path(temp)
            entries = ("artex", "LICENSE", "skills/builtin/SKILL.md", "licenses/component.txt", "config.json", "data/portable-postgres/keep", "pgsql/bin/postgres", "start.sh")
            for name in entries:
                filename = root / name
                filename.parent.mkdir(parents=True, exist_ok=True)
                filename.write_bytes(name.encode("utf-8"))
            build.write_update_manifest(root, "v0.5.3", "web", "linux", "amd64")
            manifest = json.loads((root / "update-manifest.json").read_text(encoding="utf-8"))
            self.assertEqual((manifest["version"], manifest["delivery"], manifest["os"], manifest["arch"]), ("v0.5.3", "web", "linux", "amd64"))
            self.assertEqual((manifest["schema_epoch"], manifest["runtime_epoch"]), (1, 1))
            self.assertEqual({entry["path"] for entry in manifest["files"]}, set(entries[:4]))
            for entry in manifest["files"]:
                body = (root / entry["path"]).read_bytes()
                self.assertEqual(entry["sha256"], hashlib.sha256(body).hexdigest())
                self.assertEqual(entry["size"], len(body))
            first = (root / "update-manifest.json").read_bytes()
            build.write_update_manifest(root, "v0.5.3", "web", "linux", "amd64")
            self.assertEqual((root / "update-manifest.json").read_bytes(), first)

    def test_runtime_must_include_its_license(self):
        with tempfile.TemporaryDirectory() as temp:
            source = pathlib.Path(temp)
            for name in ("bin/initdb", "bin/pg_ctl", "bin/postgres", "share/postgres.bki"):
                path = source / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("fixture", encoding="utf-8")
            (source / "lib").mkdir()
            with self.assertRaisesRegex(ValueError, "COPYRIGHT"):
                build.validate_postgres(source)
            (source / "COPYRIGHT").write_text("PostgreSQL license", encoding="utf-8")
            build.validate_postgres(source)

    def test_copy_runtime_does_not_distribute_database_or_credentials(self):
        with tempfile.TemporaryDirectory() as temp:
            source = pathlib.Path(temp) / "source"
            for name in ("bin/initdb", "bin/pg_ctl", "bin/postgres", "share/postgres.bki", "lib/library", "COPYRIGHT", "pgdata/secret", "cluster.json"):
                path = source / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("fixture", encoding="utf-8")
            destination = pathlib.Path(temp) / "package" / "pgsql"
            build.copy_postgres(source, destination)
            self.assertTrue((destination / "bin/postgres").is_file())
            self.assertTrue((destination / "COPYRIGHT").is_file())
            self.assertFalse((destination / "pgdata").exists())
            self.assertFalse((destination / "cluster.json").exists())

    def test_server_package_does_not_include_desktop_runtime(self):
        with tempfile.TemporaryDirectory() as temp:
            root = pathlib.Path(temp)
            for name in ("artex", "LICENSE", "THIRD_PARTY_NOTICES.md", "config.example.json", "skills/example/SKILL.md"):
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("fixture", encoding="utf-8")
            build.validate_package(root, "web", "linux")
            (root / "pgsql").mkdir()
            with self.assertRaisesRegex(ValueError, "pgsql"):
                build.validate_package(root, "web", "linux")


if __name__ == "__main__":
    unittest.main(verbosity=2)
