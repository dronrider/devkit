#!/usr/bin/env python3
"""Sum explicit Codex per-response usage from the rollouts of one trial."""

import argparse
from collections import Counter
from fractions import Fraction
import json
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("rollout", nargs="+", type=Path)
    args = parser.parse_args()
    records = {}
    models = Counter()
    threads = set()
    for path in args.rollout:
        with path.open(encoding="utf-8") as stream:
            for line_number, line in enumerate(stream, 1):
                if "token_usage_record" not in line:
                    continue
                row = json.loads(line)
                payload = row.get("payload", {})
                if row.get("type") != "token_usage_record" and not (
                    row.get("type") == "event_msg"
                    and payload.get("type") == "token_usage_record"
                ):
                    continue
                where = f"{path.name}:{line_number}"
                response = payload.get("response_id")
                model = payload.get("model")
                thread = payload.get("thread_id")
                usage = payload.get("usage", {})
                keys = ("input_tokens", "cached_input_tokens", "output_tokens",
                        "reasoning_output_tokens", "total_tokens")
                if not all(isinstance(key, str) and key for key in (response, model, thread)):
                    parser.error(f"{where}: отсутствует идентификатор ответа, потока или модели")
                if any(type(usage.get(key)) is not int or usage[key] < 0 for key in keys):
                    parser.error(f"{where}: отсутствуют или неверны счётчики")
                entry = (model, *(usage[key] for key in keys))
                _, full_input, cached, output, reasoning, total = entry
                if cached > full_input or reasoning > output or total != full_input + output:
                    parser.error(f"{where}: несовместимые счётчики")
                threads.add(thread)
                if response in records:
                    if records[response] != entry:
                        parser.error(f"{where}: счётчики расходятся для {response}")
                    continue
                records[response] = entry
                models[model] += 1

    if not records:
        parser.error("нет отдельных записей token_usage_record")
    full_input = sum(entry[1] for entry in records.values())
    cached = sum(entry[2] for entry in records.values())
    output = sum(entry[3] for entry in records.values())
    reasoning = sum(entry[4] for entry in records.values())
    fresh = full_input - cached
    cost = fresh + Fraction(cached, 10) + 5 * output
    print(json.dumps({
        "responses": len(records),
        "threads_with_usage": len(threads),
        "responses_by_model": dict(models),
        "full_input": full_input,
        "fresh_input": fresh,
        "cached_input": cached,
        "output_including_reasoning": output,
        "reasoning_in_output": reasoning,
        "input_plus_output": full_input + output,
        "cost_times_ten": int(cost * 10),
    }, ensure_ascii=False, indent=2, sort_keys=True))


if __name__ == "__main__":
    main()
