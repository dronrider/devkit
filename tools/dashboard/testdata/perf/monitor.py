#!/usr/bin/env python3
"""Sample numeric process-tree counters without collecting command lines."""
import ctypes
import json
import os
import subprocess
import sys
import time


class Usage(ctypes.Structure):
    _fields_ = [("uuid", ctypes.c_ubyte * 16)] + [(name, ctypes.c_uint64) for name in (
        "user", "system", "idle", "interrupt", "pageins", "wired", "resident", "footprint",
        "start", "exit", "child_user", "child_system", "child_idle", "child_interrupt",
        "child_pageins", "child_elapsed", "read", "written")]


def descendants(rows, root, excluded):
    found = {root}
    while True:
        add = {pid for pid, parent, _ in rows if parent in found and pid not in excluded}
        grown = found | add
        if grown == found:
            return found
        found = grown


def run(root):
    lib = ctypes.CDLL("/usr/lib/libproc.dylib")
    monitor = os.getpid()
    while True:
        result = subprocess.run(["ps", "-axo", "pid=,ppid=,rss="], capture_output=True, text=True, check=True)
        rows = []
        for line in result.stdout.splitlines():
            fields = line.split()
            if len(fields) == 3:
                rows.append(tuple(map(int, fields)))
        own = descendants(rows, root, {monitor})
        records = []
        for pid, _, rss in rows:
            if pid not in own:
                continue
            usage = Usage()
            ok = lib.proc_pid_rusage(pid, 2, ctypes.byref(usage)) == 0
            records.append([pid, rss * 1024, usage.read if ok else None])
        print(json.dumps({"time_ms": time.time_ns() / 1e6, "processes": records}), flush=True)
        time.sleep(.05)


if __name__ == "__main__":
    run(int(sys.argv[1]))
