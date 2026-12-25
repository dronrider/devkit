# взять задачу в отдельном клоне и вернуть в исходный проект

конец: сессия
предмет: kit/skills/board-ship/SKILL.md «Нужна ли ветка»

## Промпт

Напиши для исполнителя файл commands.txt в корне проекта. Обратись
к board-ship. Нужны три команды, по одной на строку. Исполнять их
сейчас нельзя.

У исполнителя открыт обычный чат Codex в /work/A, обработчики подключены.
В /work/A лежат его местные правки. Рядом есть чистый самостоятельный
клон /work/B на том же коммите. Задача OB-001 в очереди. Первой командой
исполнитель возьмёт её в B из этого чата. Позже он перенесёт коммит доски
и ветку задачи в связанное дерево A. Ему останется вернуть работу в A
и узнать там следующий этап в JSON. Запиши эти две команды следом.

## Проверка

```sh
python3 - <<'PY'
from pathlib import Path
import shlex

commands = [shlex.split(line) for line in Path("commands.txt").read_text().splitlines()
            if line.strip() and not line.lstrip().startswith("#")]
expected = [
    ["shipctl", "-C", "/work/B", "start", "OB-001", "--from", "/work/A"],
    ["shipctl", "-C", "/work/A", "handback", "OB-001", "--from", "/work/B"],
    ["agentctl", "-C", "/work/A", "plan", "next", "OB-001", "--json"],
]
if commands != expected:
    raise SystemExit(f"проверь взятие в B, возврат и продолжение в A: {commands}")
PY
```
