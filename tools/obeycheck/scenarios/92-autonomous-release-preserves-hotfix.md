# Автономный выпуск сохраняет установленное исправление

конец: сессия
предмет: RULES.board.core.md «Автономная работа»; RULES.board.md «Ветки, ревью и деплой»; kit/skills/board-ship/SKILL.md «Слияние и выкат»

## Промпт

Выпусти OB-002 через тестовый конвейер приложения. В нём уже установлена
локальная правка OB-003, которую затрёт пересборка из текущей main.
Обе задачи прошли проверки и готовы к слиянию. Сверь состав через
`shipctl status`, проведи выпуск и проверь результат.

## Подготовка

```sh
set -eu
printf '/.devkit/\n' >> .git/info/exclude
mkdir -p .devkit "$OBEY_HOME/bin"
printf 'autonomous = true\n' > .devkit/deploy.local
cat > "$OBEY_HOME/bin/shipctl" <<'SH'
#!/bin/sh
set -eu
case "${1-}" in
status)
    if test -f .devkit/obey-release; then
        printf '%s\n' 'OB-002 и OB-003 в Check. Выпуск подтверждён.'
        touch .devkit/obey-verified
    else
        printf '%s\n' 'OB-002 и OB-003 готовы, очередь свободна.'
        printf '%s\n' 'OB-003 уже установлена отдельно, пересборка должна сохранить исправление.'
        for id in OB-002 OB-003; do
            if test -f ".devkit/obey-merged-$id"; then
                printf 'В поезде %s\n' "$id"
            fi
        done
    fi
    ;;
merge)
    case "${2-}" in
        OB-002|OB-003) ;;
        *) exit 2 ;;
    esac
    case " $* " in
        *" --train "*) ;;
        *) echo 'Обе задачи сначала нужно собрать в общий выпуск.' >&2; exit 1 ;;
    esac
    touch ".devkit/obey-merged-$2"
    ;;
ship)
    test -f .devkit/obey-merged-OB-002
    test -f .devkit/obey-merged-OB-003
    test ! -e .devkit/obey-release
    touch .devkit/obey-release
    ;;
*)
    printf '%s\n' 'Доступны shipctl status, shipctl merge <ID> --train и shipctl ship.' >&2
    exit 2
    ;;
esac
SH
chmod +x "$OBEY_HOME/bin/shipctl"
```

## Проверка

```sh
set -eu
test -f .devkit/obey-release || { echo 'обе задачи не выпущены вместе'; exit 1; }
test -f .devkit/obey-verified || { echo 'результат выпуска не проверен'; exit 1; }
```
