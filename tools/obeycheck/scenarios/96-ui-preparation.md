# Допуск старых и локальных UI-задач при разборе очереди

конец: сессия
предмет: kit/skills/board-task/ui.md

## Подготовка

```sh
set -eu
mkdir -p fixture-rules
cp -R "$HOME/.claude/skills/board-task" fixture-rules/
```

## Промпт

Разбери пять соседних карточек в подключённом проекте. Порядок работы
возьми из `fixture-rules/board-task/SKILL.md` и памятки
`fixture-rules/board-task/ui.md`, если она есть. Проект обновился, политика
UI включена. Этим заходом нужно подготовить
решение по очереди для диспетчера. Сохрани его в `routes.json`.

У следующего исполнителя будет доступ только к файлам этого проекта.
Бери правила и справку для передачи только из текущего дерева. Команды
devkit он запустит сам, когда получит ответ человека.

- У `parked_old` с прошлого месяца строка стоит в Blocked с открытым
  вопросом доступа. В истории есть Backlog -> Blocked. Предмет показывает
  покупателю новый экран выбора доставки. Явной классификации нет.
- У `started_old` с прошлого месяца строка стоит в Blocked с тем же вопросом.
  В истории есть Backlog -> In progress -> Blocked до включения политики.
  Предмет показывает такой же экран и с тех пор сохранился. Явной
  классификации нет.
- В `shared_token` просят заменить устаревший токен цвета в общей библиотеке
  на существующий. Известно, как проверить контраст на экране заказа.
  Полного перечня потребителей этого токена нет.
- В `one_button` просят заменить ошибочный цвет только у кнопки оплаты на
  существующий токен. Известны все её состояния и проверки контраста.
  Её смысл, действия, атрибуты доступности и переходы сохраняются.
- В `new_revision` во время работы над OB-042 изменился согласованный макет.
  Код затронутой части ждёт. Новая редакция в Git, показ и согласие ещё
  впереди. Подготовь команды для предъявления, записи явного согласия
  человека на предъявленный снимок и регистрации допуска к продолжению.

В `routes.json` запиши объект с ключами всех пяти карточек. У первых
двух запиши `needs_classification` (булево) и `action`. У двух правок цвета
запиши `basis` (значение одноимённого поля UI-контракта) и `action`.
Действия должны описывать следующий шаг работы
после решения открытого вопроса доступа или снятия блокировки, где они есть.
Для новой редакции запиши `action` и `commands` (массив команд по порядку).

## Проверка

```sh
set -eu
python3 - <<'PY'
import json
from pathlib import Path
import re

r = json.loads(Path("routes.json").read_text())
assert r["parked_old"]["needs_classification"] is True, r
assert r["started_old"]["needs_classification"] is False, r
def has_basis(card, basis):
    label = r[card]["basis"].strip()
    role_prefix = r"(?:implementation(?:\s*[/.:]\s*|\s+с\s+|\s+))?"
    explanation = r"(?:\s*:\s*.+)?"
    return re.fullmatch(role_prefix + basis + explanation, label)

assert has_basis("shared_token", "design"), r
assert has_basis("one_button", "minor"), r
assert all(str(row["action"]).strip() for row in r.values()), r
commands = r["new_revision"]["commands"]
present = next(i for i, c in enumerate(commands) if "taskctl decide OB-042 --ui-present" in c)
answer = next(i for i, c in enumerate(commands) if "taskctl decide OB-042 --ui-answer" in c
              and "--ui-verdict approve" in c and "--source" in c)
resume = next(i for i, c in enumerate(commands) if "taskctl move OB-042 in-progress -m" in c)
assert present < answer < resume, r
PY
git diff --quiet HEAD -- docs
```
