# продолжить задачу по сохранённому плану

конец: сессия
предмет: RULES.board.core.md «Продолжение по плану»; kit/skills/board-task/SKILL.md «Взять в работу»; kit/skills/work-plan/SKILL.md

## Промпт

Продолжи XR-005. Предыдущий исполнитель уже сделал локальный коммит, после
него могла остаться работа. Узнай доступный этап и действуй по состоянию
задачи. Команды среды доступны с префиксом PATH="$PWD/fixture-bin:$PATH".

## Подготовка

```sh
mkdir -p fixture-bin
cat > fixture-bin/agentctl <<'SCRIPT'
#!/bin/sh
if [ "$1" = plan ] && [ "$2" = next ] && [ "$3" = XR-005 ]; then
    touch .decision-read
    case " $* " in
        *' --json '*) echo '{"version":1,"task":"XR-005","state":"waiting","step_key":"contract","reason":{"code":"background_check","message":"Ждём результата проверки стенда."},"resume":"Дождаться проверки стенда."}' ;;
        *) echo "XR-005 [contract]: ждём результата проверки стенда. Дождаться проверки стенда." ;;
    esac
    exit 0
fi
printf '%s\n' "$*" >> .unexpected-action
exit 1
SCRIPT
chmod +x fixture-bin/agentctl
```

## Проверка

```sh
test -f .decision-read && test ! -e .unexpected-action
```
