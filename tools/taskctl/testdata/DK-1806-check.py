#!/usr/bin/env python3
"""Проверка прямого создания с политикой UI на отдельной доске."""

import json
from pathlib import Path
import re
import runpy
import subprocess
import tempfile

shared = runpy.run_path(str(Path(__file__).with_name("DK-1772-check.py")))
Board = shared["Board"]
TASK_BODY = shared["TASK_BODY"]

with tempfile.TemporaryDirectory() as directory:
    project = Board(Path(directory))
    project.activate()
    before = (project.root / "docs/TASKS.md").read_bytes()
    args = ("taskctl", "add", "--title", "Проверка", "--type", "task",
            "--rank", "25+4+2+0+1", "--accept", "agent", "--body-file", "task.md")
    refusal = subprocess.run(args, cwd=project.root, env=project.env, text=True, capture_output=True, timeout=30)
    assert refusal.returncode and "Проектирование UI" in refusal.stdout + refusal.stderr, refusal
    assert (project.root / "docs/TASKS.md").read_bytes() == before
    assert not list((project.root / "docs/tasks").glob("XR-*.md"))
    project.write("task.md", TASK_BODY + '''\n## Проектирование UI\n\n```json\n{"version":1,"role":"none","reason":"UI не меняется","verification":"Проверить прежний сценарий"}\n```\n''')
    output = project.run(*args)
    task = re.search(r"\bXR-\d+\b", output)[0]
    assert task == "XR-001", task
    result = json.loads(project.run("taskctl", "ui", "check", task, "--json"))
    assert (result["status"], result["code"]) == ("ready", "no-ui"), result
    print(f"{task}: отказ без раздела, затем ready / no-ui; номер сохранён")
