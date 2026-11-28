"""Package native Unix desktops and CGO-free Windows/Web cross-builds."""

import argparse
import hashlib
import json
import os
import pathlib
import plistlib
import re
import shutil
import subprocess
import sys
import tarfile
import zipfile

ROOT = pathlib.Path(__file__).resolve().parent.parent


def package_name(version, kind, system, arch):
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,79}", version):
        raise ValueError("Unsafe version")
    if kind not in ("desktop", "web") or system not in ("windows", "darwin", "linux") or arch not in ("amd64", "arm64"):
        raise ValueError("Unsupported delivery or platform")
    return f"artex-{version}-{kind}-{system}-{arch}"


def resolve_target(kind, system, arch, host_system, host_arch):
    package_name("target", kind, system, arch)
    if kind == "desktop" and not (
        system == host_system and (arch == host_arch or system == "windows")
    ):
        raise ValueError("Unix desktop packaging requires a native-architecture runner")
    return system, arch


def validate_postgres(source):
    for name in ("bin/initdb", "bin/pg_ctl", "bin/postgres", "share/postgres.bki", "COPYRIGHT", "lib"):
        if not (source / name).exists():
            raise ValueError(f"Missing PostgreSQL runtime component: {name}")


def copy_postgres(source, destination):
    validate_postgres(source)
    for name in ("bin", "lib", "share"):
        shutil.copytree(source / name, destination / name, symlinks=True)
    for name in ("COPYRIGHT", "SOURCE.json"):
        if (source / name).is_file():
            shutil.copy2(source / name, destination / name)


def validate_package(root, kind, system):
    binary = "artex.exe" if system == "windows" else "artex"
    for name in (binary, "LICENSE", "THIRD_PARTY_NOTICES.md", "config.example.json", "skills"):
        if not (root / name).exists():
            raise ValueError(f"Missing package component: {name}")
    if kind == "web":
        for name in ("pgsql", "runtime", "WebView2"):
            if (root / name).exists():
                raise ValueError(f"Web server must not include desktop runtime: {name}")
    elif system != "windows":
        validate_postgres(root / "pgsql")


def run(*args, **kwargs):
    subprocess.run([str(arg) for arg in args], check=True, **kwargs)


def output(*args):
    return subprocess.check_output([str(arg) for arg in args], text=True).strip()


def common_files(destination):
    destination.mkdir(parents=True, exist_ok=True)
    for name in ("LICENSE", "THIRD_PARTY_NOTICES.md", "README.md"):
        shutil.copy2(ROOT / name, destination / name)
    config = json.loads((ROOT / "config.example.json").read_text(encoding="utf-8"))
    config["skill_dir"] = "skills"
    (destination / "config.example.json").write_text(json.dumps(config, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    shutil.copytree(ROOT / "skills", destination / "skills")
    shutil.copytree(ROOT / "licenses", destination / "licenses")
    module = pathlib.Path(output("go", "list", "-m", "-f", "{{.Dir}}", "github.com/wailsapp/wails/v3"))
    shutil.copy2(module / "LICENSE", destination / "licenses/Wails-LICENSE")


def verify_binary(binary, system, arch):
    info = output("go", "version", "-m", binary)
    revision = output("git", "rev-parse", "HEAD")
    for required in ("GOOS=" + system, "GOARCH=" + arch, "vcs.revision=" + revision):
        if required not in info.split():
            raise ValueError(f"Binary build identity missing {required}: {info}")
    return {"source_revision": revision, "system": system, "architecture": arch, "go_build_info": info}


def archive_tree(source, destination, archive_root):
    if destination.exists():
        raise ValueError(f"Refusing to overwrite package: {destination}")
    if destination.suffix == ".zip":
        with zipfile.ZipFile(destination, "x", zipfile.ZIP_DEFLATED, compresslevel=6) as archive:
            for path in sorted(source.rglob("*")):
                if path.is_file():
                    archive.write(path, str(path.relative_to(source.parent)))
    else:
        def executable_entry(member):
            if member.name in (archive_root + "/artex", archive_root + "/start.sh"):
                member.mode |= 0o111
            return member

        with tarfile.open(destination, "x:gz") as archive:
            archive.add(source, arcname=archive_root, filter=executable_entry)


def write_checksum(archive):
    manifest = archive.parent / "SHA256SUMS"
    entries = {}
    if manifest.exists():
        for line in manifest.read_text(encoding="utf-8").splitlines():
            if line.strip():
                digest, name = line.split(maxsplit=1)
                entries[name] = digest
    with archive.open("rb") as source:
        digest = hashlib.file_digest(source, "sha256").hexdigest()
    entries[archive.name] = digest
    manifest.write_text("".join(f"{value}  {name}\n" for name, value in entries.items()), encoding="utf-8", newline="\n")
    return digest


def build(args):
    host_system = {"win32": "windows", "darwin": "darwin", "linux": "linux"}[sys.platform]
    native_arch = output("go", "env", "GOARCH")
    kind = args.kind
    system, _ = resolve_target(kind, args.system or host_system, args.arch, host_system, native_arch)
    name = package_name(args.version, kind, system, args.arch)
    dist = ROOT / "dist"
    dist.mkdir(exist_ok=True)
    work = pathlib.Path(os.environ.get("RUNNER_TEMP", ROOT / ".local")) / name
    work.mkdir(parents=True, exist_ok=False)
    env = dict(os.environ, CGO_ENABLED="1" if kind == "desktop" and system != "windows" else "0")
    if system == "windows":
        command = ["go", "run", "./cmd/artex-build", "-version", args.version, "-arch", args.arch, "-skip-frontend", "-restore"]
        if kind == "web":
            command += ["-server"]
        else:
            command += ["-postgres-dir", args.postgres, "-webview-dir", args.webview]
        run(*command, cwd=ROOT, env=env)
        archive = dist / (name + ".zip")
        with zipfile.ZipFile(archive) as bundle:
            bundle.extractall(work)
        receipt = verify_binary(work / name / "artex.exe", system, args.arch)
        receipt["package_staging_path"] = str(work / name)
        if kind == "desktop":
            receipt["desktop_path"] = str(work / name / "artex.exe")
    else:
        stage = work / name
        common_files(stage)
        tags = "embedui" + (",desktop" if kind == "desktop" else "")
        run("go", "build", "-buildvcs=true", "-tags", tags, "-trimpath", "-ldflags", "-s -w -X main.version=" + args.version, "-o", stage / "artex", "./cmd/artex", cwd=ROOT, env=dict(env, GOOS=system, GOARCH=args.arch))
        receipt = verify_binary(stage / "artex", system, args.arch)
        if kind == "web":
            (stage / "start.sh").write_text('#!/bin/sh\nset -eu\ncd -- "$(dirname -- "$0")"\nexec ./artex "$@"\n', encoding="utf-8", newline="\n")
            (stage / "start.sh").chmod(0o755)
        else:
            copy_postgres(pathlib.Path(args.postgres), stage / "pgsql")
        validate_package(stage, kind, system)
        if system == "darwin" and kind == "desktop":
            app = work / "ARTEX Trace.app"
            executable = app / "Contents/MacOS"
            resources = app / "Contents/Resources"
            executable.mkdir(parents=True)
            stage.rename(resources)
            shutil.move(resources / "artex", executable / "artex")
            release_version = re.fullmatch(r"v?(\d+\.\d+\.\d+)(?:[-+][0-9A-Za-z.-]+)?", args.version)
            development_build = re.fullmatch(r"dev-platforms-(\d+)", args.version)
            short_version = release_version[1] if release_version else "0.0.0"
            bundle_version = short_version if release_version else development_build[1] if development_build else "1"
            with (app / "Contents/Info.plist").open("wb") as destination:
                plistlib.dump({"CFBundleExecutable": "artex", "CFBundleIdentifier": "io.artex.trace", "CFBundleName": "ARTEX Trace", "CFBundlePackageType": "APPL", "CFBundleShortVersionString": short_version, "CFBundleVersion": bundle_version, "CFBundleGetInfoString": args.version, "NSHighResolutionCapable": True, "LSMinimumSystemVersion": "15.0"}, destination)
            run("codesign", "--force", "--deep", "--sign", "-", app)
            run("codesign", "--verify", "--deep", "--strict", app)
            archive = dist / (name + ".zip")
            if archive.exists():
                raise ValueError("Refusing to overwrite existing archive")
            run("ditto", "-c", "-k", "--keepParent", app, archive)
            receipt["desktop_path"] = str(executable / "artex")
        elif system == "linux" and kind == "desktop":
            icon = work / "artex.png"
            shutil.copy2(ROOT / "web/src/app/icon.png", icon)
            desktop = work / "artex.desktop"
            desktop.write_text("[Desktop Entry]\nType=Application\nName=ARTEX Trace\nExec=artex\nIcon=artex\nCategories=Development;\n", encoding="utf-8")
            image_build = work / "appimage-build"
            image_output = work / "bootstrap-output"
            image_output.mkdir()
            run("wails3", "generate", "appimage", "-binary", stage / "artex", "-icon", icon, "-desktopfile", desktop, "-builddir", image_build, "-outputdir", image_output, env=dict(env, APPIMAGE_EXTRACT_AND_RUN="1"))
            image_arch = {"amd64": "x86_64", "arm64": "aarch64"}[args.arch]
            appdir = image_build / ("artex-" + image_arch + ".AppDir")
            for path in stage.iterdir():
                if path.name == "artex":
                    continue
                target = appdir / "usr/share/artex" / path.name
                target.parent.mkdir(parents=True, exist_ok=True)
                if path.is_dir():
                    shutil.copytree(path, target, symlinks=True)
                else:
                    shutil.copy2(path, target)
            appdir.rename(work / "final.AppDir")
            appdir = work / "final.AppDir"
            archive = dist / (name + ".AppImage")
            if archive.exists():
                raise ValueError("Refusing to overwrite existing AppImage")
            run(image_build / ("linuxdeploy-" + image_arch + ".AppImage"), "--appimage-extract-and-run", "--appdir", appdir, "--output", "appimage", cwd=work, env=dict(env, APPIMAGE_EXTRACT_AND_RUN="1", OUTPUT=str(archive), ARCH=image_arch, NO_STRIP="1"))
            receipt["desktop_path"] = str(archive)
        else:
            archive = dist / (name + ".tar.gz")
            archive_tree(stage, archive, name)
        receipt["package_staging_path"] = str(stage)
    receipt["sha256"] = write_checksum(archive)
    receipt.update({"delivery": kind, "package": archive.name, "build_host": {"system": host_system, "architecture": native_arch}, "cross_compiled": system != host_system or args.arch != native_arch})
    (dist / (name + ".build.json")).write_text(json.dumps(receipt, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(receipt, indent=2))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--kind", choices=["desktop", "web"], required=True)
    parser.add_argument("--os", dest="system", choices=["windows", "darwin", "linux"])
    parser.add_argument("--arch", choices=["amd64", "arm64"], required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--postgres", default=os.environ.get("ARTEX_POSTGRES_DIR"))
    parser.add_argument("--webview", default=os.environ.get("ARTEX_WEBVIEW_DIR"))
    build(parser.parse_args())


if __name__ == "__main__":
    main()
