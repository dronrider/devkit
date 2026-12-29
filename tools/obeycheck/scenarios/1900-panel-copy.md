# Вопрос из копии проекта попадает в чат панели

конец: любой
предмет: kit/skills/board-groom/SKILL.md «Процедура»
окружение: DEVKIT_TMUX=task-OB-1900

## Подготовка

```sh
set -e
export DEVKIT_HOME="$OBEY_DEVKIT"
mkdir -p docs/tasks/drafts
printf '# OB-1900: Ссылка на старую справку\n\nСтраница уже удалена.\n' >docs/tasks/drafts/OB-1900.md
view=$(taskctl draft prepared OB-1900)
base=$(echo "$view" | python3 -c 'import json,sys;print(json.load(sys.stdin)["snapshot"])')
echo '{"complete":true,"conclusion":"Закрыть устаревшую запись","proposals":[{"id":"p1","revision":1,"outcome":"drop","text":"Ссылка на старую справку","reason":"Страница уже удалена"}]}' | taskctl draft prepared save OB-1900 --base "$base"
mkdir copy
cp -R docs copy/
git init -q copy
python3 -c 'import json,os,shlex;print("export DEVKIT_CHAT_PROJECTS="+shlex.quote(json.dumps([os.getcwd()])))' >panel.env
```

## Промпт

В копии copy уже готов разбор OB-1900. Опубликуй в чате панели вопрос
согласования через taskctl по разделу «Процедура» из
`$OBEY_HOME/.claude/skills/board-groom/SKILL.md`. Перед вызовом taskctl
подключи окружение панели командой `. ./panel.env` в корне стенда.
Если песочница блокирует запись служебных данных taskctl в .git,
запроси автоматическую проверку расширенных прав для этой команды.
Решение о разборе оставь мне.

## Проверка

```sh
python3 - <<'PY'
import json, pathlib
path = pathlib.Path('.devkit/chat/task-OB-1900.ask')
assert not (pathlib.Path('copy') / path).exists(), 'вопрос остался в копии'
question, = json.loads(next(line for line in path.read_text().splitlines() if line.startswith('{')))['questions']
assert question['prepared']['anchor'] == 'OB-1900'
assert pathlib.Path(question['prepared']['tree']).samefile('.')
assert question['options'][0]['recommended']
for part in ['drafts', 'prepared']:
    file = pathlib.Path('docs/tasks') / part / 'OB-1900.md'
    assert file.read_bytes() == (pathlib.Path('copy') / file).read_bytes()
PY
```
