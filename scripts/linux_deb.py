"""Build Ubuntu 24.04 desktop packages with a fixed, root-owned attachment path."""

import os
import pathlib
import re
import shutil
import subprocess
import tempfile

POLICY = """abi <abi/4.0>,
include <tunables/global>
profile artex-trace /opt/artex-trace/artex flags=(default_allow) {
  userns,
}
"""

PREINST = """#!/bin/sh
set -eu
case "$1" in
  install|upgrade)
    . /etc/os-release
    if [ "$ID" != ubuntu ] || [ "$VERSION_ID" != 24.04 ]; then
      echo 'ARTEX Trace desktop requires Ubuntu 24.04.' >&2
      exit 1
    fi
    for path in /opt /opt/artex-trace /opt/artex-trace/artex; do
      if [ -L "$path" ]; then
        echo "ARTEX Trace requires a non-linked installation path: $path" >&2
        exit 1
      fi
      if [ -e "$path" ]; then
        owner=$(stat -c '%u:%g' "$path")
        mode=$(stat -c '%a' "$path")
        if [ "$owner" != 0:0 ] || [ "$((0$mode & 06022))" -ne 0 ]; then
          echo "ARTEX Trace requires a root-owned installation path without group/world write or set-ID permissions: $path" >&2
          exit 1
        fi
      fi
    done
    ;;
esac
"""

POSTINST = """#!/bin/sh
set -eu
case "$1" in
  configure)
    if ! grep -q '^Y' /sys/module/apparmor/parameters/enabled; then
      echo 'AppArmor must be enabled before configuring ARTEX Trace.' >&2
      exit 1
    fi
    /usr/sbin/apparmor_parser -r /etc/apparmor.d/artex-trace
    grep -q '^artex-trace (' /sys/kernel/security/apparmor/profiles
    if command -v update-desktop-database >/dev/null 2>&1; then
      update-desktop-database /usr/share/applications
    fi
    ;;
esac
"""

POSTRM = """#!/bin/sh
set -eu
case "$1" in
  remove|purge|abort-install)
    if [ -r /sys/kernel/security/apparmor/profiles ] && grep -q '^artex-trace (' /sys/kernel/security/apparmor/profiles; then
      printf 'profile artex-trace /opt/artex-trace/artex flags=(default_allow) { userns, }\\n' | /usr/sbin/apparmor_parser -R
    fi
    if command -v update-desktop-database >/dev/null 2>&1; then
      update-desktop-database /usr/share/applications
    fi
    ;;
esac
"""


def debian_version(version):
    match = re.fullmatch(r"v?(\d+\.\d+\.\d+)(?:-([0-9A-Za-z.-]+))?", version)
    if match:
        return match[1] + ("~" + match[2] if match[2] else "")
    match = re.fullmatch(r"dev-platforms-(\d+)", version)
    if match:
        return "0~dev.platforms." + match[1]
    raise ValueError("Unsupported Debian package version")


def build_deb(source, destination, version, arch, icon=None):
    version = debian_version(version)
    source, destination = pathlib.Path(source), pathlib.Path(destination)
    if arch not in ("amd64", "arm64") or destination.exists():
        raise ValueError("Unsupported architecture or existing package")
    if source.is_symlink() or (source / "artex").is_symlink() or not (source / "artex").is_file():
        raise ValueError("Missing or linked staging directory")
    root = source.resolve(strict=True)
    # PostgreSQL uses relative library links; absolute or escaping links cannot be installed.
    for path in source.rglob("*"):
        if path.is_symlink() and (path.readlink().is_absolute() or not path.resolve(strict=True).is_relative_to(root)):
            raise ValueError(f"Unsafe package link: {path}")
    destination.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="artex-deb-", dir=destination.parent) as temporary:
        temporary = pathlib.Path(temporary)
        tree = temporary / "root"
        payload = tree / "opt/artex-trace"
        shutil.copytree(source, payload, symlinks=True)
        control = tree / "DEBIAN"
        control.mkdir()
        size = sum(path.stat().st_size for path in payload.rglob("*") if path.is_file()) // 1024 + 1
        (control / "control").write_text(
            f"Package: artex-trace\nVersion: {version}\nArchitecture: {arch}\n"
            "Maintainer: ARTEX Trace contributors\nSection: utils\nPriority: optional\n"
            f"Installed-Size: {size}\n"
            "Depends: libc6 (>= 2.39), libgtk-4-1, libwebkitgtk-6.0-4, apparmor (>= 4.0), fonts-noto-cjk\n"
            "Homepage: https://github.com/galact-byte/ARTEX-Trace\n"
            "Description: ARTEX Trace desktop for Ubuntu 24.04\n"
            " Evidence-oriented security testing workbench with a bundled PostgreSQL runtime.\n",
            encoding="utf-8", newline="\n")
        (control / "conffiles").write_text("/etc/apparmor.d/artex-trace\n", encoding="utf-8", newline="\n")
        for name, text in (("preinst", PREINST), ("postinst", POSTINST), ("postrm", POSTRM)):
            (control / name).write_text(text, encoding="utf-8", newline="\n")
            (control / name).chmod(0o755)
        policy = tree / "etc/apparmor.d/artex-trace"
        policy.parent.mkdir(parents=True)
        policy.write_text(POLICY, encoding="utf-8", newline="\n")
        desktop = tree / "usr/share/applications/artex-trace.desktop"
        desktop.parent.mkdir(parents=True)
        desktop.write_text(
            "[Desktop Entry]\nType=Application\nName=ARTEX Trace\n"
            "Exec=/opt/artex-trace/artex\nIcon=artex-trace\nTerminal=false\nCategories=Development;\n",
            encoding="utf-8", newline="\n")
        if icon is not None:
            target = tree / "usr/share/pixmaps/artex-trace.png"
            target.parent.mkdir(parents=True)
            shutil.copyfile(icon, target)
        for path in [tree, *tree.rglob("*")]:
            if not path.is_symlink():
                path.chmod(0o755 if path.is_dir() or path.stat().st_mode & 0o111 else 0o644)
        archive = temporary / "package.deb"
        subprocess.run(["dpkg-deb", "--root-owner-group", "-Zxz", "-z3", "--build", str(tree), str(archive)], check=True)
        # Publish only the complete archive, without replacing another writer's output.
        os.link(archive, destination)
