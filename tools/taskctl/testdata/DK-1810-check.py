#!/usr/bin/env python3
"""Проверка подготовки разбора установленным taskctl на временной доске."""

import json
from pathlib import Path
import runpy
import subprocess
import tempfile


shared = runpy.run_path(str(Path(__file__).with_name("DK-1772-check.py")))
Board = shared["Board"]
TASK_BODY = shared["TASK_BODY"].replace(
    "Исправление меняет один экран синтетического проекта.",
    "Нужно узнать возможности сервера.",
)
NONE = """## Проектирование UI

```json
{"version":1,"role":"none","reason":"Проверяем возможности сервера","verification":"Сверить ответы сервера"}
```

"""


def check(board):
    board.activate()
    draft = board.run("taskctl", "draft", "--prio", "mid", "Проверить возможности двух серверов")
    source = draft.split(":", 1)[0]
    view = json.loads(board.run("taskctl", "draft", "prepared", source))
    classified = TASK_BODY.replace("## DoD", NONE + "## DoD")
    proposals = [
        {"id": key, "revision": 1, "outcome": "add", "title": title, "text": text,
         "board_type": "task", "rank": "0+1+1+0+1", "size": "S", "accept": "agent"}
        for key, title, text in [
            ("first", "Проверка первого сервера", classified),
            ("second", "Проверка второго сервера", TASK_BODY),
        ]
    ]

    def request(*args, payload, refusal=None):
        result = subprocess.run(("taskctl", "draft", "prepared", *args),
                                cwd=board.root, env=board.env, input=json.dumps(payload),
                                text=True, capture_output=True, timeout=30)
        output = result.stdout + result.stderr
        if refusal is not None:
            assert result.returncode and all(part in output for part in refusal), output
            return None
        assert result.returncode == 0, output
        return json.loads(result.stdout)

    def save(snapshot, proposals, complete, refusal=None):
        return request("save", source, "--base", snapshot, refusal=refusal,
                       payload={"proposals": proposals, "complete": complete})

    partial = save(view["snapshot"], proposals, False)
    assert not partial["ready"], partial
    first, second = (partial["assigned"][item["id"]] for item in proposals)
    save(partial["snapshot"], [], True, refusal=("Проектирование UI", second))
    unchanged = json.loads(board.run("taskctl", "draft", "prepared", source))
    assert unchanged["snapshot"] == partial["snapshot"], unchanged
    assert not list((board.root / "docs/tasks").glob("XR-*.md"))

    updated = dict(proposals[1], id=second, revision=2, text=classified)
    ready = save(partial["snapshot"], [updated], True)
    assert ready["ready"], ready
    request("confirm", payload={
        "snapshots": [{"source": source, "digest": ready["basis"],
                       "revision": ready["state"]["pack_revision"]}],
        "decisions": [{"source": source, "proposal": task, "revision": revision, "action": "accept"}
                      for task, revision in ((first, 1), (second, 2))],
    })
    for task in (first, second):
        board.check(task, "ready", "no-ui")
    print(f"{source}: частичный разбор сохранён, без классификации не завершён, обе карточки подтверждены")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        check(Board(Path(directory)))
