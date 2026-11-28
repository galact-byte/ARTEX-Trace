"""Build and relocate the pinned official PostgreSQL runtime on native CI runners."""

import argparse
import hashlib
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tarfile
import urllib.request


def run(*args, **kwargs):
    subprocess.run(args, check=True, **kwargs)


def relocate(prefix):
    for path in [*(prefix / "bin").iterdir(), *(prefix / "lib").glob("*.so*"), *(prefix / "lib").glob("*.dylib")]:
        if not path.is_file() or path.is_symlink():
            continue
        if sys.platform == "darwin":
            result = subprocess.run(["otool", "-L", str(path)], capture_output=True, text=True)
            if result.returncode:
                continue
            for line in result.stdout.splitlines()[1:]:
                dependency = line.strip().split(" (", 1)[0]
                if dependency.startswith(str(prefix) + "/lib/"):
                    relative = "../lib/" if path.parent.name == "bin" else ""
                    run("install_name_tool", "-change", dependency, "@loader_path/" + relative + pathlib.Path(dependency).name, str(path))
            if path.suffix == ".dylib":
                run("install_name_tool", "-id", "@rpath/" + path.name, str(path))
            run("codesign", "--force", "--sign", "-", str(path))
        elif path.read_bytes()[:4] == b"\x7fELF":
            run("patchelf", "--set-rpath", "$ORIGIN/../lib:$ORIGIN", str(path))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--prefix", type=pathlib.Path, required=True)
    args = parser.parse_args()
    prefix = args.prefix.resolve()
    if prefix.exists():
        raise ValueError(f"Refusing to overwrite runtime: {prefix}")
    manifest = json.loads(pathlib.Path(__file__).with_name("platform-runtimes.json").read_text(encoding="utf-8"))["postgresql"]
    work = prefix.parent / "postgres-build"
    work.mkdir(parents=True, exist_ok=False)
    archive = work / "source.tar.bz2"
    with urllib.request.urlopen(manifest["url"], timeout=120) as response, archive.open("wb") as output:
        shutil.copyfileobj(response, output)
    digest = hashlib.file_digest(archive.open("rb"), "sha256").hexdigest()
    if digest != manifest["sha256"]:
        raise ValueError("Official PostgreSQL source checksum mismatch")
    with tarfile.open(archive) as source:
        source.extractall(work, filter="data")
    source = work / ("postgresql-" + manifest["version"])
    run(str(source / "configure"), "--prefix=" + str(prefix), "--without-icu", "--without-readline", "--without-zlib", "--disable-nls", cwd=source)
    run("make", "-j2", cwd=source)
    run("make", "install", cwd=source)
    shutil.copy2(source / "COPYRIGHT", prefix / "COPYRIGHT")
    relocate(prefix)
    run(str(prefix / "bin/postgres"), "--version")
    (prefix / "SOURCE.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
