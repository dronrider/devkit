#!/usr/bin/env python3
"""Measure real Git subprocesses in the isolated fixture."""
import sys

from taskctl_wrapper import run


if __name__ == "__main__":
    sys.exit(run(sys.argv[1:], "DK1879_GIT_REAL", "DK1879_GIT_LOG", "git"))
