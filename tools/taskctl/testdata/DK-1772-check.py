#!/usr/bin/env python3
"""Прогон ворот UI установленными taskctl и shipctl на временной доске."""

import copy
import json
from pathlib import Path
import re
import runpy
import shlex
import subprocess
import tempfile


shared = runpy.run_path(str(Path(__file__).with_name("DK-1771-check.py")))
Project = shared["Project"]
TASK_BODY, SUBJECT, MINOR = (shared[k] for k in ("TASK_BODY", "SUBJECT", "MINOR"))
BOARD = "docs/TASKS.md"
POLICY = "docs/.ui-policy.json"
MOCK = "docs/mock.html"
APPROVED = '<button id="button">Подтвердить заказ</button>\n'
CHANGED = '<button id="button">Оплатить заказ</button>\n'


class Board(Project):
    def __init__(self, parent):
        super().__init__(parent)
        self.env.pop("TMUX", None)
        self.env["TMUX_TMPDIR"] = str(parent)
        self.env["DEVKIT_HOME"] = str(Path(__file__).resolve().parents[3])
        self.run("git", "init", "-q", "-b", "main")
        self.run("git", "config", "user.name", "DK-1772 smoke")
        self.run("git", "config", "user.email", "dk1772@example.invalid")
        self.run("taskctl", "init", "--prefix", "XR", "--here")
        self.write("task.md", TASK_BODY)
        self.write(MOCK, APPROVED)
        self.commit("Начальная доска и материал")

    def commit(self, message):
        self.run("git", "add", "docs")
        self.run("git", "commit", "-qm", message)
        return self.run("git", "rev-parse", "HEAD")

    def add(self, title, acceptance="agent", rank="25+4+1+0+1"):
        barrier = ["--barrier", "согласие"] if acceptance == "user" else []
        out = self.run("taskctl", "add", "--title", title, "--type", "task",
                       "--rank", rank, "--cost", "S", "--accept", acceptance,
                       "--body-file", "task.md", "--defer-ui-classification", *barrier)
        return re.search(r"\bXR-\d+\b", out)[0]

    def activate(self):
        baseline = self.run("git", "rev-parse", "HEAD")
        self.write(POLICY, json.dumps({"version": 1, "board_commit": baseline}))
        self.commit("Включение политики UI")

    def material(self):
        revision = self.run("git", "rev-parse", "HEAD")
        return {"commit": revision, "files": [MOCK],
                "elements": {"button": f"{MOCK}#button"}, "view": f"git show {revision}:{MOCK}"}

    def approve(self, task):
        shown = json.loads(self.run("taskctl", "decide", task, "--ui-present", "--json"))
        self.run("taskctl", "decide", task, "--ui-answer", shown["snapshot"],
                 "--ui-verdict", "approve", "--source", "Реплика 1 тестового разговора",
                 "--by", "человек", "Согласен с предъявленным снимком")
        return shown

    def state(self, task):
        return (
            (self.root / BOARD).read_bytes(),
            (self.root / f"docs/tasks/{task}.md").read_bytes(),
            self.run("git", "show-ref"),
            self.run("git", "worktree", "list", "--porcelain"),
        )

    def refused(self, task, code, *argv):
        before = self.state(task)
        result = subprocess.run(argv, cwd=self.root, env=self.env, capture_output=True,
                                text=True, timeout=30)
        text = result.stdout + result.stderr
        assert result.returncode and code in text, (argv, code, result.returncode, text)
        assert self.state(task) == before, argv
        print(f"{task} {' '.join(argv[:2])} отказ {code}, доска и Git без изменений")

    def gates(self, task, code):
        self.refused(task, code, "taskctl", "move", task, "in-progress", "--dry-run")
        self.refused(task, code, "taskctl", "move", task, "in-progress", "-m", f"{task} старт")
        self.refused(task, code, "shipctl", "start", task)

    def committed_admission(self, task):
        card = self.run("git", "show", f"HEAD:docs/tasks/{task}.md")
        _, _, section = card.partition("## Проектирование UI\n")
        return json.loads(section.split("```json\n", 1)[1].split("\n```", 1)[0])["admissions"][-1]

    def select(self, task):
        out = self.run("taskctl", "slot", "--limit", "1")
        assert out.splitlines()[0] == f"slot: {task}", out
        return out


def design_flow(p):
    p.activate()
    task = p.add("Экран заказа", rank="50+8+1+0+4")
    independent = p.add("Внутренний журнал")
    p.configure(independent, role="none", reason="Внутренний журнал",
                verification="Сверить строку журнала")
    p.gates(task, "classification-required")
    p.configure(task, role="implementation", basis="design", subject=SUBJECT)
    p.gates(task, "design-required")
    material = p.material()
    p.configure(task, role="implementation", basis="design", subject=SUBJECT, material=material)
    p.gates(task, "consent-required")
    choice = p.select(independent)
    assert "consent-required" in choice, choice
    shown = p.approve(task)
    agreement = p.commit(f"{task} согласованный предмет и материал")
    p.check(task, "ready", "design-approved")
    p.select(task)
    p.write(MOCK, CHANGED)
    p.gates(task, "material-changed")
    p.refused(task, "material-changed", "taskctl", "run", task)
    choice = p.select(independent)
    assert "material-changed" in choice, choice
    p.write(MOCK, APPROVED)
    p.write("docs/unselected.html", "<p>Невыбранный вариант</p>\n")
    p.check(task, "ready", "design-approved")
    p.run("taskctl", "move", task, "in-progress", "--dry-run")
    p.run("shipctl", "start", task)
    root = p.root.with_name(p.root.name + "-" + task.lower())
    assert root.is_dir(), root
    receipt = p.committed_admission(task)
    assert receipt["commit"] == agreement and receipt["snapshot"] == shown["snapshot"], receipt
    p.run("git", "-C", str(root), "commit", "--allow-empty", "-qm", "Рабочий коммит")
    blob = p.run("git", "rev-parse", f"{material['commit']}:{MOCK}")
    trace = root.parent / "git-trace.jsonl"
    p.env["GIT_TRACE2_EVENT"] = str(trace)
    try:
        p.run("taskctl", "ui", "check", task, "--work")
    finally:
        del p.env["GIT_TRACE2_EVENT"]
    commands = (json.loads(line).get("argv", []) for line in trace.read_text().splitlines())
    reads = [argv for argv in commands if argv[-3:] == ["cat-file", "blob", blob]]
    assert len(reads) == 1, reads
    assert Path(reads[0][reads[0].index("-C") + 1]).resolve() == root.resolve(), reads
    p.refused(task, "профил", "taskctl", "-C", str(root), "run", task,
              "--harness", "dk1772-test-missing")
    (root / MOCK).write_text(CHANGED, encoding="utf-8")
    for argv in (
        ("shipctl", "start", task),
        ("taskctl", "run", task),
        ("shipctl", "merge", task, "--test", "true"),
        ("taskctl", "move", task, "check"),
    ):
        p.refused(task, "material-changed", *argv)
        assert (root / MOCK).read_text(encoding="utf-8") == CHANGED
    (root / MOCK).unlink()
    p.refused(task, "material-unavailable", "shipctl", "start", task)


def capture_failures(p):
    p.activate()
    task = p.add("Старт согласованного экрана")
    p.configure(task, role="implementation", basis="design", subject=SUBJECT, material=p.material())
    p.approve(task)
    ready = p.commit("Согласованный снимок")
    branch = task.lower()
    p.run("git", "branch", branch)
    fixture = p.root.with_name("changed")
    p.run("git", "worktree", "add", "--detach", str(fixture), ready)
    (fixture / MOCK).write_text(CHANGED, encoding="utf-8")
    p.run("git", "-C", str(fixture), "commit", "-qam", "Изменённый макет")
    altered = p.run("git", "-C", str(fixture), "rev-parse", "HEAD")
    p.run("git", "worktree", "remove", str(fixture))
    hook = p.root / ".git/hooks/pre-commit"
    hook.write_text("#!/bin/sh\nexit 13\n", encoding="utf-8")
    hook.chmod(0o755)
    p.refused(task, "коммит захвата UI", "taskctl", "move", task, "in-progress", "-m", f"{task} старт")
    assert not p.run("git", "status", "--porcelain", "--untracked-files=no")
    before = p.state(task)
    hook.write_text(f"#!/bin/sh\ngit update-ref refs/heads/{branch} {altered} {ready}\n",
                    encoding="utf-8")
    result = subprocess.run(("shipctl", "start", task), cwd=p.root, env=p.env,
                            capture_output=True, text=True, timeout=30)
    assert result.returncode and "snapshot-changed" in result.stderr, result
    after = p.state(task)
    assert before[:2] == after[:2] and before[3] == after[3], (before, after)
    assert p.run("git", "rev-parse", "HEAD") == ready
    assert p.run("git", "rev-parse", branch) == altered
    assert not p.run("git", "status", "--porcelain", "--untracked-files=no")
    hook.unlink()
    p.refused(task, "material-changed", "taskctl", "move", task, "in-progress", "--dry-run")
    p.run("git", "update-ref", f"refs/heads/{branch}", ready, altered)
    card = f"docs/tasks/{task}.md"
    original = (p.root / card).read_text(encoding="utf-8")
    changed_card = p.root.with_name("changed-card.md")
    edited = original.replace(SUBJECT["summary"], "Другой предмет согласия")
    assert edited != original
    changed_card.write_text(edited, encoding="utf-8")
    hook.write_text("#!/bin/sh\ncp " + shlex.quote(str(changed_card)) + " " + shlex.quote(card)
                    + "\ngit add -- " + shlex.quote(card) + "\n", encoding="utf-8")
    hook.chmod(0o755)
    result = subprocess.run(("taskctl", "move", task, "in-progress", "-m", f"{task} старт"),
                            cwd=p.root, env=p.env, capture_output=True, text=True, timeout=30)
    assert result.returncode and card in result.stderr, result
    assert before[0] == p.state(task)[0]
    assert p.run("git", "rev-parse", "HEAD") == ready
    assert (p.root / card).read_text(encoding="utf-8") == edited
    assert not p.run("git", "diff", "--cached", "--name-only")
    p.write(card, original)
    hook.unlink()
    p.run("shipctl", "start", task)
    print(f"{task} отказ коммита и смена ref оставили захват повторяемым")


def capture_ownership(p):
    p.activate()
    task = p.add("Согласованная задача")
    p.configure(task, role="implementation", basis="design", subject=SUBJECT, material=p.material())
    p.approve(task)
    base = p.commit("Согласованный снимок")
    fixture = p.root.with_name("neighbour")
    p.run("git", "worktree", "add", "--detach", str(fixture), base)
    p.run("git", "-C", str(fixture), "commit", "--allow-empty", "-qm", "Коммит соседней операции")
    other = p.run("git", "-C", str(fixture), "rev-parse", "HEAD")
    p.run("git", "worktree", "remove", str(fixture))
    hook = p.root / ".git/hooks/post-commit"
    hook.write_text(f'#!/bin/sh\ngit update-ref -m "соседняя операция" HEAD {other}\n',
                    encoding="utf-8")
    hook.chmod(0o755)
    result = subprocess.run(("taskctl", "move", task, "in-progress", "-m", f"{task} старт"),
                            cwd=p.root, env=p.env, capture_output=True, text=True, timeout=30)
    assert result.returncode and "вершина Git изменилась" in result.stderr, result
    assert p.run("git", "rev-parse", "HEAD") == other
    print(f"{task} при отказе сохранён коммит соседней операции")


def other_bases(p):
    source = p.add("Макет", acceptance="user")
    p.activate()
    material = p.material()
    p.configure(source, role="preparation", reason="Подготовить макет",
                verification="Сверить только файлы комплекта", basis="design",
                subject=SUBJECT, material=material)
    p.check(source, "preparation", "preparation")
    p.run("taskctl", "move", source, "in-progress", "--dry-run")
    p.approve(source)
    target = p.add("Реализация по макету")
    p.configure(target, role="implementation", basis="design",
                subject=SUBJECT, material=material, consent_task=source)
    p.gates(target, "prerequisite-open")
    # Снимок завершённой пользовательской приёмки в синтетической истории.
    board = (p.root / BOARD).read_text(encoding="utf-8")
    p.write(BOARD, "".join(line for line in board.splitlines(keepends=True)
                           if not line.startswith(f"| {source} |")))
    archive = (p.root / "docs/TASKS-archive.md").read_text(encoding="utf-8")
    p.write("docs/TASKS-archive.md", archive.rstrip() + (
        f"\n| {source} | Макет [приёмка: user] | task | P2 | 2026-01-01 |"
        f" [tasks/{source}.md](tasks/{source}.md) | 32 | S | user |\n"
    ))
    p.commit("Снимок закрытой задачи дизайна")
    p.check(target, "ready", "design-approved")
    p.run("taskctl", "move", target, "in-progress", "--dry-run")

    minor = p.add("Точный цвет")
    p.configure(minor, role="implementation", basis="minor", subject=SUBJECT, minor=MINOR)
    p.commit(f"{minor} точные границы")
    p.check(minor, "ready", "minor")
    p.run("taskctl", "move", minor, "in-progress", "--dry-run")
    card = p.root / f"docs/tasks/{minor}.md"
    card.write_text(card.read_text(encoding="utf-8").replace(MINOR["boundary"], ""),
                    encoding="utf-8")
    p.gates(minor, "minor-incomplete")

    waiver = p.add("Разрешение без макета")
    limits = {"boundary": "Экран заказа", "acceptance": "Проверить контраст"}
    p.configure(waiver, role="implementation", basis="waiver", subject=SUBJECT, waiver=limits)
    p.approve(waiver)
    p.commit(f"{waiver} разрешение")
    p.check(waiver, "ready", "waiver-approved")
    p.run("taskctl", "move", waiver, "in-progress", "--dry-run")
    revised = copy.deepcopy(SUBJECT)
    revised["scenarios"]["extra"] = "Покупатель подтверждает оплату"
    p.configure(waiver, role="implementation", basis="waiver", subject=revised, waiver=limits)
    p.gates(waiver, "subject-changed")


def history(p):
    old = p.add("Историческое начало")
    parked = p.add("Парковка до старта")
    p.commit("Исходные строки")
    p.run("taskctl", "move", old, "in-progress", "-m", f"{old} взята до политики")
    transition = p.run("git", "rev-parse", "HEAD")
    p.run("taskctl", "move", old, "blocked", "--reason", "вопрос: тестовый",
          "-m", f"{old} запаркована после начала")
    p.run("taskctl", "move", parked, "blocked", "--reason", "вопрос: тестовый",
          "-m", f"{parked} запаркована до начала")
    p.activate()
    p.run("taskctl", "move", old, "in-progress", "--dry-run")
    p.refused(parked, "classification-required", "taskctl", "move", parked,
              "in-progress", "--dry-run")

    p.run("taskctl", "move", old, "in-progress", "-m", f"{old} продолжить работу")
    receipt = p.committed_admission(old)["historical"]
    assert (receipt["transition"], receipt["from"], receipt["to"]) == (
        transition, "backlog", "in-progress",
    ), receipt
    full = p.root
    shallow = full.with_name("shallow")
    p.run("git", "clone", "-q", "--depth", "1", full.as_uri(), str(shallow))
    p.root = shallow
    p.refused(old, "historical-start-unconfirmed", "taskctl", "move", old, "in-progress", "--dry-run")


if __name__ == "__main__":
    for scenario in (design_flow, capture_failures, capture_ownership, other_bases, history):
        with tempfile.TemporaryDirectory(prefix="dk1772-check-") as directory:
            scenario(Board(Path(directory)))
    print("DK-1772: ворота UI и исходы перехода проверены")
