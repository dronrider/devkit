#!/usr/bin/env python3
"""Run the real taskctl and record wait4 counters without recording arguments."""
import json
import os
import signal
import subprocess
import sys
import time


STAGES = {"board", "archive", "edges", "board_times", "stage_view", "render", "lock_wait", "lock_held",
          "docs_before", "docs_after", "git", "queue", "server", "transfer", "browser"}


def delay_setting(value):
    if not value:
        return "", 0
    parts = value.split("=")
    if len(parts) != 2 or not all(parts):
        raise ValueError("DEVKIT_PERF_DELAY: укажите этап=миллисекунды")
    name, number = parts
    if name not in STAGES:
        raise ValueError("DEVKIT_PERF_DELAY: неизвестный этап; выберите этап из описания стенда")
    digits = number[1:] if number.startswith(("+", "-")) else number
    if not digits or any(char < "0" or char > "9" for char in digits):
        raise ValueError("DEVKIT_PERF_DELAY: укажите число миллисекунд от 0 до 30000")
    normalized = digits.lstrip("0") or "0"
    if len(normalized) > 5:
        raise ValueError("DEVKIT_PERF_DELAY: укажите число миллисекунд от 0 до 30000")
    millis = int(("-" if number.startswith("-") else "") + normalized)
    if millis < 0 or millis > 30000:
        raise ValueError("DEVKIT_PERF_DELAY: укажите число миллисекунд от 0 до 30000")
    return name, millis

def run(args, binary_var="DK1879_TASKCTL_REAL", log_var="DK1879_RESOURCE_LOG", delay_stage=""):
    started = time.time_ns()
    target = os.environ.get("DEVKIT_PERF_TARGET") in args
    try:
        name, millis = delay_setting(os.environ.get("DEVKIT_PERF_DELAY", "")) if os.environ.get("DEVKIT_PERF_TRACE") else ("", 0)
    except ValueError as err:
        print(err, file=sys.stderr)
        return 2
    injected = 0
    if target and delay_stage and name == delay_stage:
        delay_start = time.time_ns()
        time.sleep(millis / 1000)
        injected = time.time_ns() - delay_start
    child = subprocess.Popen([os.environ[binary_var], *args])
    def forward(signum, _frame):
        try:
            child.send_signal(signum)
        except ProcessLookupError:
            pass
    signal.signal(signal.SIGTERM, forward)
    signal.signal(signal.SIGINT, forward)
    _, status, usage = os.wait4(child.pid, 0)
    child.returncode = os.waitstatus_to_exitcode(status)
    record = {"target": target,
              "pid": child.pid, "injected_ns": injected, "start_ns": started, "end_ns": time.time_ns(),
              "max_rss_bytes": usage.ru_maxrss, "input_blocks": usage.ru_inblock,
              "exit_code": child.returncode}
    line = (json.dumps(record, separators=(",", ":")) + "\n").encode()
    fd = os.open(os.environ[log_var], os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600)
    try:
        if os.write(fd, line) != len(line):
            raise OSError("short write")
    finally:
        os.close(fd)
    return child.returncode


if __name__ == "__main__":
    sys.exit(run(sys.argv[1:]))
