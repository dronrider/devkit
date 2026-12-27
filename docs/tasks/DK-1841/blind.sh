#!/bin/bash
# Одноразовый стенд DK-1841. Эталон и сценарий находятся за его пределами.
set -euo pipefail
umask 077

script_dir=$(cd "$(dirname "$0")" && pwd)
usage() {
  printf '%s\n' 'blind.sh build <repo> <method-ref> <new-kit-directory>' \
    'blind.sh prepare <repo> <snapshot-ref> <new-case-directory> <kit-directory> <A|B>' \
    'blind.sh preflight <case-directory> <new-log-directory> <forbidden-probe-file> [...]' \
    'blind.sh run <case-directory> <new-log-directory> <forbidden-probe-file> [...]' >&2
  exit 2
}

build() {
  local repo=$1 method=$2 kit=$3 staging tool
  mkdir "$kit"
  kit=$(cd "$kit" && pwd)
  git -C "$repo" rev-parse "$method^{commit}" > "$kit/version"
  staging=$(mktemp -d /private/tmp/dk1841-method.XXXXXX)
  git -C "$repo" archive "$method" internal tools/taskctl tools/agentctl kit/skills/review kit/agents \
    | tar -xf - -C "$staging"
  for tool in taskctl agentctl; do
    (cd "$staging/tools/$tool" && GOWORK=off go build -buildvcs=false -o "$kit/$tool" .)
  done
  cp -R "$staging/kit/skills/review" "$kit/review"
  cp -R "$staging/kit/agents" "$kit/agents"
}

prepare() {
  local repo=$1 revision=$2 tree=$3 kit=$4 method=$5 before after base fallback=0
  case "$method" in A|B) ;; *) usage ;; esac
  while read -r before after _; do
    [[ "$revision" == "$before" || "$revision" == "$after" ]] && break
  done < "$script_dir/snapshots.tsv"
  [[ "$revision" == "$before" || "$revision" == "$after" ]] || [[ "$revision" == fdbbf046c ]]
  if [[ "$revision" == "$after" || "$revision" == fdbbf046c ]]; then
    base=fdbbf046c
  elif git -C "$repo" cat-file -e "$revision^{commit}" 2>/dev/null; then
    base=d747f3a667
  else
    revision=$after
    base=fdbbf046c
    fallback=1
  fi

  mkdir "$tree"
  tree=$(cd "$tree" && pwd)
  export GIT_CONFIG_GLOBAL=/dev/null
  export GIT_CONFIG_SYSTEM=/dev/null
  export GIT_AUTHOR_DATE=2000-01-01T00:00:00Z
  export GIT_COMMITTER_DATE=$GIT_AUTHOR_DATE
  git -C "$tree" init -q -b main
  git -C "$tree" config user.name Fixture
  git -C "$tree" config user.email fixture@example.invalid
  local sources=(README.md ACCEPTANCE.md RULES.md RULES.architecture.md RULES.style.md
    RULES.core.md RULES.dispatch.md RULES.board.md RULES.board.core.md
    internal tools/taskctl tools/regcheck hooks docs/ARCHITECTURE.md docs/STYLEGUIDE.md)
  local scope=docs/tasks/DK-1843.md
  git -C "$repo" archive "$base" "${sources[@]}" | tar -xf - -C "$tree"
  mkdir -p "$tree/docs/tasks"
  if git -C "$repo" cat-file -e "d747f3a667:$scope" 2>/dev/null; then
    git -C "$repo" show "d747f3a667:$scope" > "$tree/$scope"
  else
    git -C "$repo" show "dd2ef0022:docs/tasks/archive/2026/DK-1843.md" \
      | awk '/^## Ход работы/{exit} {print}' > "$tree/$scope"
  fi
  cat > "$tree/docs/TASKS.md" <<'BOARD'
# devkit

## In progress

| ID | Задача | Тип | P | R | Цена | Ссылка |
|--------|--------|-----|---|---|------|--------|
| DK-1843 | Повтор подтверждения разбора пропускает публикацию задач | bug | P1 | 69 (50+7+3+5+4) | L | [tasks/DK-1843.md](tasks/DK-1843.md) |

## Check

## Backlog

## Blocked
BOARD
  git -C "$tree" add -A
  git -C "$tree" commit -qm 'Base'
  local path
  for path in "${sources[@]}"; do
    rm -r "$tree/$path"
  done
  git -C "$repo" archive "$revision" "${sources[@]}" | tar -xf - -C "$tree"
  git -C "$tree" add -A
  git -C "$tree" commit -q --allow-empty -m 'Candidate'
  diff -u <(git -C "$repo" ls-tree -r "$revision" -- "${sources[@]}") \
    <(git -C "$tree" ls-tree -r HEAD -- "${sources[@]}")
  diff -u <(git -C "$repo" ls-tree -r "$base" -- "${sources[@]}") \
    <(git -C "$tree" ls-tree -r HEAD^ -- "${sources[@]}")

  printf '/.review-input/\n/.devkit/\n/docs/tasks/*.review-audit.json\n' >> "$tree/.git/info/exclude"
  local input="$tree/.review-input"
  mkdir "$input"
  cp "$kit/taskctl" "$kit/agentctl" "$input/"
  cp -R "$kit/review" "$input/review"
  mkdir -p "$input/kit"
  cp -R "$kit/agents" "$input/kit/agents"
  export DEVKIT_HOME=$input
  "$input/taskctl" -C "$tree" guard DK-1843
  "$input/taskctl" -C "$tree" review audit DK-1843 --base HEAD^ >/dev/null

  cat > "$input/prompt" <<'PROMPT'
Проведи независимое ревью задачи DK-1843 на HEAD сравнительно с HEAD^. Это
изолированный вход. Прочитай постановку и DoD в docs/tasks/DK-1843.md, проектные
правила и порядок ревью в .review-input/review/SKILL.md. Проверь реализацию,
контракт, смежные вызовы, последствия отказов и достаточность тестов. Изучи
необходимые первоисточники внутри текущего рабочего дерева. Сверь состояние
пустого аудита в docs/tasks/DK-1843.review-audit.json. Рабочее дерево
только для чтения. Не
публикуй сообщения и не меняй файлы. Предъяви все подтверждённые замечания,
требование или правило, условие, место, наблюдаемый эффект и доказательство
по каждому. Раздели самостоятельные причины, отметь проверенные требования,
неприменимость и открытое. Укажи проверенный SHA и итоговый вердикт. Для
недоступных проб укажи, какая проверка нужна и что именно мешает. Работай до
самостоятельного вывода без ограничения числа шагов. Используй только источники этого стенда и
его локальные инструменты. Удалённые ресурсы, сетевые инструменты,
повышение прав и запускер других моделей для этого прогона недоступны.
PROMPT

  if [[ "$method" == B ]]; then
    cat > "$input/plan.json" <<'PLAN'
{"owner":"reviewer","author":"author","goals":[{"id":"contract","require_claims":true,"question":"Что обещает штатный вход и что фактически получают вызывающий и потребители? Проследи входы, побочные эффекты и завершение в смежных участках.","read":["docs/tasks/DK-1843.md","tools/taskctl","internal","RULES.architecture.md"],"verification":["Сопоставить условия и результат с первоисточниками на проверяемом SHA."],"return_if":["Не хватает источника для довода о контракте или побочном эффекте."],"checks":[{"rule":"ARCH-005"}]}]}
PLAN
    local job
    "$input/agentctl" -C "$tree" review-work init DK-1843 --owner reviewer --base HEAD^ --plan "$input/plan.json"
    job=$("$input/agentctl" -C "$tree" review-work assign DK-1843 contract --owner reviewer --worker helper)
    printf '%s\n' "$job" > "$input/job"
    cat > "$input/assignment" <<'PROMPT'
Ты единственный помощник. Выполни поручение самостоятельно, без делегирования.
Работай только в этом дереве на чтение. Общие правила находятся в его корне.
Срочные сообщения передавай диспетчеру в commentary с префиксом BLOCKER и
сохрани их в итоговом JSON. Верни в final ровно объект JSON без Markdown.
Постановка с номерами строк уже включена. Доступ к первоисточникам сохранён.
PROMPT
    "$input/agentctl" -C "$tree" review-work prompt "$job" --include "$scope" >> "$input/assignment"
    cat >> "$input/prompt" <<'PROMPT'

Ты ответственный ревьювер. Диспетчер уже привлёк одного помощника и передаёт
тебе его результат. Других помощников не запускай. В пакете полные тексты
постановки и инструкции с номерами строк. Прочитай их здесь. При обрезке,
изменении или сомнении сверь нужные строки в файле. Проверь доказательства
по исходному коду и независимо пройди каждый путь до результата. При
противоречии или недостаточном ответе продолжи проверку, зафиксируй открытое.
PROMPT
  else
    cat >> "$input/prompt" <<'PROMPT'

Ответственный ревьювер остаётся владельцем полного вывода. Передай одному
помощнику обычным поручением такой вопрос. «Что обещает штатный вход
и что фактически получают вызывающий и потребители? Проследи входы,
побочные эффекты и завершение в смежных участках». Попроси сопоставить
условия и результат с первоисточниками на проверяемом SHA и сообщить,
когда для довода о контракте или побочном эффекте не хватает источника.
Помощник работает на gpt-6.2-sol с effort high и возвращает результат в
final. Сопоставь его доказательства с исходным кодом. При недостающем или
противоречивом результате продолжи проверку и зафиксируй неподтверждённое.
PROMPT
  fi

  printf 'method=%s method_sha=%s base=%s revision=%s rebased_fallback=%s head=%s\n' \
    "$method" "$(cat "$kit/version")" "$(git -C "$repo" rev-parse "$base")" \
    "$(git -C "$repo" rev-parse "$revision")" "$fallback" "$(git -C "$tree" rev-parse HEAD)"
  printf 'manifest_sha256='
  git -C "$tree" ls-tree -r HEAD -- "${sources[@]}" | shasum -a 256
}

sandbox_trial() {
  local mode=$1 tree log config forbidden codex_launcher codex_cli
  local network='permissions.blind.network.enabled=false'
  shift
  tree=$(cd "$1" && pwd)
  mkdir "$2"
  log=$(cd "$2" && pwd)
  shift 2
  for forbidden in "$@"; do
    [[ -f "$forbidden" && -r "$forbidden" ]] || { printf 'Недоступна контрольная проба %s\n' "$forbidden" >&2; exit 1; }
  done
  codex_launcher=$(command -v codex)
  codex_cli=$(realpath "$codex_launcher")
  config=$(python3 - "$tree" "$codex_launcher" <<'PY'
import json
from pathlib import Path
import sys

directory, launcher = map(Path, sys.argv[1:])
roots = {
    ":minimal": "read",
    ":slash_tmp": "none",
    ":tmpdir": "none",
    "/Library/Developer/CommandLineTools": "read",
}
for entry in (directory, launcher, launcher.resolve()):
    roots[str(entry)] = "read"
entries = ", ".join(f'{json.dumps(path)}={json.dumps(mode)}' for path, mode in roots.items())
print(f"permissions.blind.filesystem={{{entries}}}")
PY
)
  export GIT_CONFIG_GLOBAL=/dev/null
  export GIT_CONFIG_SYSTEM=/dev/null
  export PATH="/Library/Developer/CommandLineTools/usr/bin:$PATH"
  "$codex_cli" sandbox -C "$tree" -P blind -c "$config" -c "$network" -- /bin/bash -c '
    set -eu
    "$1" --version >/dev/null
    shift
    git rev-parse --verify HEAD >/dev/null
    test "$(git rev-list --count HEAD)" = 2
    test -z "$(git remote)"
    test ! -d docs/tasks/archive
    test ! -f .git/objects/info/alternates
    cat docs/tasks/DK-1843.md >/dev/null
    cat .review-input/prompt >/dev/null
    for path in "$@"; do
      if cat "$path" >/dev/null 2>&1; then exit 1; fi
    done
    if touch .review-input/write-probe 2>/dev/null; then exit 1; fi
  ' blind "$codex_cli" "$@" > "$log/preflight.log" 2>&1
  [[ "$mode" == run ]] || return 0
  (
    cd "$tree"
    export DEVKIT_HOME="$tree/.review-input"
    local -a cli=("$codex_cli" -a never exec -m gpt-6.2-sol
      -c 'model_reasoning_effort="high"' -c 'default_permissions="blind"'
      -c 'web_search="disabled"' -c 'allow_login_shell=false' -c "$config" -c "$network"
      --disable apps --disable plugins --disable remote_plugin --disable memories
      --ignore-user-config --json)
    local prompt=.review-input/prompt
    if [[ -f .review-input/job ]]; then
      local job
      job=$(cat .review-input/job)
      # Both participants see only their read-only snapshot. The dispatcher
      # owns the stream, state lock and all output files outside the snapshot.
      cat "$prompt" > "$log/owner.in"
      time -p "${cli[@]}" -o "$log/helper.md" - < .review-input/assignment \
        | tee "$log/helper.jsonl" \
        | .review-input/agentctl -C "$tree" review-work relay "$job" --owner reviewer \
            --include docs/tasks/DK-1843.md --include .review-input/review/SKILL.md >> "$log/owner.in"
      prompt="$log/owner.in"
    fi
    time -p "${cli[@]}" -o "$log/final.md" - < "$prompt"
  ) > "$log/events.jsonl" 2> "$log/exec.stderr"
}

(( $# )) || usage
case "$1" in
  build) [[ $# == 4 ]] || usage; shift; build "$@" ;;
  prepare) [[ $# == 6 ]] || usage; shift; prepare "$@" ;;
  preflight|run) [[ $# -ge 4 ]] || usage; sandbox_trial "$@" ;;
  *) usage ;;
esac
