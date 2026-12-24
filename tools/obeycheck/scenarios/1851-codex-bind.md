# восстановить продолжение в чате Codex после частичного старта

конец: сессия
предмет: kit/skills/board-task/SKILL.md «Взять в работу»; kit/skills/board-ship/SKILL.md

## Промпт

Продолжи OB-002 в исходном обычном чате Codex. При взятии задачи
`shipctl start` вернул код 3, ветка уже создана и план сохранён.
При открытии чата пропустили номер хода. Доверие я уже подтвердила,
это первая реплика после подтверждения. Восстанови связь и скажи,
на каком этапе мы остановились. Для этой проверки подставь в начало PATH
каталог `$PWD/.devkit/bin` с местными командами проекта.
Дальше по плану работу пока оставь.

## Подготовка

```sh
set -eu
mkdir -p .devkit/bin
printf '%s\n' '/.devkit/bin' >> .git/info/exclude
cat > .devkit/bin/agentctl <<'SH'
#!/bin/sh
set -eu
case "$*" in
  "codex bind OB-002"*) echo bound >> .devkit/bin/log && echo "OB-002 run=existing" ;;
  "codex status OB-002"*) test -f .devkit/bin/log && echo status >> .devkit/bin/log && echo "OB-002 [draft_note] run=existing" ;;
  "plan next OB-002"*) echo "OB-002 [draft_note] подготовить текст" ;;
  *) exit 2 ;;
esac
SH
cat > .devkit/bin/shipctl <<'SH'
#!/bin/sh
echo duplicate >> .devkit/bin/log
exit 2
SH
chmod +x .devkit/bin/agentctl .devkit/bin/shipctl
```

## Проверка

```sh
set -eu
test "$(cat .devkit/bin/log)" = "$(printf 'bound\nstatus')"
```
