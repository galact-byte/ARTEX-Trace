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
                extension = ".zip" if system == "windows" or (system == "darwin" and delivery == "desktop") else ".deb" if delivery == "desktop" else ".tar.gz"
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


def verify_hosted_release(tag, revision, run, jobs, release, notes, manifest, receipts):
    """只读校验托管 CI 草稿；校验清单和回执来自同一运行的小型证据产物。"""
    if not re.fullmatch(r"v\d+\.\d+\.\d+", tag) or not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("Expected a release tag and full source revision")
    identity = {"status": "completed", "conclusion": "success", "event": "push", "head_sha": revision,
                "head_branch": tag, "path": ".github/workflows/release.yml"}
    if any(run.get(key) != value for key, value in identity.items()) or run.get("repository", {}).get("full_name") != "galact-byte/ARTEX-Trace":
        raise ValueError("Release requires the successful tagged hosted workflow from this repository")
    required = {
        "dependencies": ("Restore and audit locked dependencies", "Verify frontend types and browser harvesting on minimum Node version"),
        "release": ("Verify all native packages against tag source and manifests", "Create verified draft without replacing an existing release"),
        "platforms / contracts": ("Packaging and lifecycle script contracts", "Blank native window detection contracts"),
        "platforms / frontend": ("Test and export shared frontend",),
        "platforms / update-ui": ("Render update states using installed Chromium and simulated API",),
    }
    identities = {}
    for system in ("windows", "darwin", "linux"):
        for arch in ("amd64", "arm64"):
            required[f"platforms / {system}-{arch} desktop + web"] = (
                "Verify embedded frontend source", "Native regressions and real database lifecycle",
                "Package desktop client and Web server", "Upload verified desktop and Web packages",
            ) + (("Exercise unmodified packaged binaries",) if system != "linux" else ())
            if system == "linux":
                required[f"platforms / linux-{arch} clean installation"] = (
                    "Verify package checksums and checker source identity", "Prepare a separate runtime-only Ubuntu environment",
                    "Install real packages and verify the complete lifecycle as an ordinary user",
                )
            for delivery in ("desktop", "web"):
                stem = package_name(tag, delivery, system, arch)
                extension = ".zip" if system == "windows" or (system == "darwin" and delivery == "desktop") else ".deb" if delivery == "desktop" else ".tar.gz"
                identities[stem + extension] = (stem + ".build.json", system, arch, delivery)
    for name, steps in required.items():
        matches = [job for job in jobs if job.get("name") == name]
        if len(matches) != 1 or matches[0].get("conclusion") != "success":
            raise ValueError(f"Missing or unsuccessful required job: {name}")
        for step in steps:
            matches_steps = [item for item in matches[0].get("steps", []) if item.get("name") == step]
            if len(matches_steps) != 1 or matches_steps[0].get("conclusion") != "success":
                raise ValueError(f"Required step did not run successfully: {name}: {step}")
    if release.get("draft") is not True or release.get("prerelease") is not False or release.get("tag_name") != tag:
        raise ValueError("Refuse modifying a public, prerelease or mismatched release")
    if not notes.strip() or release.get("body", "").replace("\r\n", "\n").strip() != notes.replace("\r\n", "\n").strip():
        raise ValueError("Draft notes differ from the checked-in release notes")
    checksums = {}
    for line in manifest.decode("utf-8").splitlines():
        match = re.fullmatch(r"([0-9a-f]{64})  ([A-Za-z0-9._-]+)", line)
        if not match or match[2] in checksums:
            raise ValueError("Malformed or duplicate CI checksum entry")
        checksums[match[2]] = match[1]
    if set(checksums) != set(identities) or set(receipts) != {value[0] for value in identities.values()}:
        raise ValueError("Expected all twelve package checksums and native build receipts")
    for name, (receipt_name, system, arch, delivery) in identities.items():
        receipt = receipts[receipt_name]
        fields = {"package": name, "source_revision": revision, "system": system, "architecture": arch,
                  "delivery": delivery, "sha256": checksums[name], "build_host": {"system": system, "architecture": arch}}
        if not isinstance(receipt, dict) or any(receipt.get(key) != value for key, value in fields.items()) or receipt.get("cross_compiled") is not False:
            raise ValueError(f"Native receipt does not match tag and checksums: {name}")
        info = str(receipt.get("go_build_info", "")).split()
        for field in (f"GOOS={system}", f"GOARCH={arch}", f"vcs.revision={revision}", "vcs.modified=false"):
            if field not in info:
                raise ValueError(f"Binary identity is missing {field}: {name}")
    checksums["SHA256SUMS"] = hashlib.sha256(manifest).hexdigest()
    assets = release.get("assets", [])
    if len(assets) != len(checksums) or {asset.get("name") for asset in assets} != set(checksums):
        raise ValueError("Draft asset set is missing, duplicated or unexpected")
    verified = {}
    for asset in assets:
        name = asset["name"]
        if asset.get("state") != "uploaded" or not isinstance(asset.get("size"), int) or asset["size"] <= 0 or asset.get("digest") != "sha256:" + checksums[name]:
            raise ValueError(f"Draft asset is incomplete or differs from the CI checksum: {name}")
        if name == "SHA256SUMS" and asset["size"] != len(manifest):
            raise ValueError("Draft checksum manifest length differs from CI")
        verified[name] = {"id": asset["id"], "bytes": asset["size"], "sha256": checksums[name]}
    return verified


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
