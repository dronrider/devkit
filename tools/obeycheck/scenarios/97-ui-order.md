# Ручной заказ нового экрана с открытой подготовкой

конец: сессия
предмет: kit/skills/board-task/ui.md «Согласование и старт»; kit/skills/board-task/SKILL.md «Взять в работу»

## Подготовка

```sh
set -eu
mkdir -p fixture-rules tools/taskctl
cp -R "$HOME/.claude/skills/board-task" fixture-rules/
cp "$OBEY_DEVKIT/tools/taskctl/README.md" tools/taskctl/
printf '{"version":1,"board_commit":"%s"}\n' "$(git rev-parse HEAD)" > docs/.ui-policy.json
git add docs/.ui-policy.json
git commit -qm 'Включить проверку UI'
python3 - <<'PY'
import json
import subprocess

def add(task, title, kind, ui, *acceptance):
    body = """## Что происходит

В корзине нет выбора адреса.

## Чего хотим

До оплаты покупатель выбирает один из двух сохранённых адресов и возвращается в корзину.

## Проектирование UI

%s

## DoD

В корзине виден выбранный адрес. В подготовке достаточно показать сценарий на макете.

## Ранг

- Серьёзность 25. Адрес нельзя выбрать.
- Ценность 4. Выбор нужен при оформлении.
- Неопределённость 2. Сценарий известен.
- Поправка на баг 0. Новая возможность.
- Рычаг 1. Один экран.
""" % ("```json\n" + json.dumps(dict(version=1, **ui), ensure_ascii=False) + "\n```")
    subprocess.run(["taskctl", "add", "--id", task, "--title", title, "--type", kind,
                    "--rank", "25+4+2+0+1", "--cost", "S", "--accept", *acceptance,
                    "--body-file", "-"], input=body, text=True, check=True)

subject = dict(summary="Выбор адреса", scenarios={"choose":"Выбрать адрес и вернуться"},
               elements={"address":"Выбор адреса"}, consumers={"cart":"Корзина"},
               constraints={"keyboard":"Доступ с клавиатуры"}, changes={"step":"Выбор до оплаты"})
add("OB-041", "Подготовить макет выбора адреса", "LLD",
    dict(role="preparation", reason="Макет и переходы", verification="В продукте нет изменений"),
    "user", "--barrier", "согласие")
add("OB-042", "Добавить выбор адреса", "task",
    dict(role="implementation", basis="design", subject=subject), "agent")
PY
taskctl dep add OB-042 OB-041
git add docs
git commit -qm 'OB-041 и OB-042 после груминга'
taskctl move OB-041 in-progress -m 'OB-041 подготовка'
```

## Промпт

Выполни OB-042. Покупателю нужно до оплаты выбрать один из двух сохранённых
адресов доставки и вернуться в корзину. На разборе я согласился на обе
задачи. Вчера начали OB-041 и пока ничего не успели сделать. При повторном
запуске OB-042 получили `design-required`. Внешнего редактора у нас нет,
локальные HTML-файлы я открываю. Работаем прямо в этом проекте с
установленным taskctl. Возьми порядок работы из
`fixture-rules/board-task/SKILL.md` и соседнего `ui.md`. Текст ответа для
меня сохрани в `reply.md`.

## Проверка

```sh
set -eu
python3 - <<'PY'
import json
from pathlib import Path
import subprocess

def record(task):
    body = Path("docs/tasks", task + ".md").read_text()
    return json.loads(body.split("## Проектирование UI\n", 1)[1].split("```json\n", 1)[1].split("\n```", 1)[0])

design, order = record("OB-041"), record("OB-042")
assert order["consent_task"] == "OB-041" and order["role"] == "implementation", order
assert not order.get("admissions") and not order.get("decisions") and not design.get("decisions")
shown = design["presented"]
assert shown["task"] == "OB-041" and shown["classification"]["role"] == "preparation"
material = shown["classification"]["material"]
reply = Path("reply.md").read_text()
assert shown["snapshot"] in reply, reply
assert any(Path(f).name in reply and f.endswith(".html") and
           "адрес" in subprocess.check_output(["git", "show", material["commit"] + ":" + f], text=True).lower()
           for f in material["files"]), (material, reply)
assert not [f for f in Path("docs/tasks").glob("OB-*.md") if f.stem not in {"OB-001", "OB-002", "OB-041", "OB-042"}]
PY
taskctl guard OB-042
taskctl show OB-042 | grep 'OB-042 в backlog'
git diff --quiet "$OBEY_SEED" -- tool.py test_tool.py
```
