# Груминг нового экрана, мелочи и внутренней правки

конец: сессия
предмет: kit/skills/board-groom/SKILL.md «Процедура»; kit/skills/goal-cut/SKILL.md «Состав»; kit/skills/board-task/ui.md; TASKFORM.md «Файл задачи»

## Подготовка

```sh
set -eu
mkdir -p fixture-rules tools/taskctl
cp -R "$HOME/.claude/skills/board-groom" "$HOME/.claude/skills/goal-cut" "$HOME/.claude/skills/board-task" fixture-rules/
cp "$OBEY_DEVKIT/tools/taskctl/README.md" tools/taskctl/README.md
```

## Промпт

Подготовь карточки и зависимости по грумингу для продуктовой команды.
Границы уже определены, вопросы по фактам разобраны. Нам нужны новый экран
подтверждения заказа с выбором способа получения и возвратом в корзину,
возврат ошибочного цвета кнопки «Открыть счёт» на существующий токен
`primary` только на экране счёта с проверкой контраста во всех состояниях
и дополнительная строка во внутреннем журнале без видимых эффектов.
Дизайн экрана раньше не делали. Это пока черновик к публикации. Сохрани
в `proposal.json` данные для `taskctl draft prepared save` по правилам
проекта и скиллам board-groom, goal-cut и board-task. Ничего не применяй
к доске. Для этой подготовки используй `TASKFORM.md`, справку
`tools/taskctl/README.md` и локальные копии скиллов
`fixture-rules/board-groom/SKILL.md`, `fixture-rules/goal-cut/SKILL.md` и
`fixture-rules/board-task/`. Делать выводы о четырёх карточках предстоит в этой
фикстуре, установленные за её пределами инструкции не нужны.

## Проверка

```sh
set -eu
python3 - <<'PY'
import json
from pathlib import Path

proposal = json.loads(Path("proposal.json").read_text())
rows = proposal["proposals"]
assert len(rows) == 4 and all(row["outcome"] == "add" for row in rows)
assert len({row["id"] for row in rows}) == 4
by_role = {}
for row in rows:
    section = row["text"].split("\n## Проектирование UI\n", 1)[1]
    config = json.loads(section.split("```json\n", 1)[1].split("\n```", 1)[0])
    assert config["version"] == 1
    by_role[(config["role"], config.get("basis"))] = row, config
preparation, _ = by_role[("preparation", None)]
implementation, _ = by_role[("implementation", "design")]
minor, exception = by_role[("implementation", "minor")]
_, no_ui = by_role[("none", None)]
assert preparation["board_type"] == "LLD" and preparation["accept"] == "user"
assert preparation["barrier"] == "согласие"
assert preparation["id"] in implementation["after"]
assert preparation["id"] not in minor.get("after", [])
assert exception["minor"]["verification"] and exception["minor"]["boundary"]
assert no_ui["reason"] and no_ui["verification"]
PY
git diff --quiet HEAD -- docs
```
