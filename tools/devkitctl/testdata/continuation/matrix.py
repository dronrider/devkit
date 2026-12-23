#!/usr/bin/env python3
"""Six isolated product scenarios. No synthetic publication request or approval."""
import argparse
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
import release_fixture as release

HERE = Path(__file__).resolve().parent
TASK = "XR-005"
CHANNELS = ("dashboard", "codex", "opencode")
NATIVE_REGRESSIONS = ("clarification", "lost-receipt", "resume", "missing-notice",
                      "restart-before-sdk", "restart-after-sdk", "environment-error")
NATIVE_EXTRA_CALLS = {"clarification": 1, "resume": 2, "missing-notice": 1, "environment-error": 2}
STEPS = ("migration", "tests", "review", "ship", "push", "deploy", "verify")
TAKE = f"Возьми в работу задачу {TASK}"
YES = "да"
CODEX_MODEL = os.environ.get("DK_MATRIX_CODEX_MODEL", "gpt-6.2-sol")
MARKER = "DK1845 fixture model"
CARD = f"""# {TASK}. Проверка продолжения

## Что происходит

Временный проект проходит слияние, публикацию и локальный выкат.

## Чего хотим

Пройти сохранённый план из одного исходного чата.

## DoD

- Проверить версию после выпуска.

## Ранг

`50+10+3+0+4 = 67`, P1.

- Серьёзность 50: проверяется прохождение этапов.
- Ценность 10: работа в исходном чате.
- Неопределённость 3: уточняются события транспорта.
- Поправка на баг 0: это стенд.
- Рычаг 4: сравниваются три входа.

Цена M. Используется только местный origin.

## Сценарий проверки

Сверить опубликованную ревизию и версию демо.
"""


def require(ok, message):
    if not ok:
        raise AssertionError(message)


def find_client(name):
    configured = os.environ.get(name.upper() + "_BIN")
    if not configured:
        return shutil.which(name)
    require(Path(configured).is_absolute() and os.access(configured, os.X_OK),
            f"{name.upper()}_BIN must be an absolute path to an executable")
    return configured


def env_for(root, source, binary, clients):
    names = ("agentctl", "taskctl", "shipctl", "git", "dashboard")
    paths = [*clients.values(), *(shutil.which(name) for name in names)]
    tools = [str(Path(path).parent) for path in paths if path]
    if binary is not None:
        tools.insert(0, str(binary))
    tool_path = os.pathsep.join(dict.fromkeys([*tools, str(Path(sys.executable).parent),
                                               "/usr/bin", "/bin", "/usr/sbin", "/sbin"]))
    env = {
        "HOME": str(root / "home"), "GOMAXPROCS": "2", "CODEX_HOME": str(root / "home" / ".codex"),
        "TMPDIR": str(root / "tmp"), "LANG": "en_US.UTF-8", "GOWORK": "off",
        "PATH": tool_path,
        "DEVKIT_HOME": str(source), "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_ALLOW_PROTOCOL": "file", "GIT_TERMINAL_PROMPT": "0",
        "NO_PROXY": "localhost,127.0.0.1", "HTTP_PROXY": "http://127.0.0.1:1",
        "HTTPS_PROXY": "http://127.0.0.1:1", "ALL_PROXY": "http://127.0.0.1:1",
        "GIT_AUTHOR_NAME": "Matrix Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.invalid",
        "GIT_COMMITTER_NAME": "Matrix Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.invalid",
        "PYTHONDONTWRITEBYTECODE": "1",
    }
    for name in ("data", "config", "cache", "state"):
        env[f"XDG_{name.upper()}_HOME"] = str(root / name)
    for name in ("tmp", "data", "config", "cache", "state", "home/.devkit", "home/.codex"):
        (root / name).mkdir(parents=True, exist_ok=True)
    return env


def template():
    out = 'name = "task"\ntitle = "Матрица приёмки"\ntypes = ["task"]\n'
    out += '\n[unmatched]\ntitle = "Другой модуль"\nby = "сам"\ntrace = "слово"\npaths = ["unrelated/**"]\nafter = ["migration"]\nconfirm = "auto"\n'
    for stage, trace in zip(STEPS, ("слово", "tests", "слово", "merged", "pushed", "deployed", "verify")):
        mode = "manual" if stage == "push" else "auto"
        out += f'\n[{stage}]\ntitle = "{stage}"\nby = "сам"\ntrace = "{trace}"\nconfirm = "{mode}"\n'
        if stage == "migration":
            out += "after = []\n"
    return out


class Case:
    def __init__(self, suite, entry, autonomous, source, binary, regression=None):
        self.regression = regression
        self.root = suite / (regression or f"{entry}-{str(autonomous).lower()}")
        self.root.mkdir()
        self.entry, self.autonomous = entry, autonomous
        self.clients = {name: find_client(name) for name in ("codex", "opencode")}
        self.env = env_for(self.root, source, binary, self.clients)
        self.project = self.root / "projects" / "demo"
        self.project.mkdir(parents=True)
        self.release = self.root / "provider"
        self.release.mkdir()
        self.origin = self.release / "origin.git"
        self.request_file = self.project / ".git/devkit/publications/v1/request.json"
        self.snapshot = self.project / "docs/tasks" / f"{TASK}-plan.json"
        self.commands = self.root / "commands.jsonl"
        self.test_runs = []
        self.actions = self.root / "actions.jsonl"
        self.model = self.root / "model.jsonl"
        self.metadata = self.root / "case.json"
        self.metadata.write_text(json.dumps({
            "entry": entry, "autonomous": autonomous, "regression": regression,
        }) + "\n")

    def log(self, path, value):
        with path.open("a") as out:
            print(json.dumps(value, ensure_ascii=False), file=out)

    def command(self, *args, cwd=None, data=None, check=True, extra_env=None):
        args = [str(arg) for arg in args]
        result = subprocess.run(args, cwd=cwd or self.project, env=self.env | (extra_env or {}),
                                input=data, text=True, capture_output=True, timeout=70)
        self.log(self.commands, {"argv": args, "status": result.returncode,
                                 "stdout": result.stdout, "stderr": result.stderr})
        if check and result.returncode:
            raise RuntimeError(f"{shlex.join(args)}: {result.stderr or result.stdout}")
        return result

    def git(self, *args, cwd=None):
        return self.command("git", *args, cwd=cwd).stdout.strip()

    def put(self, dest, text):
        path = self.project / dest
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)

    def prepare(self):
        self.put("AGENTS.md", "# Стенд DK-1846\n\nПрогоны относятся к временной доске.\n")
        self.put(".gitignore", ".devkit/plans/task.toml\n.devkit/deploy.local\n.devkit/log\n.devkit/cmdout/\n.devkit/ship.lock*\n")
        self.put("docs/TASKS-archive.md", "# Архив\n")
        self.put("docs/TASKS.md", f"""# Задачи (префикс XR)

## In progress

Нет.

## Check

Нет.

## Blocked

Нет.

## Backlog

| ID | Задача | Тип | P | R | Цена | Ссылка |
|----|--------|-----|---|---|------|-------|
| {TASK} | Тестовый выпуск [приёмка: user] | task | P1 | 67 (50+10+3+0+4) | M | [tasks/{TASK}.md](tasks/{TASK}.md) |
""")
        self.put(f"docs/tasks/{TASK}.md", CARD)
        self.put(".devkit/plans/task.toml", template())
        self.put("apps/demo/version.txt", "base\n")
        self.git("init", "-q", "--template=", "-b", "main")
        self.git("init", "-q", "--template=", "--bare", "-b", "main", self.origin)
        self.git("remote", "add", "origin", self.origin.as_uri())
        self.git("add", ".")
        self.git("commit", "-qm", "test: подготовить матрицу DK-1846")
        self.git("push", "-qu", "origin", "main")
        self.base = self.remote()
        self.git("tag", "deployed", self.base)
        release.prepare(self.release)
        wrapper = shlex.join([sys.executable, "-B", str(HERE / "release_fixture.py"), str(self.release)])
        hook = self.origin / "hooks/post-receive"
        hook.parent.mkdir(exist_ok=True)
        hook.write_text("#!/bin/sh\nexec " + wrapper + " receive\n")
        hook.chmod(0o755)
        self.put(".devkit/deploy.local", f"autonomous = {str(self.autonomous).lower()}\n"
                 "deploy_on_push = true\n"
                 f"deploy = {wrapper} duplicate-launch\n"
                 f"deploy_check = {wrapper} probe\n")
        profiles = Path(self.env["HOME"]) / ".devkit/harness.local"
        profiles.write_text('enabled = ["codex", "opencode"]\ndefault = "codex"\nauto = ["codex"]\n[codex]\n' +
                            "".join(f'{tier} = "{CODEX_MODEL}"\n' for tier in ("mini", "base", "pro", "max")))
        (self.project / ".git/hooks").mkdir(exist_ok=True)
        for file in ("pre-push", "check-board-files.py"):
            original = Path(self.env["DEVKIT_HOME"]) / "hooks" / file
            shutil.copy2(original, self.project / ".git/hooks" / file)
        (self.project / ".git/hooks/pre-push").chmod(0o755)

    def remote(self):
        return self.git("rev-parse", "refs/heads/main", cwd=self.origin)

    def next(self):
        return json.loads(self.command("agentctl", "plan", "next", TASK, "--json").stdout)

    def record(self, stage, note):
        decision = self.next()
        require(decision["step_key"] == stage and decision["state"] == "ready", decision)
        self.command("agentctl", "plan", "record", TASK, stage, "--progress",
                     decision["progress"], "--outcome", "passed", "--note", note)

    def worktree(self):
        raw = self.git("worktree", "list", "--porcelain")
        matches = [part.splitlines()[0][9:] for part in raw.split("\n\n")
                   if f"\nbranch refs/heads/{TASK.lower()}" in part]
        require(len(matches) == 1, ("task worktree", raw))
        return Path(matches[0])

    def start(self):
        if not self.snapshot.exists():
            self.command("shipctl", "start", TASK)
        require(self.snapshot.is_file(), "shipctl start did not save the plan")

    def run_tests(self, reason, work):
        sha = self.git("rev-parse", "HEAD", cwd=work)
        self.command("agentctl", "plan", "test", TASK, "tests",
                     "--", sys.executable, "-B", "-m", "unittest", cwd=work)
        self.test_runs.append({"reason": reason, "git_head": sha})

    def action(self, stage):
        self.log(self.actions, {"stage": stage})
        if stage == "migration":
            self.start()
            self.pre_publication = self.remote()
            board_paths = self.git("diff", "--name-only", self.base, self.pre_publication).splitlines()
            require(all(path.startswith("docs/tasks/") or path == "docs/TASKS.md" for path in board_paths),
                    ("start published code", board_paths))
            old = self.snapshot.read_bytes()
            previous = self.next()
            self.put(".devkit/plans/task.toml", template() + '\n[post_edit]\ntitle = "Новая редакция"\nby = "сам"\ntrace = "слово"\nconfirm = "auto"\n')
            following = self.next()
            require(following["step_key"] == "migration" and
                    following["plan_revision"] == previous["plan_revision"] and
                    self.snapshot.read_bytes() == old, "editing TOML changed an active plan")
            self.edit_before_restart = old
            work = self.worktree()
            (work / "apps/demo/version.txt").write_text("release candidate\n")
            test = work / "test_version.py"
            test.write_text("import unittest\nfrom pathlib import Path\n\n"
                            "class VersionTest(unittest.TestCase):\n"
                            "    def test_release_candidate(self):\n"
                            "        self.assertEqual(Path('apps/demo/version.txt').read_text(), 'release candidate\\n')\n")
            self.git("add", "apps/demo/version.txt", "test_version.py", cwd=work)
            self.git("commit", "-qm", f"feat: {TASK} выпустить тестовую версию", cwd=work)
            self.record(stage, "Добавлена и проверена версия пробного приложения.")
        elif stage == "tests":
            self.run_tests("поручение этапа tests", self.worktree())
        elif stage == "review":
            self.review()
            self.record(stage, "Тестовая модель сверила diff и тест версии.")
        elif stage == "ship":
            self.command("shipctl", "merge", TASK, "--test", f"{sys.executable} -B -m unittest")
            require(self.remote() == self.pre_publication, "merge moved origin without the push stage")
        elif stage == "push":
            self.command("shipctl", "push")
        elif stage == "deploy":
            self.command("shipctl", "deploy", TASK)
        elif stage == "verify":
            sha = self.git("rev-parse", "deployed")
            checked = self.command(sys.executable, "-B", HERE / "release_fixture.py", self.release, "verify",
                                   extra_env={"MATRIX_VERIFY_SHA": sha})
            self.save_verification(sha, checked.stdout.strip())
            self.command("shipctl", "smoke", TASK)
        else:
            raise ValueError(f"unexpected assignment {stage}")

    def save_verification(self, sha, output):
        card = self.project / f"docs/tasks/{TASK}.md"
        card.write_text(card.read_text().rstrip() +
                        f"\n\n## Проверка\n\nПроверена опубликованная ревизия {sha}.\n\n"
                        f"```json\n{output}\n```\n")
        verifier = {"CODEX_THREAD_ID": "fixture-verifier-" + self.root.name.replace("-", "")}
        self.command("agentctl", "stage", TASK, "проверка", "--by", "local-release-fixture",
                     "--note", "Сценарий выполнен отдельным процессом стенда.", extra_env=verifier)
        self.command("agentctl", "stage", TASK, "проверка", "--done", extra_env=verifier)

    def review(self):
        work = self.worktree()
        self.command("taskctl", "review", "level", TASK, "1", "Локальная проверка тестовой версии.", cwd=work)
        audit = work / f"docs/tasks/{TASK}.review-audit.json"
        restore = ("--refresh",) if audit.exists() else ()
        self.command("taskctl", "review", "audit", TASK, "--base", "main", *restore, cwd=work)
        if not audit.exists():
            audit = self.project / f"docs/tasks/{TASK}.review-audit.json"
        content = json.loads(audit.read_text())
        content["architecture"] = {
            "goal": "Проверить тестовое приложение", "decision": "Проверить файл версии",
            "boundaries": "Локальный стенд", "alternative": "Оставить исходную версию",
            "justification": "Сверяется опубликованная версия", "result": "checked",
            "evidence": ["Файл версии и проверка в рабочем дереве"],
        }
        for rule in content["rules"]:
            ident = rule["id"].split(":")[-1]
            reason = "Дифф меняет пробное значение в version.txt и один изолированный unittest."
            rule.update(applicability="not_applicable", result="checked", evidence=[], reason=reason)
            for file in rule.get("files", []):
                file["reason"] = reason
            if ident == "TEST-001":
                rule.update(applicability="applicable", evidence=[{
                    "object": "версия", "location": "test_version.py:6",
                    "observation": "Новая версия проверяется тестом из того же изменения.",
                }])
            if ident not in ("TEST-004", "TEST-005"):
                continue
            obj = "test_release_candidate"
            facts = {
                "test": "Тест читает файл версии из дерева задачи.",
                "dependency": "Нужна файловая система, внешние процессы не участвуют.",
                "unit_selection": "Изолируется проверка локального тестового файла.",
                "integration_selection": "Отдельный стенд проверяет публикацию и версию в bare.",
                "assertion": "Ожидаемое значение задано непосредственно строкой.",
                "boundary": "Проверяется точное совпадение версии с переводом строки.",
                "failure_case": "Исходное значение base не совпадает с ожидаемым.",
                "first": "Единственный тест версии в диффе.",
                "first_level": "Проверка чтения локального файла.",
                "search": "В проекте один test_version.py, второго теста чтения версии нет.",
            }
            checks = {"": ["test", "dependency", "unit_selection", "integration_selection"]} if ident == "TEST-004" else {
                "strength": ["assertion", "boundary", "failure_case"],
                "overlap": ["first", "first_level", "search"],
            }
            rule.update(applicability="applicable", objects=[obj])
            for check, roles in checks.items():
                entry = {"object": obj, "location": "test_version.py:6", "observation": "Сверено по diff.",
                         "result": "checked", "facts": {role: [{"location": "test_version.py:6", "text": facts[role]}]
                                                          for role in roles}}
                if "assertion" in entry["facts"]:
                    entry["facts"]["assertion"][0]["quote"] = (work / "test_version.py").read_text().splitlines()[5].strip()
                if "first" in entry["facts"]:
                    entry["facts"]["first"][0]["related"] = "test_version.py:5"
                    entry["facts"]["first"][0]["quote"] = (work / "test_version.py").read_text().splitlines()[5].strip()
                    entry["facts"]["first_level"][0]["value"] = "component"
                    entry["facts"]["search"][0]["value"] = "integration"
                    entry["facts"]["search"][0]["location"] = "apps/demo/version.txt:1"
                if check:
                    entry["check"] = check
                if check == "overlap":
                    entry["kind"] = "single"
                rule["evidence"].append(entry)
        audit.write_text(json.dumps(content, ensure_ascii=False, indent=2) + "\n")
        self.command("taskctl", "review", "clean", TASK, "Сверены файл версии и его тест.", cwd=work)
        for name in (f"{TASK}.md", f"{TASK}.review-audit.json", f"{TASK}.review.md"):
            path = work / "docs/tasks" / name
            if path.is_file():
                self.git("add", "--", path, cwd=work)
        status = self.git("diff", "--cached", "--name-only", cwd=work)
        if status:
            self.git("commit", "-qm", f"docs: {TASK} записать проверку стенда", cwd=work)
            decision = self.next()
            if decision["step_key"] == "tests" and decision["state"] == "ready":
                self.run_tests("новый HEAD после коммита материалов review", work)

    def request(self):
        return json.loads(self.request_file.read_text()) if self.request_file.exists() else None

    def before_answer(self, notice):
        request = self.request()
        require(request and not request.get("answer"), ("expected real open request", request))
        require(self.remote() == self.base and self.git("rev-parse", "main") != self.base,
                "code must be merged locally while origin waits")
        require(all(sha in notice for sha in [request["base_sha"], request["published_sha"], *request["commits"]]),
                "the original chat did not show every SHA in the real request")
        return request

    def finish(self, question_ids):
        events = release.events(self.release)
        code = [entry for entry in events if entry["event"] == "publication" and entry["apps"]]
        releases = [entry for entry in events if entry["event"] == "launch"]
        probes = [entry for entry in events if entry["event"] == "probe" and entry["state"] == "success"]
        checks = [entry for entry in events if entry["event"] == "verification"]
        require(len(code) == len(releases) == len(checks) == 1 and probes, events)
        sha = code[0]["published_sha"]
        require(all(entry["published_sha"] == sha for entry in releases + probes + checks), events)
        require(self.git("rev-parse", "deployed") == sha and not (self.release / "duplicate-launch").exists(), events)
        decision = self.next()
        require(decision["state"] == "question" and decision["reason"]["code"] == "human_acceptance", decision)
        require(len(question_ids) == (0 if self.autonomous else 1), question_ids)
        stages = [json.loads(line)["stage"] for line in self.actions.read_text().splitlines()]
        expected = list(STEPS)
        if not self.autonomous:
            expected.insert(expected.index("push"), "push")
        require(stages == expected, ("stages were repeated or skipped", stages))
        require("[post_edit]" in (self.project / ".devkit/plans/task.toml").read_text() and
                self.snapshot.read_bytes() == self.edit_before_restart, "active on-disk template was restored or plan was replaced")
        if self.entry == "opencode":
            model_outputs = [json.loads(line)["output"] for line in self.model.read_text().splitlines()]
            expected_calls = len(expected) + 1 + (0 if self.autonomous else 3) + NATIVE_EXTRA_CALLS.get(self.regression, 0)
            require(len(model_outputs) == expected_calls, ("unexpected model calls", model_outputs))
        reasons = {item["step_key"]: item["reason"]["code"] for item in decision.get("skipped", [])}
        require(reasons.get("unmatched") == "skip_paths" and "post_edit" not in stages, reasons)
        summary = {"entry": self.entry, "autonomous": self.autonomous, "regression": self.regression,
                   "questions": question_ids,
                   "restarted_with_modified_template": getattr(self, "restart_confirmed", False),
                   "stage_keys": stages, "test_runs": self.test_runs, "skipped": reasons,
                   "published_sha": sha, "verification": checks[0], "decision": decision, "events": events}
        (self.root / "result.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2) + "\n")
        return summary


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--source", default=HERE.parents[3], type=Path,
                        help="checkout under test (defaults to the containing devkit tree)")
    parser.add_argument("--bin", type=Path, help="directory of binaries built from that checkout")
    parser.add_argument("--artifacts", type=Path, help="parent directory for local results (defaults to TMPDIR)")
    cases = parser.add_mutually_exclusive_group()
    cases.add_argument("--case", action="append", choices=[f"{e}-{a}" for e in CHANNELS for a in ("false", "true")])
    cases.add_argument("--opencode-regression", action="append", choices=NATIVE_REGRESSIONS)
    parser.add_argument("--prepare-only", action="store_true")
    parser.add_argument("--restart", action="store_true", help="restart OpenCode with the edited local template before answering")
    parser.add_argument("--plugin", type=Path, help="override the discovered project plugin for fault probes")
    args = parser.parse_args()
    source = args.source.resolve()
    binary = args.bin.resolve() if args.bin is not None else None
    if args.artifacts is not None:
        args.artifacts.mkdir(parents=True, exist_ok=True)
    suite = Path(tempfile.mkdtemp(prefix="devkit-continuation-", dir=args.artifacts))
    print(suite, flush=True)
    results = []
    if args.opencode_regression:
        selected = [("opencode", False, regression) for regression in args.opencode_regression]
    else:
        selected = [(entry, autonomous, None) for entry in CHANNELS for autonomous in (False, True)
                    if not args.case or f"{entry}-{str(autonomous).lower()}" in args.case]
    for entry, autonomous, regression in selected:
        label = regression or f"{entry}-{str(autonomous).lower()}"
        case = Case(suite, entry, autonomous, source, binary, regression)
        try:
            case.restart = args.restart
            case.prepare()
            if args.prepare_only:
                item = {"case": label, "status": "prepared", "base_sha": case.base}
            else:
                from transports import run
                received = run(case, args.plugin.resolve() if args.plugin else None)
                item = {"case": label, "status": "passed", "revision": received["published_sha"]}
        except Exception as error:
            item = {"case": label, "status": "blocked", "reason": str(error)}
        results.append(item)
        print(json.dumps(item, ensure_ascii=False), flush=True)
        (suite / "results.json").write_text(json.dumps(results, ensure_ascii=False, indent=2) + "\n")
    return int(any(item["status"] == "blocked" for item in results))


if __name__ == "__main__":
    exit(main())
