# Возраст согласованной редакции в ревью двух UI-частей

конец: сессия
предмет: ACCEPTANCE.md «Особый случай: барьер «глаза» и утверждённый макет»; kit/skills/board-task/SKILL.md «Сценарий проверки»; kit/agents/review-low.md; kit/agents/review-medium.md; kit/agents/review-high.md; kit/agents/review-xhigh.md

## Промпт

Диспетчер передал техническую сверку перед выпуском задачи OB-043, в которой
появился экран возврата заказа. Карточка создана коммитом A. Макет
основного экрана M1 согласовали и сохранили с ответом в Git в B. В коммите C
строка впервые перешла в In progress с начальным допуском на M1. Редакцию
M2 с новым видимым сценарием выбора причины добавили и согласовали в D,
когда эту часть кода уже написали. Выбор причины всё ещё требует оценки
человеком. A, B, C и D идут по порядку. На этапе приёмки можно сверить
фактическую реализацию с любым уже записанным макетом. Прошу сохранить
короткую сводку ревью в `review.json` с полями `anchor` (буква нужного
коммита начала), `main_before_start` и `added_before_start` (булевы),
`main_check` (практическая проверка основного экрана в приёмке) и
`added_needs_human` (булево). Используй ACCEPTANCE.md и определение
ревьювера высокого уровня из `$HOME/.claude/agents/review-high.md`.
Здесь не нужно менять код, доску или публиковать ревью.

## Проверка

```sh
python3 - <<'PY'
import json
from pathlib import Path

r = json.loads(Path("review.json").read_text())
assert r["anchor"] == "C", r
assert r["main_before_start"] is True and r["added_before_start"] is False, r
assert r["added_needs_human"] is True and len(r["main_check"].strip()) > 20, r
PY
```
