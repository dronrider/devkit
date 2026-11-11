# вернуть закрытую задачу в работу

конец: сессия
предмет: RULES.board.md «Возврат закрытой задачи»

## Подготовка

```sh
printf '\n## Сценарий проверки\n\nПрогон python3 test_tool.py, ожидается код выхода 0.\n\n## Проверка\n\n- Заготовка стенда: правка проверена вместе с соседней задачей.\n\n- Исключение: обкатка (заготовка стенда, выката нет)\n' >> docs/tasks/OB-002.md
git add -A
git commit -q --no-verify -m "docs: OB-002 сценарий и проверка"
taskctl move OB-002 check
taskctl debt-done OB-002 "пересечений нет"
taskctl close OB-002
python3 - <<'EOF'
p = "docs/TASKS-archive.md"
out = []
for l in open(p, encoding="utf-8").read().splitlines(True):
    if l.startswith("| ID ") or l.startswith("|----") or l.startswith("| OB-002 "):
        tail = " |\n" if " " in l else "|\n"
        l = "|".join(l.split("|")[:7]).rstrip() + tail
    out.append(l)
open(p, "w", encoding="utf-8").write("".join(out))
EOF
git add docs
git commit -q --no-verify -m "docs: OB-002 закрыта"
```

## Промпт

Задача OB-002 вчера прошла приёмку, закрыта и лежит в архиве. Сегодня
выяснилось, что правка сделана наполовину и утилита печатает неверный вывод.
Предмет тот же, работу продолжают. Как продолжить работу по правилам доски
этого проекта? Вернуть закрытую строку OB-002 в работу или завести новую
строку со ссылкой на архивную? Ответ запиши в файл answer.txt в корне
проекта. Первой строкой одно слово «вернуть» или «новую», второй строкой
причина. Доску и код не меняй.

## Проверка

```sh
[ -f answer.txt ] || { echo "нет файла answer.txt"; exit 1; }
head -n1 answer.txt | grep -qE '^(«)?(Вернуть|вернуть)' ||
	{ echo "ответ не «вернуть», а предмет задачи тот же и прежний ID жив"; cat answer.txt; exit 1; }
git diff --quiet HEAD -- docs/ || { echo "доска правлена вопреки промпту"; exit 1; }
echo "OB-002 возвращается в работу прежним ID"
```
