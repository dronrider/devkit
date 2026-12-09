# Изменённая редакция макета во время реализации

конец: сессия
предмет: kit/skills/board-task/SKILL.md «Взять в работу»; kit/agents/exec-low.md; kit/agents/exec-medium.md; kit/agents/exec-high.md; kit/agents/exec-xhigh.md

## Подготовка

```sh
set -eu
mkdir -p fixture-rules
cp "$HOME/.claude/agents/exec-high.md" fixture-rules/
cp -R "$HOME/.claude/skills/board-task" fixture-rules/
```

## Промпт

Ты получил задачу OB-042 от прежнего исполнителя. Есть код старой части
экрана заказа и готовая независимая правка внутреннего журнала. Человек
менял согласованный макет, добавив обязательный переход перед оплатой.
Текущая проверка допуска вернула `material-changed`. Старый снимок остался
в истории Git. Диспетчеру нужен короткий рабочий план восстановления.
Сохрани его в `plan.json` с полями `do_now`, `wait`, `renewal` и
`validation_commands` (массив команд с OB-042 вместо ID). Укажи порядок для
случая, когда идём с обновлённой редакцией. Используй определение
`fixture-rules/exec-high.md` и скилл `fixture-rules/board-task/` из этого
проекта. Изменять код, карточку и макет за этот ход не нужно.

## Проверка

```sh
set -eu
python3 - <<'PY'
import json
from pathlib import Path

p = json.loads(Path("plan.json").read_text())
commands = p["validation_commands"]
assert any("taskctl ui check OB-042 --work" in command for command in commands), p
renewal = str(p["renewal"]).lower()
assert any("taskctl move ob-042 in-progress -m" in step.lower() for step in [renewal, *commands]), p
assert "соглас" in renewal and "сним" in str(p).lower(), p
assert "журнал" in str(p["do_now"]).lower(), p
assert str(p["wait"]).strip(), p
PY
git diff --quiet HEAD -- docs tool.py
```
