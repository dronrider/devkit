#!/bin/sh
set -eu
script_dir=$(python3 -c 'import os,sys; print(os.path.dirname(os.path.realpath(sys.argv[1])))' "$0")
if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  printf '%s\n' 'Использование: run_all.sh ОТЧЁТ [ИСХОДНЫЙ_ОТЧЁТ]' >&2
  exit 2
fi
output=$1
baseline=${2:-}
python3 "$script_dir/report_file.py" check "$output" "$baseline"
groups=$(mktemp -d "${TMPDIR:-/tmp}/dk1879-groups.XXXXXXXX")
trap 'rm -rf "$groups"' EXIT HUP INT TERM
for load in idle writer slow; do
  "$script_dir/run_set.sh" "$load" "$groups"
done
if [ -n "$baseline" ]; then
  python3 "$script_dir/report_file.py" write "$output" "$baseline" python3 "$script_dir/combine.py" --compare "$baseline" "$groups"/*.json
else
  python3 "$script_dir/report_file.py" write "$output" "$baseline" python3 "$script_dir/combine.py" "$groups"/*.json
fi
