#!/bin/sh
set -eu
script_dir=$(python3 -c 'import os,sys; print(os.path.dirname(os.path.realpath(sys.argv[1])))' "$0")
tmp=$(mktemp -d "${TMPDIR:-/tmp}/dk1879-delay.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
for stage in board archive edges board_times stage_view render lock_wait lock_held docs_before docs_after git; do
  printf '%s\n' "$stage" >&2
  DK1879_LOAD=idle DK1879_SCENARIO=task DK1879_TEMP=cold DK1879_COUNT=1 DK1879_DELAY_STAGE=$stage "$script_dir/run.sh" > "$tmp/$stage.json"
  python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); name="git_ms" if sys.argv[2]=="git" else "cli_"+sys.argv[2]+"_ms"; v=d["metrics"][name]["max"]; assert d["errors"]==0 and v>=200, (sys.argv[2],v)' "$tmp/$stage.json" "$stage"
done
python3 -c 'import json,pathlib,sys; root=pathlib.Path(sys.argv[1]); print(json.dumps({p.stem:json.loads(p.read_text())["metrics"]["git_ms" if p.stem=="git" else "cli_"+p.stem+"_ms"]["max"] for p in sorted(root.glob("*.json"))}))' "$tmp"
