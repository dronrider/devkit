"""Project registrations for the Codex continuation adapter."""

import json
import os
from pathlib import Path
import shutil
import stat
import tempfile

import rules

EVENTS = ("SessionStart", "UserPromptSubmit", "Stop", "Interrupt")
COMMAND = "agentctl codex hook"


def registrations(document, enabled):
    hooks = document.get("hooks", {})
    if not isinstance(hooks, dict):
        raise ValueError("поле hooks должно быть объектом")
    after = dict(hooks)
    for event in EVENTS:
        groups = hooks.get(event, [])
        if not isinstance(groups, list):
            raise ValueError("поле %s должно быть списком" % event)
        handlers = []
        found = False
        for group in groups:
            if not isinstance(group, dict) or not isinstance(group.get("hooks"), list):
                raise ValueError("описание %s должно содержать список hooks" % event)
            kept = []
            for handler in group["hooks"]:
                if not isinstance(handler, dict):
                    raise ValueError("обработчик %s должен быть объектом" % event)
                if handler.get("type") == "command" and handler.get("command") == COMMAND:
                    if not enabled or found:
                        continue
                    found = True
                    handler = dict(handler, timeout=105 if event == "Stop" else 3)
                    handler.pop("async", None)
                kept.append(handler)
            if kept or not group["hooks"]:
                handlers.append(dict(group, hooks=kept))
        if enabled and not found:
            handlers.append({"hooks": [
                {"type": "command", "command": COMMAND, "timeout": 105 if event == "Stop" else 3},
            ]})
        if handlers or event in hooks and not groups:
            after[event] = handlers
        else:
            after.pop(event, None)
    return dict(document, hooks=after) if after or "hooks" in document else document


def check(root, devkit, fix):
    root = Path(root)
    path = root / ".codex" / "hooks.json"
    profiles, findings = rules.enabled_harnesses(root, Path(devkit) / "kit" / "harness")
    if findings:
        # A partially read profile list does not prove an adapter is disabled.
        return [], []
    enabled = False
    for name, profile in profiles:
        if name != "codex" or profile.table("continuation") is None:
            continue
        modes = profile.arr_of("continuation", "modes")
        if profile.str_of("continuation", "adapter") != "codex" or not modes or (
                set(modes) - {"managed", "standalone"}):
            return ["неполный профиль продолжения Codex, хуки сохранены"], []
        enabled = (root / "docs" / "TASKS.md").is_file() and "standalone" in modes
    try:
        if not enabled and not path.exists():
            return [], []
        before = json.loads(path.read_text(encoding="utf-8")) if path.exists() else {}
        if not isinstance(before, dict):
            raise ValueError("ожидался объект JSON")
        after = registrations(before, enabled)
        if after != before:
            if not fix:
                return ["%s: сверить проектные хуки Codex через devkitctl doctor --fix" % path], []
            write_config(path, after)
            fixed = ["%s: обновлены проектные хуки Codex" % path]
        else:
            fixed = []
    except (OSError, ValueError) as err:
        return ["%s: %s" % (path, err)], []
    missing = ["%s: проверить путь agentctl для хуков Codex" % path] if enabled and not shutil.which("agentctl") else []
    return missing, fixed


def write_config(path, document):
    path.parent.mkdir(parents=True, exist_ok=True)
    if path.is_symlink():
        raise ValueError("проектный файл хуков задан ссылкой")
    mode = stat.S_IMODE(path.stat().st_mode) if path.exists() else 0o644
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent, delete=False) as out:
        temp = Path(out.name)
        try:
            print(json.dumps(document, indent=2, ensure_ascii=False), file=out)
            out.flush()
            temp.chmod(mode)
            os.replace(temp, path)
        finally:
            temp.unlink(missing_ok=True)
