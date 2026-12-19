#!/usr/bin/env python3
"""Export HEAD of the staging repository into a clean 1-commit open-source Git repo.

Uses `git archive HEAD` so untracked files, build artifacts, local env files, and
historical staging commits never leak into the public repository's history.
"""
import argparse
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile


def _remove_readonly(func, path, _exc):
    os.chmod(path, stat.S_IWRITE)
    func(path)

FORBIDDEN_PATHS = (
    ".env",
    "runtime.env",
    "runtime.lite.env",
    "lite-secrets.env",
    "managed-credentials.env",
    "dist",
)


def run_git(cwd: Path, *args: str) -> str:
    proc = subprocess.run(
        ["git", *args],
        cwd=str(cwd),
        check=True,
        capture_output=True,
        text=True,
        encoding="utf-8",
    )
    return proc.stdout.strip()


def export_clean_repo(source: Path, dest: Path, message: str, author_name: str, author_email: str) -> dict:
    source = source.resolve()
    dest = dest.resolve()
    if dest == source or source in dest.parents:
        raise ValueError("Destination must be outside the source repository")

    version = (source / "VERSION").read_text(encoding="utf-8").strip()
    head_sha = run_git(source, "rev-parse", "HEAD")

    if dest.exists():
        if dest.is_symlink():
            raise ValueError(f"Refusing to overwrite symlink: {dest}")
        shutil.rmtree(dest, onexc=_remove_readonly)
    dest.mkdir(parents=True, exist_ok=True)

    with tempfile.TemporaryDirectory(prefix="nisoo-public-export-") as tmpdir:
        tar_path = Path(tmpdir) / "head.tar"
        subprocess.run(
            ["git", "archive", "--format=tar", "--output", str(tar_path), "HEAD"],
            cwd=str(source),
            check=True,
        )
        with tarfile.open(tar_path, "r") as tf:
            tf.extractall(dest, filter="data")

    for forbidden in FORBIDDEN_PATHS:
        candidate = dest / forbidden
        if candidate.exists():
            raise RuntimeError(f"Forbidden path exported into public tree: {forbidden}")

    run_git(dest, "init", "-b", "main")
    run_git(dest, "config", "user.name", author_name)
    run_git(dest, "config", "user.email", author_email)
    run_git(dest, "add", "-A")
    run_git(dest, "commit", "-m", message.format(version=version))

    commit_count = int(run_git(dest, "rev-list", "--count", "HEAD"))
    public_sha = run_git(dest, "rev-parse", "HEAD")
    tracked_files = len(run_git(dest, "ls-files").splitlines())
    return {
        "sourceHead": head_sha,
        "version": version,
        "dest": str(dest),
        "publicHead": public_sha,
        "commitCount": commit_count,
        "trackedFiles": tracked_files,
    }


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description="Create a clean single-commit public Git repository from HEAD.")
    parser.add_argument("--source", default=str(Path(__file__).resolve().parents[1]), help="Source Git repo root")
    parser.add_argument("--out", required=True, help="Target clean repository path")
    parser.add_argument("--message", default="feat: Nisoo v{version} initial open-source release", help="Root commit message")
    parser.add_argument("--author-name", default="ohlao", help="Git author name for root commit")
    parser.add_argument("--author-email", default="ohlao@users.noreply.github.com", help="Git author email for root commit")
    args = parser.parse_args(argv)

    result = export_clean_repo(Path(args.source), Path(args.out), args.message, args.author_name, args.author_email)
    print(
        f"PUBLIC_REPO_READY version={result['version']} commits={result['commitCount']} "
        f"files={result['trackedFiles']} publicHead={result['publicHead']} dest={result['dest']}"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
