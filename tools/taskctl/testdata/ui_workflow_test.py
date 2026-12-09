#!/usr/bin/env python3
"""Путь от подготовленных карточек до сверки реализации в подключённом проекте."""

import json
from pathlib import Path
import re
import runpy
import subprocess
import sys
import tempfile


HERE = Path(__file__).resolve().parent
DEVKIT = HERE.parents[2]
previous = runpy.run_path(str(HERE / "DK-1772-check.py"))
Board = previous["Board"]
TASK_BODY, SUBJECT, MINOR = (previous[k] for k in ("TASK_BODY", "SUBJECT", "MINOR"))
MOCK, APPROVED, CHANGED = (previous[k] for k in ("MOCK", "APPROVED", "CHANGED"))


def classify(role, **fields):
    return {"version": 1, "role": role, **fields}


def proposal(key, name, classification, **fields):
    block = "## Проектирование UI\n\n```json\n" + json.dumps(classification) + "\n```\n\n"
    return {
        "id": key,
        "revision": 1,
        "outcome": "add",
        "title": name,
        "text": TASK_BODY.replace("## DoD", block + "## DoD"),
        "board_type": "task",
        "rank": "25+4+2+0+1",
        "size": "S",
        "accept": "agent",
        **fields,
    }


class ConnectedBoard(Board):
    def __init__(self, parent):
        previous["Project"].__init__(self, parent)
        self.env.pop("TMUX", None)
        self.env.update(TMUX_TMPDIR=str(parent), DEVKIT_HOME=str(DEVKIT))
        self.run("git", "init", "-q", "-b", "main")
        self.run("git", "config", "user.name", "DK-1773 smoke")
        self.run("git", "config", "user.email", "dk1773@example.invalid")
        self.devkitctl = DEVKIT / "tools/devkitctl/devkitctl.py"
        # Подключение раскладывает рабочие хуки. На этой доске коммиты и
        # согласия принадлежат только фикстуре.
        self.run("python3", str(self.devkitctl), "new", "--prefix", "XR")
        self.run("git", "config", "core.hooksPath", str(parent / "fixture-hooks"))
        self.run("git", "add", "AGENTS.md")
        self.commit("Подключение проекта")

    def run(self, *args, ok=True, data=None):
        result = subprocess.run(args, input=data, cwd=self.root, env=self.env,
                                text=True, capture_output=True, timeout=45)
        if (result.returncode == 0) != ok:
            raise AssertionError(f"{args} завершилась с кодом {result.returncode}\n"
                                 f"{result.stdout}{result.stderr}")
        return result.stdout.strip()

    def json_call(self, *args, data=None):
        return json.loads(self.run("taskctl", *args,
                                   data=json.dumps(data) if data is not None else None))


PREPARATION = {
    "reason": "Подготовить макет и поток экрана заказа",
    "verification": "Сверить исходники изменений. Правки есть только в комплекте дизайна.",
}


def groom(board):
    request = "Подготовить экран заказа, цвет кнопки и внутренний журнал"
    draft = re.search(r"\bXR-\d+\b", board.run("taskctl", "draft", request))[0]
    base = board.json_call("draft", "prepared", draft)["snapshot"]
    board.json_call(
        "draft", "prepared", "save", draft, "--base", base,
        data={
            "complete": True,
            "conclusion": "Новый экран ждёт проекта, цвет и журнал можно менять отдельно.",
            "proposals": [
                proposal("design", "Подготовить экран заказа", classify("preparation", **PREPARATION),
                         board_type="LLD", accept="user", barrier="согласие"),
                proposal("screen", "Добавить экран заказа",
                         classify("implementation", basis="design", subject=SUBJECT), after=["design"]),
                proposal("color", "Вернуть цвет существующей кнопки",
                         classify("implementation", basis="minor", subject=SUBJECT, minor=MINOR)),
                proposal("log", "Пополнить внутренний журнал",
                         classify("none", reason="Журнал внутренний", verification="Сверить строки журнала")),
            ],
        },
    )
    question = board.json_call("draft", "prepared", "ask", draft)["prepared"]
    sources = question["sources"]
    answer = board.json_call(
        "draft", "prepared", "answer", draft,
        data={
            "tree": question["tree"],
            "snapshots": [{"source": s["source"], "digest": s["basis"], "revision": s["revision"]}
                          for s in sources],
            "decisions": [{"source": s["source"], "proposal": p["id"], "revision": p["revision"],
                           "action": "accept"} for s in sources for p in s["proposals"]],
        },
    )
    ids = {r["proposal"]: r["ids"][0] for r in answer["results"]}
    by_title = {p["title"]: p for p in sources[0]["proposals"]}
    design = by_title["Подготовить экран заказа"]
    screen = by_title["Добавить экран заказа"]
    assert design["board_type"] == "LLD" and design["accept"] == "user", design
    assert design["barrier"] == "согласие" and screen["after"] == [design["id"]], screen
    return (ids[design["id"]], ids[screen["id"]],
            ids[by_title["Вернуть цвет существующей кнопки"]["id"]],
            ids[by_title["Пополнить внутренний журнал"]["id"]])


def verify_implementation(board, task, capture, first, design, shown):
    receipt = board.committed_admission(task)
    agreement = receipt["commit"]
    board.run("git", "merge-base", "--is-ancestor", agreement, f"{capture}^")
    board.run("git", "merge-base", "--is-ancestor", first, agreement)
    assert first != agreement and agreement != capture, receipt
    historical_card = board.run("git", "show", f"{first}:docs/tasks/{task}.md")
    assert '"admissions"' not in historical_card and '"material"' not in historical_card
    archive = board.run("git", "show", f"{agreement}:docs/TASKS-archive.md")
    assert design in archive and "[приёмка: user]" in archive, archive
    assert receipt["snapshot"] == shown["snapshot"] and receipt["material"] == shown["material"], receipt
    assert receipt["subject"] != shown["subject"], receipt
    material_path = shown["classification"]["material"]["files"][0]
    material_commit = shown["classification"]["material"]["commit"]
    approved = board.run("git", "show", f"{material_commit}:{material_path}") + "\n"
    tree = board.root.with_name(board.root.name + "-" + task.lower())
    implementation = tree / "screen.html"
    implementation.write_text(approved, encoding="utf-8")
    assert approved == implementation.read_text(encoding="utf-8") == APPROVED
    implementation.write_text(CHANGED, encoding="utf-8")
    assert implementation.read_text(encoding="utf-8") != approved
    implementation.write_text(approved, encoding="utf-8")
    print(f"{task} коммит захвата после согласия. Сверка отличает реализацию от изменения эталона.")


def check_flow(parent):
    board = ConnectedBoard(parent)
    board.activate()
    design, task, color, log = groom(board)
    first = board.commit(f"{task} оформлена карточка")
    board.check(design, "preparation", "preparation")
    board.check(task, "not-ready", "design-required")
    board.check(color, "ready", "minor")
    board.check(log, "ready", "no-ui")

    board.run("taskctl", "move", design, "in-progress", "-m", f"{design} подготовка")
    card = f"docs/tasks/{design}.md"
    lld = f"docs/lld/{design}-order-screen.md"
    (board.root / lld).parent.mkdir(exist_ok=True)
    board.write(lld, f"# {design} Экран заказа\n\n"
                f"Заказ подтверждается на [экране](../mock.html).\n\n"
                f"## Нарезка\n\n- {task} Добавить экран заказа.\n")
    doc = (board.root / card).read_text(encoding="utf-8")
    heading, line, rest = doc.partition("\n")
    board.write(card, heading + line + f"\nДизайн: [Экран заказа](../lld/{Path(lld).name})\n" + rest)
    board.write(MOCK, APPROVED)
    board.commit(f"{design} редакция макета и нарезка")
    material = board.material()
    broader_subject = {**SUBJECT, "scenarios": {**SUBJECT["scenarios"], "return": "Вернуться к корзине"}}
    board.configure(design, role="preparation", **PREPARATION, basis="design",
                    subject=broader_subject, material=material)
    board.configure(task, role="implementation", basis="design", subject=SUBJECT,
                    material=material, consent_task=design)
    board.check(task, "not-ready", "prerequisite-open")
    shown = board.approve(design)
    board.commit(f"{design} согласованный снимок тестового разговора")
    board.refused(task, design, "taskctl", "move", task, "in-progress", "--dry-run")
    board.check(task, "not-ready", "prerequisite-open")
    doc = (board.root / card).read_text(encoding="utf-8")
    barrier = next(line for line in doc.splitlines() if "барьер «согласие»" in line)
    doc = doc.replace(barrier, barrier + "\n  - субагент-критик: не годится, редакцию выбирает человек")
    board.write(card, doc + "\n## Сценарий проверки\n\n"
                + "Открыть редакцию макета из снимка и согласовать показанный переход.\n")
    board.commit(f"{design} сценарий приёмки макета")
    board.run("taskctl", "close", design, "-m", f"{design} закрыта после тестовой приёмки")
    board.check(task, "ready", "design-approved")
    board.run("shipctl", "start", task)
    capture = board.run("git", "rev-parse", "HEAD")
    verify_implementation(board, task, capture, first, design, shown)
    board.run("taskctl", "lint")
    print("Доска после груминга, приёмки дизайна и запуска проходит taskctl lint.")


def check_layout(parent):
    # В установке эталоном служит основной чекаут. Отдельное дерево выпуска
    # позволяет проверить именно редакцию сценария, какую бы ветку ни гоняли.
    release = parent / "release"
    release.mkdir()
    archive = subprocess.check_output(("git", "-C", str(DEVKIT), "archive", "HEAD"))
    subprocess.run(("tar", "-xf", "-", "-C", str(release)), input=archive, check=True)
    script = release / "tools/devkitctl/devkitctl.py"
    board = ConnectedBoard(parent)
    board.run("git", "-C", str(release), "init", "-q", "-b", "main")
    board.run("git", "-C", str(release), "add", "-A")
    result = board.run(sys.executable, str(script), "doctor", "--layout", "-C", str(release))
    assert "раскладка в порядке" in result, result

    installer = """
import json
from pathlib import Path
import sys

script = Path(sys.argv[1])
sys.path.insert(0, str(script.parent))
import devkitctl

profile_path = script.parents[2] / "kit/harness/claude-code.toml"
profile = devkitctl.rules.harness.parse(profile_path.name, profile_path.read_text(encoding="utf-8"))
paths, problems = devkitctl.contour_paths("claude-code", profile, {})
assert not problems, problems
skills, agents = paths[devkitctl.AXIS_SKILLS[0]], paths[devkitctl.AXIS_AGENTS[0]]
for check, target in ((devkitctl.check_skills, skills), (devkitctl.check_agent_defs, agents)):
    findings, _ = check(True, target)
    assert not findings, findings
    assert check(False, target) == ([], [])
print(json.dumps([str(skills), str(agents)]))
"""
    skills, agents = map(Path, json.loads(board.run(sys.executable, "-c", installer, str(script))))
    for name in ("board-groom/SKILL.md", "goal-cut/SKILL.md", "board-task/SKILL.md", "board-task/ui.md"):
        assert (skills / name).read_bytes() == (DEVKIT / "kit/skills" / name).read_bytes(), name
    for source in (DEVKIT / "kit/agents").glob("*.md"):
        assert (agents / source.name).read_bytes() == source.read_bytes(), source
    print("Doctor подтверждает комплект установленных скиллов, спутник UI и определения агентов.")


if __name__ == "__main__":
    for check in (check_flow, check_layout):
        with tempfile.TemporaryDirectory(prefix="dk1773-check-") as temp:
            check(Path(temp))
