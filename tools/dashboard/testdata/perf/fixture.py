#!/usr/bin/env python3
"""Create an isolated dashboard fixture with a fixed project layout."""
import datetime
import json
import os
from pathlib import Path
import subprocess


def create_fixture(base, project_count=7, document_count=2000):
    base = Path(base)
    base.mkdir(parents=True, exist_ok=False)
    root = base / "projects"
    root.mkdir()
    env = dict(os.environ, HOME=str(base), GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
               GIT_AUTHOR_DATE="2026-01-01T12:00:00+0000", GIT_COMMITTER_DATE="2026-01-01T12:00:00+0000")
    for index in range(project_count):
        project = root / ("project%d" % (index + 1))
        tasks = project / "docs" / "tasks"
        tasks.mkdir(parents=True)
        count = document_count // project_count + (index < document_count % project_count)
        rows = []
        for number in range(1, count + 1):
            task = "XR-%04d" % number
            (tasks / (task + ".md")).write_text("# " + task + ": Проверка\n\n## Что происходит\n\nМатериал стенда.\n", encoding="utf-8")
            rows.append("| %s | Проект %d проверка %d | task | P2 | 30 (25+2+1+0+2) | - | [tasks/%s.md](tasks/%s.md) |" % (task, index + 1, number, task, task))
        board = ("# Стенд: доска (префикс XR)\n\n## In progress\n\nНет.\n\n"
                 "## Check\n\nНет.\n\n## Backlog\n\n"
                 "| ID | Задача | Тип | P | R | Цена | Ссылка |\n"
                 "|---|---|---|---|---|---|---|\n" + "\n".join(rows) +
                 "\n\n## Blocked\n\nНет.\n")
        (project / "docs" / "TASKS.md").write_text(board, encoding="utf-8")
        (project / "docs" / "TASKS-archive.md").write_text("# Архив\n", encoding="utf-8")
        subprocess.run(["git", "init", "-q", "-b", "main", str(project)], env=env, check=True)
        git = ["git", "-C", str(project), "-c", "core.hooksPath=/dev/null",
               "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"]
        subprocess.run(git + ["add", "docs"], env=env, check=True)
        subprocess.run(git + ["commit", "-qm", "fixture"], env=env, check=True)
    project = root / "project1"
    dirname = "".join(c if c.isascii() and (c.isalnum() or c == "-") else "-" for c in str(project))
    sessions = base / ".claude" / "projects" / dirname
    sessions.mkdir(parents=True)
    now = datetime.datetime.now(datetime.timezone.utc).isoformat()
    line = {"type": "user", "message": {"role": "user", "content": "Проверка стенда"},
            "timestamp": now, "gitBranch": "main"}
    transcript = sessions / "perf-chat.jsonl"
    reply = {"type": "assistant", "message": {"role": "assistant", "content": [
        {"type": "text", "text": "Сообщение готовности стенда"}]},
        "timestamp": now, "gitBranch": "main"}
    transcript.write_text(json.dumps(line, ensure_ascii=False) + "\n" +
                          json.dumps(reply, ensure_ascii=False) + "\n", encoding="utf-8")
    other = {"type": "user", "message": {"role": "user", "content": "Другой чат стенда"},
             "timestamp": now, "gitBranch": "main"}
    (sessions / "perf-other.jsonl").write_text(json.dumps(other, ensure_ascii=False) + "\n", encoding="utf-8")
    registry = base / ".devkit" / "sessions.log"
    registry.parent.mkdir()
    registry.write_text(now + " сессия perf-chat задача - проект project1 дерево " + str(project) +
                        " транскрипт " + str(transcript) + " источник заказ повод startup tmux chat-dk1879\n", encoding="utf-8")
    return root

if __name__ == "__main__":
    import sys
    create_fixture(sys.argv[1])
