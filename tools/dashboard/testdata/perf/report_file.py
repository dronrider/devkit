#!/usr/bin/env python3
"""Keep the previous report until a complete replacement is available."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def check_paths(output, baseline):
    if not baseline:
        return
    output, baseline = Path(output), Path(baseline)
    same = os.path.realpath(output) == os.path.realpath(baseline)
    if output.exists() and baseline.exists():
        same = same or os.path.samefile(output, baseline)
    if same:
        raise ValueError("Отчёт и исходный отчёт должны быть разными файлами")


def write_report(output, baseline, command):
    check_paths(output, baseline)
    output = Path(output)
    fd, name = tempfile.mkstemp(prefix=".dk1879-report-", dir=output.parent)
    try:
        with os.fdopen(fd, "wb") as target:
            result = subprocess.run(command, stdout=target, check=False)
        if result.returncode != 0:
            return result.returncode
        check_paths(output, baseline)
        os.replace(name, output)
        return 0
    finally:
        try:
            os.unlink(name)
        except FileNotFoundError:
            pass


def main(argv):
    if len(argv) < 3 or argv[0] not in {"check", "write"}:
        print("Использование: report_file.py check|write ОТЧЁТ ИСХОДНЫЙ [КОМАНДА...]", file=sys.stderr)
        return 2
    mode, output, baseline, *command = argv
    try:
        if mode == "check" and not command:
            check_paths(output, baseline)
            return 0
        if mode == "write" and command:
            return write_report(output, baseline, command)
    except ValueError as err:
        print(err, file=sys.stderr)
        return 2
    print("Не задана команда записи отчёта", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
