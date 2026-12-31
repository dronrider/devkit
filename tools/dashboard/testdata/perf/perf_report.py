#!/usr/bin/env python3
"""Aggregate numeric dashboard measurement records without retaining identifiers."""
import argparse
import json
import math
import re
import sys

METRICS = ("useful_ms", "elapsed_ms", "api_errors", "target_requests", "target_requests_before_ready", "target_pending", "writer_writes", "request_ms", "queue_ms", "lock_ms", "file_ms", "git_ms",
           "cli_ms", "server_ms", "target_server_ms", "transfer_ms", "target_transfer_ms", "longtask_ms",
           "processes", "read_bytes", "peak_bytes", "request_count", "cancelled_requests", "pending_requests",
           "observed_processes", "sampled_peak_bytes", "sampled_disk_read_bytes",
           "resource_samples", "resource_unreadable", "cli_board_ms", "cli_archive_ms",
           "cli_edges_ms", "cli_board_times_ms", "cli_stage_view_ms", "cli_render_ms",
           "cli_processes", "cli_known_read_bytes", "taskctl_peak_bytes", "taskctl_input_blocks",
           "git_processes", "git_injected_ms", "server_injected_ms", "transfer_injected_ms", "browser_injected_ms", "cli_lock_wait_ms", "cli_lock_held_ms", "cli_docs_before_ms", "cli_docs_after_ms") + tuple("cli_" + name + "_injected_ms" for name in ("board", "archive", "edges", "board_times", "stage_view", "render", "lock_wait", "lock_held", "docs_before", "docs_after"))
REQUIRED = ("useful_ms", "request_ms", "queue_ms", "lock_ms", "file_ms", "git_ms",
            "cli_ms", "server_ms", "transfer_ms", "longtask_ms", "processes", "read_bytes", "peak_bytes")
DIMENSIONS = ("scenario", "temperature", "load")
ALLOWED = ({"list", "task", "chat"}, {"cold", "warm"}, {"idle", "writer", "slow"})


def percentile(values, fraction):
    ordered = sorted(values)
    return ordered[max(0, math.ceil(len(ordered) * fraction) - 1)]


def aggregate(records):
    groups = {}
    for record in records:
        key = tuple(record[name] for name in DIMENSIONS)
        if any(value not in allowed for value, allowed in zip(key, ALLOWED)):
            raise ValueError("invalid measurement dimensions")
        group = groups.setdefault(key, {"count": 0, "errors": 0, "values": {}})
        group["count"] += 1
        group["errors"] += bool(record.get("error"))
        for metric in METRICS:
            value = record.get(metric)
            if value is not None:
                if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value) or value < 0:
                    raise ValueError("invalid measurement: " + metric)
                group["values"].setdefault(metric, []).append(value)
    result = []
    for key, group in sorted(groups.items()):
        item = dict(zip(DIMENSIONS, key))
        item.update(count=group["count"], errors=group["errors"], metrics={})
        for metric, values in group["values"].items():
            item["metrics"][metric] = {"count": len(values), "p50": percentile(values, .5),
                                       "p95": percentile(values, .95), "max": max(values)}
        result.append(item)
    return result


def coverage(groups):
    expected = {(scenario, temperature, load) for scenario in ALLOWED[0]
                for temperature in ALLOWED[1] for load in ALLOWED[2]}
    found = {tuple(item[name] for name in DIMENSIONS): item for item in groups}
    return {"expected_groups": len(expected), "present_groups": len(found),
            "complete": set(found) == expected and all(
                item["count"] >= 30 and all(
                    metric in item["metrics"] and item["metrics"][metric]["count"] == item["count"]
                    for metric in REQUIRED) for item in found.values())}


def compare(before, after):
    def keyed(groups):
        indexed = {}
        for item in groups:
            key = tuple(item[name] for name in DIMENSIONS)
            if any(value not in allowed for value, allowed in zip(key, ALLOWED)) or key in indexed:
                raise ValueError("invalid comparison groups")
            if any(name not in METRICS for name in item["metrics"]):
                raise ValueError("invalid comparison metric")
            indexed[key] = item
        return indexed
    old, new = keyed(before), keyed(after)
    if old.keys() != new.keys():
        raise ValueError("measurement groups differ")
    result = []
    for key in sorted(old):
        item = dict(zip(DIMENSIONS, key))
        errors = (old[key]["errors"], new[key]["errors"])
        if any(isinstance(value, bool) or not isinstance(value, int) or value < 0 for value in errors):
            raise ValueError("invalid comparison errors")
        item["errors"] = {"before": errors[0], "after": errors[1]}
        counts = (old[key]["count"], new[key]["count"])
        if any(isinstance(value, bool) or not isinstance(value, int) or value < 0 for value in counts):
            raise ValueError("invalid comparison counts")
        item["count"] = {"before": counts[0], "after": counts[1]}
        item["metrics"] = {}
        for name in sorted(old[key]["metrics"].keys() | new[key]["metrics"].keys()):
            def safe_stats(stats):
                if stats is None:
                    return None
                clean = {}
                for field in ("count", "p50", "p95", "max"):
                    value = stats[field]
                    if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value) or value < 0:
                        raise ValueError("invalid comparison value")
                    clean[field] = value
                return clean
            item["metrics"][name] = {"before": safe_stats(old[key]["metrics"].get(name)),
                                     "after": safe_stats(new[key]["metrics"].get(name))}
        result.append(item)
    return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("input", help="JSON с массивом records и метаданными")
    parser.add_argument("--compare", help="JSON с исходными агрегатами")
    args = parser.parse_args()
    with open(args.input, encoding="utf-8") as source:
        data = json.load(source)
    version = data["version"]
    if not isinstance(version, str) or not re.fullmatch(r"[0-9a-f]{40,64}", version):
        raise ValueError("version must be a commit hash")
    load = data["load"]
    if not isinstance(load, (int, float)) or isinstance(load, bool) or not math.isfinite(load) or load < 0:
        raise ValueError("load must be a nonnegative number")
    output = {"version": version, "load": load, "groups": aggregate(data["records"])}
    output["coverage"] = coverage(output["groups"])
    if args.compare:
        with open(args.compare, encoding="utf-8") as source:
            baseline = json.load(source)
        output["comparison"] = compare(baseline["groups"], output["groups"])
    json.dump(output, sys.stdout, ensure_ascii=False, indent=2)
    print()


if __name__ == "__main__":
    main()
