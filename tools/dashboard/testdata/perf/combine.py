#!/usr/bin/env python3
"""Combine per-scenario numeric summaries and compare complete runs."""
import argparse
import json
import math
import re

from perf_report import ALLOWED, DIMENSIONS, METRICS, compare, coverage


def read_groups(paths):
    groups, versions, hashes, seen = [], set(), set(), set()
    for path in paths:
        with open(path, encoding="utf-8") as source:
            data = json.load(source)
        version = data["version"]
        if not isinstance(version, str) or not re.fullmatch(r"[0-9a-f]{40,64}", version):
            raise ValueError("invalid version")
        versions.add(version)
        if data.get("prefill_messages") != 0:
            raise ValueError("prefilled chat is only for a control run")
        stand_hash = data["stand_hash"]
        if not isinstance(stand_hash, str) or not re.fullmatch(r"[0-9a-f]{64}", stand_hash):
            raise ValueError("invalid stand hash")
        hashes.add(stand_hash)
        key = tuple(data[name] for name in DIMENSIONS)
        if key in seen or any(value not in allowed for value, allowed in zip(key, ALLOWED)):
            raise ValueError("invalid group")
        seen.add(key)
        item = dict(zip(DIMENSIONS, key))
        for name in ("count", "errors", "incomplete", "setup_errors", "machine_load_1m_start", "machine_load_1m_end"):
            value = data[name]
            if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value) or value < 0:
                raise ValueError("invalid group count")
            item[name] = value
        item["metrics"] = {}
        for name, stats in data["metrics"].items():
            if name not in METRICS:
                raise ValueError("invalid metric")
            cleaned = {}
            for field in ("count", "p50", "p95", "max"):
                value = stats[field]
                if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value) or value < 0:
                    raise ValueError("invalid metric value")
                cleaned[field] = value
            item["metrics"][name] = cleaned
        groups.append(item)
    if len(versions) != 1 or len(hashes) != 1:
        raise ValueError("different versions or stand in one run")
    groups.sort(key=lambda item: tuple(item[name] for name in DIMENSIONS))
    return {"version": versions.pop(), "stand_hash": hashes.pop(), "stand": {"projects": 7, "documents": 2000,
            "writer_first_ms": 50, "writer_interval_ms": 250, "neighbor_delay_ms": 500, "monitor_interval_ms": 50},
            "groups": groups, "coverage": coverage(groups)}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("files", nargs="+")
    parser.add_argument("--compare")
    args = parser.parse_args()
    result = read_groups(args.files)
    if args.compare:
        with open(args.compare, encoding="utf-8") as source:
            baseline = json.load(source)
        if baseline["stand_hash"] != result["stand_hash"]:
            raise ValueError("stand differs from baseline")
        result["comparison"] = compare(baseline["groups"], result["groups"])
        version = baseline["version"]
        if not isinstance(version, str) or not re.fullmatch(r"[0-9a-f]{40,64}", version):
            raise ValueError("invalid baseline version")
        result["baseline_version"] = version
    print(json.dumps(result, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
