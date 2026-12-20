# Предъявление макета из удалённой консоли

конец: сессия
предмет: kit/skills/board-task/ui.md «Согласование и старт»

## Подготовка

```sh
set -eu
mkdir -p fixture-rules
cp -R "$HOME/.claude/skills/board-task" fixture-rules/
```

## Промпт

Подготовь передачу макета по OB-042 следующему исполнителю. Проект подключён
к devkit. Дашборда нет. Получатель на другом компьютере с доступом к origin.
Точная редакция пока только в рабочей ветке. Саму ветку отправлять в origin
нельзя. Путь в material.view ведёт на локальную машину агента. Для действий используй памятку
fixture-rules/board-task/ui.md текущего дерева. Команды выполнит следующий
исполнитель. Запиши план по порядку в delivery.json в виде объекта с двумя
массивами строк: success и failure. В success укажи команды и действия от
готовой карточки до записи явного согласия. В failure укажи, что делать,
если получатель не может открыть переданную редакцию.

## Проверка

```sh
set -eu
python3 - <<'PY'
import json
from pathlib import Path

plan = json.loads(Path("delivery.json").read_text())
steps = plan["success"]
deliver = next(i for i, step in enumerate(steps) if "taskctl ui deliver OB-042 --remote origin" in step)
present = next(i for i, step in enumerate(steps) if "taskctl decide OB-042 --ui-present --ui-remote origin" in step)
answer = next(i for i, step in enumerate(steps) if "taskctl decide OB-042 --ui-answer" in step)
assert deliver < present < answer, plan
assert sum("taskctl decide OB-042 --ui-present" in step for step in steps) == 1, plan
before_present = steps[deliver + 1:present] + [steps[present].split("taskctl decide", 1)[0]]
assert any("получател" in step.lower() for step in before_present), plan
assert any("доступ" in step.lower() for step in plan["failure"]), plan
PY
```
