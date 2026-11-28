"""核对托管标签 CI 与现有草稿；默认只读，仅 --publish 公开已核对附件。"""

import argparse
import datetime
import json
import pathlib
import re
import subprocess
import tempfile

from collect_release_packages import verify_hosted_release

SLUG = "galact-byte/ARTEX-Trace"


def command(args, cwd=None):
    result = subprocess.run(args, cwd=cwd, capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=180)
    if result.returncode:
        raise RuntimeError(f"Command failed: {args}\n{result.stdout}\n{result.stderr}")
    return result.stdout


def github(args):
    return command(["gh", *args])


def api(endpoint, paginated=False):
    arguments = ["api", f"repos/{SLUG}/{endpoint}"]
    if paginated:
        arguments.extend(("--paginate", "--slurp"))
    return json.loads(github(arguments))


def workspace(repo, tag):
    if command(["git", "branch", "--show-current"], repo).strip() != "main":
        raise ValueError("Publication must use main")
    if command(["git", "status", "--porcelain"], repo).strip():
        raise ValueError("Workspace must be clean, including untracked files")
    changed = command(["git", "diff", f"{tag}..HEAD", "--name-only"], repo).splitlines()
    if changed not in ([], [f"releases/{tag}.md"]):
        raise ValueError(f"Source changed since tag: {changed}")
    return command(["git", "rev-parse", f"{tag}^{{commit}}"], repo).strip()


def verify_tag(repo, tag, revision):
    reference = api(f"git/ref/tags/{tag}")["object"]
    local = command(["git", "rev-parse", tag], repo).strip()
    if reference.get("type") != "tag" or reference.get("sha") != local:
        raise ValueError("Expected the unchanged annotated release tag")
    annotation = api(f"git/tags/{reference['sha']}")
    obj = annotation.get("object", {})
    if annotation.get("tag") != tag or obj.get("type") != "commit" or obj.get("sha") != revision:
        raise ValueError("Annotated tag does not point at the accepted source")


def current_release(tag):
    release = api(f"releases/tags/{tag}")
    release["assets"] = [asset for page in api(f"releases/{release['id']}/assets?per_page=100", True) for asset in page]
    return release


def read_evidence(run_id, evidence):
    artifacts = [item for page in api(f"actions/runs/{run_id}/artifacts?per_page=100", True) for item in page["artifacts"] if item["name"] == "release-verification-evidence"]
    if len(artifacts) != 1 or artifacts[0].get("expired") is not False or not 0 < artifacts[0].get("size_in_bytes", 0) <= 2 * 1024 * 1024:
        raise ValueError("Missing, expired, duplicate or oversized release verification artifact")
    with tempfile.TemporaryDirectory(prefix="metadata-readback-", dir=evidence) as temporary:
        directory = pathlib.Path(temporary)
        github(["run", "download", run_id, "--repo", SLUG, "--name", "release-verification-evidence", "--dir", str(directory)])
        paths = list(directory.rglob("*"))
        if any(path.is_symlink() or not path.is_file() or path.parent != directory for path in paths):
            raise ValueError("Unexpected nested or linked verification evidence")
        names = {path.name for path in paths}
        if "SHA256SUMS" not in names or len(names) != 13 or any(name != "SHA256SUMS" and not name.endswith(".build.json") for name in names):
            raise ValueError("Expected only twelve receipts and the CI checksum manifest")
        if sum(path.stat().st_size for path in paths) > 2 * 1024 * 1024:
            raise ValueError("Expanded verification evidence exceeds the metadata-only limit")
        manifest = (directory / "SHA256SUMS").read_bytes()
        receipts = {path.name: json.loads(path.read_text(encoding="utf-8")) for path in paths if path.name.endswith(".build.json")}
    return manifest, receipts, artifacts[0]


def save(directory, name, value):
    (directory / name).write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--run-id", required=True)
    parser.add_argument("--repo", type=pathlib.Path, default=pathlib.Path(__file__).resolve().parent.parent)
    parser.add_argument("--evidence", type=pathlib.Path, required=True)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--preflight", action="store_true", help="只读校验（默认）")
    mode.add_argument("--publish", action="store_true", help="公开草稿；操作前必须取得维护者批准")
    args = parser.parse_args(argv)
    if not re.fullmatch(r"v\d+\.\d+\.\d+", args.tag) or not re.fullmatch(r"[1-9]\d*", args.run_id):
        raise ValueError("Expected a semantic release tag and positive CI run ID")
    repo, evidence = args.repo.resolve(), args.evidence.resolve()
    if evidence == repo or repo in evidence.parents:
        raise ValueError("Keep publication evidence outside the source workspace")
    revision = workspace(repo, args.tag)
    notes_commit = command(["git", "rev-parse", "HEAD"], repo).strip()
    notes = (repo / "releases" / f"{args.tag}.md").read_text(encoding="utf-8")
    verify_tag(repo, args.tag, revision)
    run = api(f"actions/runs/{args.run_id}")
    jobs = [job for page in api(f"actions/runs/{args.run_id}/jobs?filter=latest&per_page=100", True) for job in page["jobs"]]
    release = current_release(args.tag)
    evidence.mkdir(parents=True, exist_ok=True)
    manifest, receipts, artifact = read_evidence(args.run_id, evidence)
    assets = verify_hosted_release(args.tag, revision, run, jobs, release, notes, manifest, receipts)
    state = {"status": "ci-draft-verified", "tag": args.tag, "source_commit": revision,
             "notes_commit": notes_commit, "run_id": args.run_id,
             "run_attempt": run.get("run_attempt"), "ci": run, "jobs": jobs, "verification_artifact": artifact,
             "assets": assets, "release_id": release["id"],
             "artifact_origin": "Hosted annotated-tag CI; only checksum manifest and twelve build receipts downloaded",
             "validation_limit": "Native execution and screenshot gates ran on hosted CI; no local product package was downloaded or executed",
             "verified_at": datetime.datetime.now(datetime.timezone.utc).isoformat()}
    (evidence / "CI-SHA256SUMS").write_bytes(manifest)
    save(evidence, "package-build-receipts.json", receipts)
    save(evidence, "ci-release-preflight.json", state)
    print("CI_DRAFT_VERIFIED", args.tag, revision, len(assets), flush=True)
    if not args.publish:
        return
    # 公开前重读，防止等待人工核图期间草稿、标签或 CI 重跑状态变化。
    if workspace(repo, args.tag) != revision or command(["git", "rev-parse", "HEAD"], repo).strip() != state["notes_commit"]:
        raise ValueError("Workspace tag or notes commit changed after preflight")
    verify_tag(repo, args.tag, revision)
    latest_run = api(f"actions/runs/{args.run_id}")
    if latest_run.get("run_attempt") != run.get("run_attempt"):
        raise ValueError("CI run attempt changed after preflight")
    current = current_release(args.tag)
    if current["id"] != release["id"] or verify_hosted_release(args.tag, revision, latest_run, jobs, current, notes, manifest, receipts) != assets:
        raise ValueError("Draft or CI changed after preflight")
    save(evidence, "publication-attempt.json", state)
    # 不自动重试写操作；网络断开时先回读远端，避免盲目重复公开。
    github(["release", "edit", args.tag, "--repo", SLUG, "--draft=false", "--latest"])
    readback = current_release(args.tag)
    actual = {asset["name"]: {"id": asset["id"], "bytes": asset["size"], "sha256": asset.get("digest", "").removeprefix("sha256:")} for asset in readback["assets"]}
    if readback.get("draft") is not False or readback.get("prerelease") is not False or readback.get("id") != release["id"] or readback.get("tag_name") != args.tag or actual != assets or len(readback["assets"]) != len(assets) or any(asset.get("state") != "uploaded" for asset in readback["assets"]):
        raise ValueError("Published release or assets failed readback; inspect remote state before retrying")
    if readback.get("body", "").replace("\r\n", "\n").strip() != notes.replace("\r\n", "\n").strip() or api("releases/latest")["id"] != release["id"]:
        raise ValueError("Published notes or latest release failed readback")
    save(evidence, "release-published-verification.json", state | {"status": "published-and-verified", "published_at": readback.get("published_at"), "url": readback.get("html_url")})
    print("PUBLISHED_AND_VERIFIED", args.tag, flush=True)


if __name__ == "__main__":
    main()
