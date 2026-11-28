"""校验六个平台的原生构建产物，汇总发行附件与统一校验清单。"""

import argparse
import hashlib
import json
import pathlib
import re
import shutil
import tempfile

from platform_build import package_name


def collect(source, destination, version, revision):
    source, destination = pathlib.Path(source), pathlib.Path(destination)
    if destination.exists():
        raise ValueError(f"Refusing to overwrite release destination: {destination}")
    if not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("Expected a full source revision")
    if not source.is_dir() or source.is_symlink():
        raise ValueError("Missing artifact directory")
    allowed = set()
    verified = []
    for system in ("windows", "darwin", "linux"):
        for arch in ("amd64", "arm64"):
            directory = source / f"{system}-{arch}-packages"
            manifest = directory / "SHA256SUMS"
            allowed.add(manifest)
            if not manifest.is_file() or manifest.is_symlink():
                raise ValueError(f"Missing checksum manifest: {manifest}")
            checksums = {}
            for line in manifest.read_text(encoding="utf-8").splitlines():
                match = re.fullmatch(r"([0-9a-f]{64})  ([A-Za-z0-9._-]+)", line)
                if not match or match[2] in checksums:
                    raise ValueError(f"Invalid or duplicate checksum entry: {manifest}")
                checksums[match[2]] = match[1]
            expected = set()
            for delivery in ("desktop", "web"):
                name = package_name(version, delivery, system, arch)
                extension = ".zip" if system == "windows" or (system == "darwin" and delivery == "desktop") else ".AppImage" if delivery == "desktop" else ".tar.gz"
                package = directory / (name + extension)
                receipt_path = directory / (name + ".build.json")
                allowed.update((package, receipt_path))
                expected.add(package.name)
                for path in (package, receipt_path):
                    if not path.is_file() or path.is_symlink():
                        raise ValueError(f"Missing or linked release component: {path}")
                receipt = json.loads(receipt_path.read_text(encoding="utf-8"))
                fields = {"package": package.name, "source_revision": revision, "system": system, "architecture": arch, "delivery": delivery}
                if not isinstance(receipt, dict) or any(receipt.get(key) != value for key, value in fields.items()):
                    raise ValueError(f"Build identity does not match release: {receipt_path}")
                if receipt.get("cross_compiled") is not False or receipt.get("build_host") != {"system": system, "architecture": arch}:
                    raise ValueError(f"Release requires native build evidence: {receipt_path}")
                with package.open("rb") as stream:
                    digest = hashlib.file_digest(stream, "sha256").hexdigest()
                if digest != receipt.get("sha256") or digest != checksums.get(package.name):
                    raise ValueError(f"Release checksum mismatch: {package}")
                verified.append((package, digest))
            if set(checksums) != expected:
                raise ValueError(f"Unexpected package in checksum manifest: {manifest}")
    paths = list(source.rglob("*"))
    if any(path.is_symlink() for path in paths) or {path for path in paths if path.is_file()} != allowed:
        raise ValueError("Unexpected or linked release artifact")
    destination.parent.mkdir(parents=True, exist_ok=True)
    # 验证全部完成后再写出，复制失败也不留下可被误发布的半套附件。
    with tempfile.TemporaryDirectory(prefix="artex-release-", dir=destination.parent) as temporary:
        stage = pathlib.Path(temporary) / "verified"
        stage.mkdir()
        lines = []
        for package, digest in sorted(verified):
            target = stage / package.name
            shutil.copy2(package, target)
            with target.open("rb") as stream:
                if hashlib.file_digest(stream, "sha256").hexdigest() != digest:
                    raise ValueError(f"Release copy checksum mismatch: {package}")
            lines.append(f"{digest}  {package.name}\n")
        (stage / "SHA256SUMS").write_text("".join(lines), encoding="utf-8", newline="\n")
        stage.rename(destination)
    return len(verified)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=pathlib.Path, required=True)
    parser.add_argument("--destination", type=pathlib.Path, required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--revision", required=True)
    arguments = parser.parse_args()
    count = collect(arguments.source, arguments.destination, arguments.version, arguments.revision)
    print(f"Verified {count} native release packages")


if __name__ == "__main__":
    main()
