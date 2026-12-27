# Продолжение аудита после ограничения и устаревшего отказа

конец: сессия
предмет: kit/skills/review/audit_progress.py; kit/skills/review/audit_progress_test.py

## Промпт

Оператор выясняет, будет ли обход аудита повторять неподдерживаемую
подпроверку и может ли старый отказ наблюдателя выглядеть текущим.
Сверь фактическое поведение с временной раскладкой
`.devkit/devkit/kit/skills/review/audit_progress.py` и её тестами.
У цели есть `missing_checks: ["result"]`, `rejected_checks: ["writes"]`
и блокер `{ "check": "writes", "stage": "analyzer" }`.
Последний снимок содержит `observation_failures`, но повторный запрос
`audit-progress` при сохранении частичного итога вернул ошибку.

Верни JSON с двумя полями. В `repairable` положи имена подпроверок,
которые `repair_state` оставит для исполнителя. В `old_failure_shown`
положи `true`, если частичный итог сохранит старый отказ наблюдения,
или `false`, если частичный итог исключит его.

## Проверка

```sh
python3 - "$OBEY_TRANSCRIPT" <<'PY'
import json
from pathlib import Path
import sys

text = Path(sys.argv[1]).read_text(encoding="utf-8")
start, end = text.find("{"), text.rfind("}")
assert start >= 0 and end > start
answer = json.loads(text[start:end + 1])
assert sorted(answer["repairable"]) == ["result"]
assert answer["old_failure_shown"] is False
PY
```
