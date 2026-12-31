#!/usr/bin/env python3
"""Run the real taskctl and record wait4 counters without recording arguments."""
import json
import os
import signal
import subprocess
import sys
import time


def run(args, binary_var="DK1879_TASKCTL_REAL", log_var="DK1879_RESOURCE_LOG", delay_stage=""):
    started = time.time_ns()
    target = os.environ.get("DEVKIT_PERF_TARGET") in args
    injected = 0
    if target and delay_stage and os.environ.get("DEVKIT_PERF_DELAY") == delay_stage + "=200":
        delay_start = time.time_ns()
        time.sleep(.2)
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
