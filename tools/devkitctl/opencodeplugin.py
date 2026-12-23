"""Project registration for native OpenCode continuation."""

from pathlib import Path
import shutil
import subprocess

import corp
import rules

PLUGIN = Path(".opencode/plugins/devkit-continuation.js")
EXCLUDE = "/" + PLUGIN.as_posix()


def check(root, devkit, fix):
    root = Path(root)
    source = (Path(devkit) / "hooks/opencode-continuation.js").resolve()
    path = root / PLUGIN
    profiles, findings = rules.enabled_harnesses(root, Path(devkit) / "kit/harness")
    if any("сужен проектным слоем" not in finding and "сужением не включить" not in finding
           for finding in findings):
        return [], []
    selected = next((profile for name, profile in profiles if name == "opencode"), None)
    enabled = False
    if selected and selected.table("continuation") is not None:
        if selected.str_of("continuation", "adapter") != "opencode":
            return ["неполный профиль продолжения OpenCode"], []
        enabled = "standalone" in selected.arr_of("continuation", "modes") and (root / "docs/TASKS.md").is_file()
    if not enabled and not path.is_symlink():
        return [], []
    if any((root / parent).is_symlink() for parent in PLUGIN.parents if parent != Path(".")):
        return ["%s: каталог плагинов задан ссылкой" % path], []
    try:
        owned = path.is_symlink() and path.resolve() == source
        if not enabled and not owned:
            return [], []
        if (path.exists() or path.is_symlink()) and not owned:
            return ["%s уже занят проектным плагином" % path], []
        tracked = subprocess.run(
            ["git", "-C", str(root), "ls-files", "--", PLUGIN.as_posix()],
            capture_output=True, text=True, check=True, timeout=5,
        )
        if tracked.stdout:
            return ["%s: файл плагина уже в индексе проекта" % path], []
        if not enabled:
            if not fix:
                return ["%s: профиль отключён, локальную ссылку снимает doctor --fix" % path], []
            path.unlink()
            return [], ["%s: отключён плагин OpenCode" % path]
        if not source.is_file():
            return ["не найден плагин OpenCode %s" % source], []
        missing = ["OpenCode: в PATH нужны opencode и agentctl"] if not all(
            shutil.which(name) for name in ("opencode", "agentctl")) else []
        ignored = subprocess.run(["git", "-C", str(root), "check-ignore", "-q", "--no-index", "--",
                                  PLUGIN.as_posix()], capture_output=True, timeout=5)
        if ignored.returncode not in (0, 1):
            return ["%s: не удалось проверить локальное исключение Git" % path], []
        if not fix:
            if not owned or ignored.returncode == 1:
                missing.append("%s: локальный плагин подключает doctor --fix" % path)
            return missing, []
        fixed = []
        if ignored.returncode == 1:
            exclude = corp.exclude_path(root)
            if not exclude:
                return ["OpenCode: не найден локальный файл исключений Git"], []
            exclude = Path(exclude)
            if exclude.is_symlink() or exclude.parent.is_symlink():
                return ["%s: файл исключений Git задан ссылкой" % exclude], []
            exclude.parent.mkdir(parents=True, exist_ok=True)
            previous = exclude.read_bytes() if exclude.exists() else b""
            with exclude.open("ab") as stream:
                if previous and not previous.endswith(b"\n"):
                    stream.write(b"\n")
                stream.write((EXCLUDE + "\n").encode())
            fixed.append("%s: ссылка исключена из индекса Git" % path)
        if not owned:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.symlink_to(source)
            fixed.append("%s: подключён плагин OpenCode" % path)
        return missing, fixed
    except (OSError, RuntimeError, subprocess.SubprocessError) as error:
        return ["%s: %s" % (path, error)], []
