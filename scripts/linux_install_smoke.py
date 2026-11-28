"""Exercise the shipped .deb on a fresh, disposable native Ubuntu CI runner."""

import argparse
import hashlib
import json
import os
import pathlib
import stat
import subprocess
import tarfile
import tempfile

from linux_deb import debian_version
from platform_build import package_name
from platform_smoke import ROOT, backend_ready, capture, desktop, port_free, status, wait_until, web

PROFILE = pathlib.Path("/etc/apparmor.d/artex-trace")
BINARY = pathlib.Path("/opt/artex-trace/artex")


def command(*args, failure=False, input=None):
    print("+", " ".join(str(arg) for arg in args), flush=True)
    result = subprocess.run([str(arg) for arg in args], input=input, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    print(result.stdout, end="", flush=True)
    if failure:
        if result.returncode == 0:
            raise AssertionError("Expected the real installation failure was not detected")
    else:
        result.check_returncode()
    return result.stdout


def digest(path):
    with pathlib.Path(path).open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def restricted():
    if command("sysctl", "-n", "kernel.apparmor_restrict_unprivileged_userns").strip() != "1":
        raise AssertionError("Global user namespace restriction changed")
    command("unshare", "--user", "--map-root-user", "--", "true", failure=True)


def profile_loaded():
    profiles = command("sudo", "-n", "cat", "/sys/kernel/security/apparmor/profiles")
    return any(line.startswith("artex-trace (") for line in profiles.splitlines())


def verify_install(version, binary_hash):
    if command("dpkg-query", "-W", "-f=${Version} ${db:Status-Status}", "artex-trace").strip() != version + " installed":
        raise AssertionError("Package was not fully configured")
    for path in (pathlib.Path("/opt"), BINARY.parent, BINARY):
        info = path.stat()
        if info.st_uid != 0 or info.st_gid != 0 or info.st_mode & (stat.S_IWGRP | stat.S_IWOTH | stat.S_ISUID | stat.S_ISGID):
            raise AssertionError(f"Unsafe installed ownership or permissions: {path}")
    if digest(BINARY) != binary_hash or not profile_loaded():
        raise AssertionError("Installed binary identity or AppArmor profile mismatch")
    command("desktop-file-validate", "/usr/share/applications/artex-trace.desktop")
    restricted()


def launch_menu(evidence, label):
    data = pathlib.Path(os.environ["XDG_CONFIG_HOME"]) / "ARTEXTrace/data"
    with (evidence / f"{label}.log").open("wb") as log:
        subprocess.run(["gio", "launch", "/usr/share/applications/artex-trace.desktop"], stdout=log, stderr=log, check=True)
        def window():
            result = subprocess.run(["xdotool", "search", "--onlyvisible", "--name", "^ARTEX Trace$"], capture_output=True, text=True)
            return result.stdout.splitlines()[-1] if result.returncode == 0 else None
        target = wait_until(window)
        pid = int(command("xdotool", "getwindowpid", target).strip())
        try:
            context = pathlib.Path(f"/proc/{pid}/attr/current").read_text().strip()
            process_status = pathlib.Path(f"/proc/{pid}/status").read_text().splitlines()
            uid = next(line for line in process_status if line.startswith("Uid:")).split()[1:]
            if set(uid) != {str(os.getuid())} or not context.startswith("artex-trace ("):
                raise AssertionError("Application menu did not launch an unprivileged confined process")
            def ready():
                port = json.loads((data / "desktop.json").read_text(encoding="utf-8"))["port"]
                return port if backend_ready(f"http://127.0.0.1:{port}/api/health") else False
            port = wait_until(ready)
            if status(f"http://127.0.0.1:{port}/api/tasks") != 401:
                raise AssertionError("Application menu exposed the private desktop API")
            capture(evidence / f"{label}.png", process_id=pid)
        finally:
            command("xdotool", "windowactivate", "--sync", target)
            command("xdotool", "key", "alt+F4")
            wait_until(lambda: not pathlib.Path(f"/proc/{pid}").exists(), seconds=30)
    wait_until(lambda: port_free(port), seconds=10)
    wait_until(lambda: not (data / "portable-postgres/pgdata/postmaster.pid").exists(), seconds=10)
    return {"ordinary_user_uid": os.getuid(), "apparmor_context": context, "menu_window_closed": True, "port": port, "database_shutdown": True}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True)
    parser.add_argument("--arch", choices=["amd64", "arm64"], required=True)
    args = parser.parse_args()
    if os.environ.get("GITHUB_ACTIONS") != "true" or os.geteuid() == 0:
        raise RuntimeError("Installation tests require a disposable GitHub runner and an ordinary user")
    if any("DISABLE_SANDBOX" in key or key == "APPIMAGE_EXTRACT_AND_RUN" for key in os.environ):
        raise AssertionError("Sandbox bypass or AppImage fallback is not allowed")
    evidence = ROOT / "dist/evidence"
    evidence.mkdir(parents=True, exist_ok=True)
    os.environ["XDG_CONFIG_HOME"] = str(evidence / "用户配置")
    result = {}
    name = package_name(args.version, "desktop", "linux", args.arch)
    archive = ROOT / "dist" / (name + ".deb")
    receipt = json.loads(archive.with_suffix(".build.json").read_text(encoding="utf-8"))
    if receipt["source_revision"] != os.environ["GITHUB_SHA"] or digest(archive) != receipt["sha256"]:
        raise AssertionError("Installed package is not from this source revision")
    if command("dpkg", "--print-architecture").strip() != args.arch:
        raise AssertionError("Installation must run on the package's native architecture")
    version = debian_version(args.version)
    try:
        restricted()
        if profile_loaded():
            raise AssertionError("Fresh runner unexpectedly inherited an ARTEX profile")
        with tempfile.TemporaryDirectory(prefix="artex-install-", dir=os.environ["RUNNER_TEMP"]) as temporary:
            temporary = pathlib.Path(temporary)
            extracted = temporary / "original"
            command("dpkg-deb", "--raw-extract", archive, extracted)
            binary_hash = digest(extracted / "opt/artex-trace/artex")
            # Only this disposable runner is altered; the installer must not repair shared parent permissions.
            command("sudo", "-n", "chmod", "g+w", "/opt")
            try:
                rejected = command("sudo", "-n", "dpkg", "--unpack", archive, failure=True)
                if "root-owned installation path" not in rejected or BINARY.exists() or profile_loaded():
                    raise AssertionError("Unsafe installation parent was not rejected before unpacking or granting permissions")
            finally:
                command("sudo", "-n", "chmod", "g-w", "/opt")
            result["unsafe_install_parent_rejected"] = True
            # Missing dependencies must not masquerade as a successful installation.
            command("sudo", "-n", "dpkg", "--unpack", archive)
            command("sudo", "-n", "dpkg", "--configure", "artex-trace", failure=True)
            if profile_loaded():
                raise AssertionError("Unconfigured package unexpectedly loaded its policy")
            command("sudo", "-n", "apt-get", "--fix-broken", "install", "-y", archive)
            verify_install(version, binary_hash)
            result["missing_dependencies_recovered"] = True
            result["desktop"] = desktop(receipt, evidence)
            sentinel = evidence / "desktop-data/ci-user-data.txt"
            sentinel.write_text("preserve user data across upgrade, removal and purge\n", encoding="utf-8")
            retained = {path: digest(path) for path in (sentinel, evidence / "desktop-data/portable-postgres/pgdata/PG_VERSION", evidence / "用户配置/ARTEXTrace/skills/ci-user-sentinel.txt")}

            def preserved():
                if any(not path.is_file() or digest(path) != expected for path, expected in retained.items()):
                    raise AssertionError("Package lifecycle modified or removed user data")

            # This is a labelled CI-only metadata upgrade; shipped executable bytes stay unchanged.
            control = extracted / "DEBIAN/control"
            next_version = version + ".1"
            text = control.read_text(encoding="utf-8")
            control.write_text(text.replace("Version: " + version + "\n", "Version: " + next_version + "\n"), encoding="utf-8")
            upgrade = temporary / "ci-only-upgrade.deb"
            command("dpkg-deb", "--root-owner-group", "-Zxz", "-z3", "--build", extracted, upgrade)
            command("sudo", "-n", "apt-get", "install", "-y", upgrade)
            verify_install(next_version, binary_hash)
            preserved()
            result["upgrade"] = {"ci_only_metadata_version": next_version, "unchanged_product_binary_sha256": binary_hash}
            result["menu_after_upgrade"] = launch_menu(evidence, "desktop-menu-upgrade")
            menu_data = pathlib.Path(os.environ["XDG_CONFIG_HOME"]) / "ARTEXTrace/data"
            menu_sentinel = menu_data / "ci-user-data.txt"
            menu_sentinel.write_text("preserve application-menu user data\n", encoding="utf-8")
            for path in (menu_sentinel, menu_data / "portable-postgres/pgdata/PG_VERSION"):
                retained[path] = digest(path)

            policy = PROFILE.read_text(encoding="utf-8")
            (evidence / "apparmor-before-failure.profile").write_text(policy, encoding="utf-8")
            command("sudo", "-n", "apparmor_parser", "-R", PROFILE)
            command("sudo", "-n", "tee", PROFILE, input="invalid policy for installation recovery test\n")
            command("sudo", "-n", "dpkg", "--force-confold", "-i", upgrade, failure=True)
            if profile_loaded():
                raise AssertionError("Invalid policy was accepted")
            if "half-configured" not in command("dpkg-query", "-W", "-f=${db:Status-Status}", "artex-trace"):
                raise AssertionError("Profile failure did not fail the actual package configuration")
            command("sudo", "-n", "tee", PROFILE, input=policy)
            command("sudo", "-n", "dpkg", "--configure", "artex-trace")
            verify_install(next_version, binary_hash)
            preserved()
            result["profile_configuration_failure_recovered"] = True

            command("sudo", "-n", "apt-get", "remove", "-y", "artex-trace")
            if profile_loaded() or BINARY.exists():
                raise AssertionError("Uninstall left the executable or loaded policy behind")
            preserved()
            command("sudo", "-n", "apt-get", "install", "-y", "--allow-downgrades", archive)
            verify_install(version, binary_hash)
            preserved()
            result["menu_after_reinstall"] = launch_menu(evidence, "desktop-menu-reinstall")
            if result["menu_after_upgrade"]["port"] != result["menu_after_reinstall"]["port"]:
                raise AssertionError("Reinstallation lost the application-menu desktop origin")
            preserved()
            result["remove_and_reinstall_preserved_data"] = True
            web_name = package_name(args.version, "web", "linux", args.arch)
            web_receipt = json.loads((ROOT / "dist" / (web_name + ".build.json")).read_text(encoding="utf-8"))
            web_archive = ROOT / "dist" / (web_name + ".tar.gz")
            if web_receipt["source_revision"] != os.environ["GITHUB_SHA"] or digest(web_archive) != web_receipt["sha256"]:
                raise AssertionError("Web package identity mismatch")
            with tarfile.open(web_archive) as package:
                package.extractall(temporary / "web", filter="data")
            os.environ["ARTEX_TEST_PG_BIN"] = "/opt/artex-trace/pgsql/bin"
            web_receipt["package_staging_path"] = str(temporary / "web" / web_name)
            result["web"] = web(web_receipt, evidence)
            command("sudo", "-n", "apt-get", "purge", "-y", "artex-trace")
            if profile_loaded() or PROFILE.exists() or BINARY.exists():
                raise AssertionError("Purge did not revoke installed components")
            preserved()
            restricted()
            result["purge_preserved_data_and_restrictions"] = True
    finally:
        (evidence / "installation-result.json").write_text(json.dumps(result, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        installed = subprocess.run(["dpkg-query", "-W", "-f=${db:Status-Status}", "artex-trace"], capture_output=True, text=True)
        if installed.returncode == 0 and installed.stdout.strip() not in ("", "not-installed"):
            command("sudo", "-n", "apt-get", "purge", "-y", "artex-trace")
        if profile_loaded():
            raise AssertionError("Final cleanup left the product's AppArmor profile loaded")
        restricted()


if __name__ == "__main__":
    main()
