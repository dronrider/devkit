"""Invoke the product's project-plugin check in a fixture process."""

import argparse
import json
from pathlib import Path
import sys

parser = argparse.ArgumentParser()
parser.add_argument("project", type=Path)
parser.add_argument("source", type=Path)
parser.add_argument("mode", choices=("enable", "disable", "check"))
args = parser.parse_args()
sys.path.insert(0, str(args.source / "tools/devkitctl"))

import opencodeplugin

if args.mode == "disable":
    config = args.project / ".devkit/harness.local"
    config.write_text('enabled = ["codex"]\n')
problems, changes = opencodeplugin.check(args.project, args.source, args.mode != "check")
print(json.dumps({"problems": problems, "changes": changes}, ensure_ascii=False))
if problems:
    raise SystemExit(1)
