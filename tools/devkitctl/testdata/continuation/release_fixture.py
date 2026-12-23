#!/usr/bin/env python3
"""Independent local observation of Git acceptance, release and verification."""

import argparse
import json
import os
import sqlite3
import subprocess
import sys


def connect(root):
    return sqlite3.connect(root / "events.sqlite", timeout=10)


def prepare(root):
    with connect(root) as db:
        db.execute("CREATE TABLE events (id INTEGER PRIMARY KEY, kind TEXT, data TEXT)")


def record(root, kind, **data):
    with connect(root) as db:
        db.execute("INSERT INTO events(kind, data) VALUES (?, ?)", (kind, json.dumps(data)))


def events(root):
    with connect(root) as db:
        return [{"event": kind, **json.loads(data)}
                for kind, data in db.execute("SELECT kind, data FROM events ORDER BY id")]


def git(repo, *args):
    return subprocess.check_output(["git", "-C", str(repo), *args], text=True).strip()


def receive(root, lines):
    origin = root / "origin.git"
    for line in lines:
        old, new, ref = line.split()
        if ref != "refs/heads/main" or set(new) == {"0"}:
            continue
        commits = git(origin, "rev-list", "--reverse", f"{old}..{new}").splitlines()
        changes = {name for sha in commits
                   for name in git(origin, "diff-tree", "--no-commit-id", "--name-only", "-r",
                                   f"{sha}^", sha).splitlines()}
        apps = ["demo"] if any(path.startswith("apps/demo/") for path in changes) else []
        record(root, "publication", base_sha=old, published_sha=new, ref=ref, commits=commits, apps=apps)
        if apps:
            record(root, "launch", published_sha=new, app="demo")


def check(root, op, sha):
    if op == "probe" and git(os.getcwd(), "rev-parse", "HEAD") != sha:
        raise RuntimeError("deploy_check was called in the wrong checkout")
    launch = any(row["event"] == "launch" and row["published_sha"] == sha for row in events(root))
    result = dict(published_sha=sha, actual_sha=sha if launch else None, app="demo",
                  state="success" if launch else "pending",
                  reason="same SHA" if launch else "release not started")
    if op == "verify":
        version = git(root / "origin.git", "show", f"{sha}:apps/demo/version.txt")
        if version != "release candidate":
            raise RuntimeError(f"published application version is {version!r}")
        record(root, "verification", task_id="XR-005", scenario="local-version", **result)
    else:
        record(root, "probe", **result)
    print(json.dumps(result, ensure_ascii=False))
    return 0 if launch else 10


def main():
    from pathlib import Path

    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=Path)
    parser.add_argument("op", choices=("receive", "probe", "verify", "duplicate-launch"))
    args = parser.parse_args()
    if args.op == "receive":
        receive(args.root, sys.stdin)
        return 0
    if args.op == "duplicate-launch":
        (args.root / "duplicate-launch").touch()
        return 1
    sha = os.environ["DEVKIT_PUBLISHED_SHA" if args.op == "probe" else "MATRIX_VERIFY_SHA"]
    return check(args.root, args.op, sha)


if __name__ == "__main__":
    sys.exit(main())
