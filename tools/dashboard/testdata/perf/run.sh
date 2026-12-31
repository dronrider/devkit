#!/bin/sh
set -eu
script_dir=$(python3 -c 'import os,sys; print(os.path.dirname(os.path.realpath(sys.argv[1])))' "$0")
repo=$(python3 -c 'import os,sys; print(os.path.realpath(os.path.join(sys.argv[1], "../../../..")))' "$script_dir")
if ! git -C "$repo" diff --quiet HEAD --; then
    printf '%s\n' 'Изменения исходников не зафиксированы: версия замера неоднозначна.' >&2
    exit 1
  fi
untracked=$(git -C "$repo" ls-files --others --exclude-standard | python3 -c 'import sys; print("".join(x for x in sys.stdin if x.rstrip().endswith((".go", ".py", ".mjs", ".sh"))),end="")')
if [ -n "$untracked" ]; then
    printf '%s\n' 'Есть незафиксированные исходники: версия замера неоднозначна.' >&2
    exit 1
fi
stand=$(mktemp -d "${TMPDIR:-/tmp}/dk1879.XXXXXXXX")
trap 'if [ -n "${DK1879_TMUX_BIN:-}" ]; then "$DK1879_TMUX_BIN" -f /dev/null -S "$stand/tmux.sock" kill-server 2>/dev/null || :; fi; rm -rf "$stand"' EXIT HUP INT TERM
python3 "$script_dir/fixture.py" "$stand/home"
DK1879_TMUX_BIN=$(command -v tmux)
DK1879_TMUX_SOCKET="$stand/tmux.sock"
export DK1879_TMUX_BIN DK1879_TMUX_SOCKET
mkdir "$stand/bin"
cat > "$stand/bin/tmux" <<'EOF'
#!/bin/sh
exec "$DK1879_TMUX_BIN" -f /dev/null -S "$DK1879_TMUX_SOCKET" "$@"
EOF
chmod +x "$stand/bin/tmux"
PATH="$stand/bin:$PATH"
export PATH
transcript=$(python3 -c 'import pathlib,sys; print(next(pathlib.Path(sys.argv[1]).glob("*/perf-chat.jsonl")))' "$stand/home/.claude/projects")
if [ "${DK1879_PREFILL_CHAT:-0}" != 0 ]; then
  PYTHONPATH="$script_dir" python3 -c 'import sys; from chat_writer import append_message; n=int(sys.argv[2]); assert 0 <= n <= 1000; [append_message(sys.argv[1]) for _ in range(n)]' "$transcript" "$DK1879_PREFILL_CHAT"
fi
tmux new-session -d -s chat-dk1879 python3 "$script_dir/chat_writer.py" "$transcript"
(cd "$repo/tools/taskctl" && GOWORK=off go build -o "$stand/taskctl" .)
: "${DK1879_NODE_MODULES:=$HOME/.devkit/pw-runtime/node_modules}"
: "${DASHBOARD_CHROME:=$(python3 -c 'import glob,os; a=glob.glob(os.path.expanduser("~/Library/Caches/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-*/chrome-headless-shell")); print(sorted(a)[-1] if a else "")')}"
DK1879_VERSION=$(git -C "$repo" rev-parse HEAD)
DK1879_STAND_HASH=$(python3 -c 'import hashlib,pathlib,sys; root=pathlib.Path(sys.argv[1]); names=["tools/dashboard/perfstand_test.go","tools/taskctl/perftrace.go","tools/dashboard/testdata/perf/run.sh","tools/dashboard/testdata/perf/run_all.sh","tools/dashboard/testdata/perf/run_set.sh","tools/dashboard/testdata/perf/delay_check.sh","tools/dashboard/testdata/perf/combine.py","tools/dashboard/testdata/perf/report_file.py","tools/dashboard/testdata/perf/perf_report.py","tools/dashboard/testdata/perf/fixture.py","tools/dashboard/testdata/perf/chat_writer.py","tools/dashboard/testdata/perf/browser.mjs","tools/dashboard/testdata/perf/monitor.py","tools/dashboard/testdata/perf/taskctl_wrapper.py","tools/dashboard/testdata/perf/git_wrapper.py"]; h=hashlib.sha256(); [(h.update(name.encode()),h.update((root/name).read_bytes())) for name in names]; print(h.hexdigest())' "$repo")
DK1879_GIT_REAL=$(command -v git)
DK1879_GIT_LOG="$stand/home/git-processes.jsonl"
DK1879_GIT_WRAPPER="$script_dir/git_wrapper.py"
export DK1879_GIT_REAL DK1879_GIT_LOG DK1879_GIT_WRAPPER
cat > "$stand/bin/git" <<'EOF'
#!/bin/sh
exec python3 "$DK1879_GIT_WRAPPER" "$@"
EOF
chmod +x "$stand/bin/git"
DK1879_TASKCTL_REAL="$stand/taskctl"
DK1879_RESOURCE_LOG="$stand/home/processes.jsonl"
export DK1879_NODE_MODULES DASHBOARD_CHROME DK1879_VERSION DK1879_STAND_HASH DK1879_TASKCTL_REAL DK1879_RESOURCE_LOG
unset DEVKIT_PERF_DELAY
if [ -n "${DK1879_DELAY_STAGE:-}" ]; then
  DEVKIT_PERF_DELAY="$DK1879_DELAY_STAGE=200"
  export DEVKIT_PERF_DELAY
fi
if DK1879_HOME="$stand/home" DK1879_TASKCTL="$script_dir/taskctl_wrapper.py" devkitctl test "$repo/tools/dashboard" -run '^TestPerfStandBrowser$' -v > "$stand/test.log" 2>&1; then
  python3 -c 'import json,sys; lines=open(sys.argv[1],encoding="utf-8").read().splitlines(); items=[line.split("браузерный стенд: ",1)[1] for line in lines if "браузерный стенд: {" in line]; assert len(items)==1; print(json.dumps(json.loads(items[0]),ensure_ascii=False))' "$stand/test.log"
else
  cat "$stand/test.log" >&2
  exit 1
fi
