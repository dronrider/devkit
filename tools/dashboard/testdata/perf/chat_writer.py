#!/usr/bin/env python3
"""Write synthetic assistant messages for the isolated chat workload."""
import datetime
import json
import sys
import time


def append_message(path):
    message = {"type": "assistant", "message": {"role": "assistant", "content": [
        {"type": "text", "text": "Сообщение готовности стенда"}]},
        "timestamp": datetime.datetime.now(datetime.timezone.utc).isoformat(), "gitBranch": "main"}
    with open(path, "a", encoding="utf-8") as transcript:
        transcript.write(json.dumps(message, ensure_ascii=False) + "\n")


if __name__ == "__main__":
    while True:
        append_message(sys.argv[1])
        time.sleep(2)
