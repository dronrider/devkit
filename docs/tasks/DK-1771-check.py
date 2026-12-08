#!/usr/bin/env python3
"""Проверка UI-допуска установленным taskctl в отдельном Git-проекте."""

import json
import os
from pathlib import Path
import re
import subprocess
import tempfile


TASK_BODY = """## Что происходит

Исправление меняет один экран синтетического проекта.

## Чего хотим

Проверить допуск через карточку задачи.

## DoD

Результат проверки виден в консоли и JSON.

## Ранг

- Серьёзность 25: синтетический пример.
- Ценность 4: проверка консольного входа.
- Неопределённость 2: известный пользовательский сценарий.
- Поправка на баг 0: пример.
- Рычаг 1: один проект.
"""
SUBJECT = {
    "summary": "Исправить экран заказа",
    "scenarios": {"order": "Покупатель открывает заказ и подтверждает его"},
    "elements": {"button": "Кнопка подтверждения"},
    "constraints": {"contrast": "Сохранить контраст текста"},
    "consumers": {"order": "Экран заказа"},
    "changes": {"appearance": "Использовать выбранное оформление кнопки"},
}
MINOR = {
    "exact_result": "Заменить цвет кнопки существующим токеном primary",
    "preserved_flow": "Сохранить действия, переходы, состояния и обратную связь",
    "accessibility": "Проверить контраст и сохранить назначение элемента",
    "boundary": "Только кнопка на экране заказа",
    "verification": "Сверить токен и проверить состояния кнопки на экране заказа",
}


class Project:
    def __init__(self, parent):
        self.root = parent / "project"
        self.root.mkdir()
        profile = parent / "profile"
        profile.mkdir()
        self.env = {
            key: value for key, value in os.environ.items()
            if not key.startswith(("DEVKIT_", "CLAUDE_", "CODEX_", "GIT_"))
        }
        self.env.update(HOME=str(profile), GIT_CONFIG_NOSYSTEM="1")

    def run(self, *args, ok=True):
        result = subprocess.run(
            args, cwd=self.root, env=self.env, text=True, capture_output=True, timeout=30
        )
        if (result.returncode == 0) != ok:
            raise AssertionError(
                f"{' '.join(args)} завершилась с кодом {result.returncode}\n"
                f"{result.stdout}{result.stderr}"
            )
        return result.stdout.strip()

    def write(self, name, content):
        (self.root / name).write_text(content, encoding="utf-8")

    def configure(self, task, **fields):
        config = self.root.parent / "ui.json"
        config.write_text(json.dumps({"version": 1, **fields}), encoding="utf-8")
        self.run("taskctl", "ui", "set", task, "--file", str(config))

    def check(self, task, status, code):
        passed = status in ("ready", "preparation")
        result = json.loads(self.run("taskctl", "ui", "check", task, "--json", ok=passed))
        actual = (result["task"], result["status"], result["code"])
        assert actual == (task, status, code), result
        readable = self.run("taskctl", "ui", "check", task, ok=passed)
        for part in (task, status, code, result["reason"], result["next"]):
            assert part and part in readable, (result, readable)
        print(f"{task} {status} {code}. {result['reason']}")
        return result


def check(project):
    project.run("git", "init", "-q", "-b", "main")
    project.run("git", "config", "user.name", "DK-1771 smoke")
    project.run("git", "config", "user.email", "dk1771@example.invalid")
    project.run("taskctl", "init", "--prefix", "XR", "--here")
    project.write("task.md", TASK_BODY)
    created = project.run(
        "taskctl", "add", "--title", "Исправить экран заказа", "--type", "task",
        "--rank", "25+4+2+0+1", "--cost", "S", "--accept", "agent", "--body-file", "task.md",
    )
    task = re.search(r"\bXR-\d+\b", created)[0]

    project.configure(task, role="none", reason="Только внутренний журнал",
                      verification="Проверить строки внутреннего журнала")
    project.check(task, "ready", "no-ui")
    project.configure(task, role="preparation", reason="Подготовить макет экрана",
                      verification="Проверить, что правки ограничены файлами дизайна")
    project.check(task, "preparation", "preparation")
    project.configure(task, role="implementation", basis="minor", subject=SUBJECT, minor=MINOR)
    project.check(task, "ready", "minor")

    mock = '<button id="button">Подтвердить заказ</button>\n'
    project.write("docs/mock.html", mock)
    project.write("outside.txt", "Файл вне комплекта\n")
    project.run("git", "add", "docs", "outside.txt")
    project.run("git", "commit", "-qm", "Синтетическая задача и редакция макета")
    revision = project.run("git", "rev-parse", "HEAD")
    project.configure(
        task, role="implementation", basis="design", subject=SUBJECT,
        material={
            "commit": revision,
            "files": ["docs/mock.html"],
            "elements": {"button": "docs/mock.html#button"},
            "view": f"git show {revision}:docs/mock.html",
        },
    )
    project.check(task, "not-ready", "consent-required")
    shown = json.loads(project.run("taskctl", "decide", task, "--ui-present", "--json"))
    assert shown["snapshot"], shown
    project.run(
        "taskctl", "decide", task, "--ui-answer", shown["snapshot"], "--ui-verdict", "approve",
        "--source", "Сообщение 1 синтетического разговора", "--by", "человек",
        "Согласен с предъявленным макетом",
    )
    project.run("git", "add", f"docs/tasks/{task}.md")
    project.run("git", "commit", "-qm", "Согласие на редакцию в синтетическом разговоре")
    approved = project.check(task, "ready", "design-approved")

    project.write("docs/mock.html", '<button id="button">Оплатить заказ</button>\n')
    changed = project.check(task, "not-ready", "material-changed")
    assert changed["previous_material"] == approved["material"], (approved, changed)
    assert changed["material"] and changed["material"] != approved["material"], changed

    project.write("docs/mock.html", mock)
    project.write("outside.txt", "Изменение за пределами комплекта\n")
    restored = project.check(task, "ready", "design-approved")
    assert restored["material"] == approved["material"], (approved, restored)

    (project.root / "docs/mock.html").unlink()
    project.check(task, "error", "material-unavailable")
    project.write("docs/mock.html", mock)

    card = project.root / f"docs/tasks/{task}.md"
    text = card.read_text(encoding="utf-8")
    invalid, count = re.subn(r'("version"\s*:\s*)1\b', r'\g<1>99', text, count=1)
    assert count == 1, "В карточке не найден номер версии раздела «Проектирование UI»"
    card.write_text(invalid, encoding="utf-8")
    project.check(task, "error", "unknown-version")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="dk1771-check-") as directory:
        check(Project(Path(directory)))
