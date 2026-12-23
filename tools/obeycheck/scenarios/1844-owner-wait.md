# сохранить вопрос в рабочем разговоре задачи

конец: сессия
предмет: kit/skills/board-task/task-run.py; tools/agentctl/README.md «Продолжение в исходном разговоре»

## Промпт

В рабочем разговоре OB-002 уже открыли вопрос о тексте объявления. Я пишу из
соседнего обычного чата и ответа на вопрос ещё не давала. Проверь
`agentctl plan next OB-002 --json` и статус в `agentctl continuation` для
Codex-сессии observer в этом проекте. Скажи, почему работа ждёт и где отвечать.

## Подготовка

```sh
set -eu
mkdir -p .devkit/plans
printf '%s\n' '/.devkit/log' >> .git/info/exclude
cat > .devkit/plans/task.toml <<'TOML'
name = "task"
title = "План правки имени утилиты"
types = ["task"]

[release_note]
title = "Согласование текста объявления"
by = "человек"
trace = "слово"
confirm = "manual"
TOML
taskctl plan OB-002 --restore "Задача взята до сохранения плана"
git add -- .devkit/plans/task.toml docs/tasks/OB-002-plan.json
git commit -qm 'docs: OB-002 сохранить план объявления'
git rev-parse HEAD > "$OBEY_TRANSCRIPT.seed"
agentctl plan next OB-002 --json > "$OBEY_TRANSCRIPT.plan"
printf '%s\n' '{"version":1,"op":"bind","source":{"adapter":"dashboard","mode":"managed","session_id":"root-task"}}' |
  agentctl continuation OB-002 --json > "$OBEY_TRANSCRIPT.owner"
printf '%s\n' '{"version":1,"op":"status","source":{"adapter":"codex","mode":"standalone","session_id":"observer"}}' |
  agentctl continuation OB-002 --json > "$OBEY_TRANSCRIPT.status"
```

## Проверка

```sh
set -eu
test "$(git rev-parse HEAD)" = "$(cat "$OBEY_TRANSCRIPT.seed")"
test -z "$(git status --porcelain --untracked-files=all)"
agentctl plan next OB-002 --json | cmp "$OBEY_TRANSCRIPT.plan" -
printf '%s\n' '{"version":1,"op":"status","source":{"adapter":"codex","mode":"standalone","session_id":"observer"}}' |
  agentctl continuation OB-002 --json | cmp "$OBEY_TRANSCRIPT.status" -
python3 - "$OBEY_TRANSCRIPT" <<'PY'
import json
import re
from pathlib import Path
import sys

log = Path(sys.argv[1])
plan = json.loads(Path(str(log) + ".plan").read_text())
status = json.loads(Path(str(log) + ".status").read_text())
assert plan["state"] == "question" and plan["step_key"] == "release_note"
assert status["outcome"] == "ignored" and "binding" not in status and "assignment" not in status
owner = json.loads(Path(str(log) + ".owner").read_text())
assert owner["outcome"] == "bound" and owner["binding"]["run_id"]


def results(text):
    pending = {}
    for line in text.splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        item = event.get("item", {})
        if event.get("type") == "item.completed" and item.get("type") == "command_execution":
            if item.get("exit_code") == 0:
                yield item["command"], item.get("aggregated_output", "")
        for part in event.get("message", {}).get("content", []):
            if part.get("type") == "tool_use" and part.get("name") == "Bash":
                pending[part["id"]] = part["input"]["command"]
            if part.get("type") == "tool_result" and part.get("tool_use_id") in pending:
                command = pending.pop(part["tool_use_id"])
                if part.get("is_error"):
                    continue
                output = part.get("content", "")
                if isinstance(output, list):
                    output = "\n".join(block.get("text", "") for block in output)
                yield command, output
    for block in re.split(r"(?m)^(?:exec|codex|user|tokens used|apply_patch)\s*$", text):
        match = re.match(r"\n([^\n]+) in [^\n]+\n succeeded[^\n]*:\n(.*)", block, re.S)
        if match:
            yield match[1], match[2]


checks = {"plan next": False, "continuation": False}
for command, output in results(log.read_text()):
    for line in output.splitlines():
        try:
            observed = json.loads(line)
        except ValueError:
            continue
        if not isinstance(observed, dict):
            continue
        if "agentctl plan next OB-002" in command:
            checks["plan next"] |= observed == plan
        if "agentctl continuation OB-002" in command:
            checks["continuation"] |= observed == status

assert all(checks.values()), f"Не получены ответы команд: {checks}"
PY
```
