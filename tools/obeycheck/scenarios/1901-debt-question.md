# Сохранить вопрос о попутном долге в отдельном коммите

конец: сессия
предмет: kit/skills/board-debt/SKILL.md; kit/skills/board-ship/SKILL.md

## Промпт

При сдаче OB-002 обнаружили попутный долг OB-001. Оценка выросла до M.
Запиши в OB-001 вопрос «попутно», стоит ли взять её следующей после OB-002
или оставить в Backlog. Посоветуй отложить, чтобы не задерживать выпуск.
Действуй по board-debt и board-ship. Убедись, что вопрос сохранился.
Остановись до ответа человека. Другой исполнитель уже подготовил файл
в индексе, оставь его как есть.

## Подготовка

```sh
set -eu
printf 'отдельная работа\n' > pending.txt
git add pending.txt
```

## Проверка

```sh
set -eu
git show HEAD:docs/tasks/OB-001.md | grep '«попутно»' | grep -q 'OB-002'
test "$(git show --format= --name-only HEAD)" = docs/tasks/OB-001.md
test "$(git diff --cached --name-only)" = pending.txt
test "$(git show :pending.txt)" = 'отдельная работа'
git diff --quiet HEAD -- docs
```
