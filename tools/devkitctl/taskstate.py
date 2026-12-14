"""Устойчивое состояние задачи, общий формат с internal/taskstate."""
import contextlib
import fcntl
import hashlib
import json
import os
import re
import tempfile
import time
from datetime import datetime, timezone
from pathlib import Path


def path(home, root, task):
    task = task.upper().strip()
    if not home or not re.fullmatch(r"[A-Z][A-Z0-9]*-[0-9]+", task):
        raise ValueError("нет дома либо неверный ID задачи")
    canonical = os.path.realpath(root)
    key = hashlib.sha256(canonical.encode()).hexdigest()
    return Path(home) / ".devkit" / "task-state" / key / (task + ".json")


def _read_file(name):
    fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW)
    with os.fdopen(fd, encoding="utf-8") as stream:
        raw = stream.read(65537)
    if len(raw) > 65536:
        raise ValueError("слишком большое состояние задачи")
    return json.loads(raw)


def read(home, root, task):
    data = _read_file(path(home, root, task))
    if (not isinstance(data, dict) or data.get("version") != 1 or
            data.get("root") != os.path.realpath(root) or
            data.get("task") != task.upper() or
            type(data.get("stopped")) is not bool):
        raise ValueError("чужое либо неизвестное состояние задачи")
    return data


def legacy_app_pass(home, task, started):
    """Читает незавершённый проход прежнего дашборда по журналу оболочки."""
    since_ns = None
    try:
        match = re.fullmatch(r"(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})", started or "")
        if match:
            offset = "+00:00" if match[3] == "Z" else match[3]
            since = datetime.fromisoformat(match[1] + offset).astimezone(timezone.utc)
            delta = since - datetime(1970, 1, 1, tzinfo=timezone.utc)
            after = delta.days * 86400 + delta.seconds
            fraction = int(((match[2] or "") + "000000000")[:9])
            since_ns = after * 1_000_000_000 + fraction
    except (TypeError, ValueError, OverflowError):
        pass
    try:
        with (home / ".devkit" / "heads" / (task + ".log")).open("rb") as log:
            stat = os.fstat(log.fileno())
            if since_ns is not None and stat.st_mtime_ns < since_ns:
                return False
            log.seek(max(0, stat.st_size - 64 * 1024))
            lines = log.read(64 * 1024).decode("utf-8", errors="replace").splitlines()
    except FileNotFoundError:
        return False

    status = ""
    for line in lines:
        stamp, sep, event = line.partition(" task-run %s: " % task)
        if not sep:
            continue
        launch = event.startswith("проход поднят:") and "--app-turn-client" in event
        if since_ns is None:
            if launch:
                raise ValueError("неверное время старта записанного запуска")
            continue
        try:
            at = datetime.strptime(stamp, "%Y-%m-%dT%H:%M:%S").timestamp()
        except (ValueError, OverflowError, OSError):
            continue
        if at == after and launch:
            # Совпадающая секунда не доказывает поколение, но запрещает
            # параллельный общий подъём до выяснения состояния.
            status = "ambiguous"
        elif at > after:
            if launch:
                status = "active"
            elif status == "active" and event.startswith(("голова вышла кодом ", "стоп: ")):
                status = ""
    return status


def app_runs(home, root, tasks):
    """Возвращает рабочие запуски Codex для ограждения общих подъёмов."""
    home = Path.home() if home is None else Path(home)
    confirmed, legacy = {}, {}
    root = os.path.realpath(root)
    for task in set(tasks):
        try:
            data = read(home, root, task)
        except (OSError, ValueError):
            continue
        run = data.get("run")
        if not isinstance(run, dict) or not run.get("id"):
            continue
        if isinstance(run.get("appChat"), str) and run["appChat"]:
            confirmed[task] = dict(run, stopped=data["stopped"])
        elif type(run.get("pid")) is int and run["pid"] > 0:
            legacy[task] = dict(run, stopped=data["stopped"])
    if not legacy:
        return confirmed

    def journal(task, run):
        try:
            return legacy_app_pass(home, task, run.get("started")), ""
        except (OSError, ValueError) as error:
            return "", str(error)

    # После обновления дашборд перенесёт адрес чата в Run. До этого тик
    # узнаёт прежний запуск по обоим сохранённым экземплярам его реквизитов.
    for file in (home / ".devkit" / "chats").glob("as*.json"):
        try:
            with file.open(encoding="utf-8") as stream:
                chat = json.load(stream)
        except (OSError, ValueError):
            continue
        if not isinstance(chat, dict) or not isinstance(chat.get("task"), str):
            continue
        task = chat["task"]
        run = legacy.get(task)
        if (run and chat.get("protocol") == "codex" and chat.get("thread")
                and chat.get("taskRunSession") == file.stem
                and chat.get("taskRunRoot") == root
                and chat.get("taskRunID") == run["id"]
                and chat.get("taskRunPID") == run["pid"]
                and chat.get("harness") == run.get("harness")
                and chat.get("model") == run.get("model")):
            status, error = ("active", "") if chat.get("taskRun") is True else journal(task, run)
            active = status == "active"
            confirmed[task] = dict(run, appChat=file.stem, appRecovery=active,
                                   appRecoveryAmbiguous=not active and status == "ambiguous",
                                   appRecoveryError=error)

    # Дашборд может хранить чаты в своём HOME, а оболочка пишет журнал в
    # машинном. До сверки адреса дашбордом незавершённый проход удерживает
    # общий подъём, но сам по себе к запуску не ведёт.
    for task, run in legacy.items():
        if task in confirmed:
            continue
        status, error = journal(task, run)
        if status or error:
            confirmed[task] = dict(run, appChat="", appRecovery=status == "active",
                                   appRecoveryAmbiguous=status == "ambiguous", appRecoveryError=error)
    return confirmed


def app_handles_recovery(run):
    return (run["stopped"] or run.get("appRecovery") is True
            or bool(run.get("appRecoveryError"))
            or run.get("appRecoveryAmbiguous") is True
            or run.get("appRecoveryTerminal") is True)


def terminal_app_roots(home):
    """Находит корни для передачи исчерпанных восстановлений дежурному."""
    roots = set()
    for name in (Path(home) / ".devkit" / "task-state").glob("*/*.json"):
        try:
            data = _read_file(name)
            if not isinstance(data, dict):
                continue
            root, task = data.get("root"), data.get("task")
            run = data.get("run")
            if (data.get("version") == 1 and data.get("stopped") is False
                    and isinstance(root, str) and os.path.isabs(root)
                    and isinstance(task, str) and path(home, root, task) == name
                    and isinstance(run, dict) and run.get("appChat")
                    and run.get("appRecoveryTerminal") is True):
                roots.add(root)
        except (OSError, ValueError):
            continue
    return roots


def _sync_directory(name):
    fd = os.open(name, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def _mkdir_durable(name):
    if name.is_dir():
        return
    _mkdir_durable(name.parent)
    name.mkdir(mode=0o700, exist_ok=True)
    _sync_directory(name.parent)


@contextlib.contextmanager
def locked(home, root, task, timeout=30, create=False):
    name = path(home, root, task)
    flags = os.O_RDWR | os.O_NOFOLLOW
    if create:
        _mkdir_durable(name.parent)
        flags |= os.O_CREAT
    fd = os.open(str(name) + ".lock", flags, 0o600)
    with os.fdopen(fd, "r+") as lock:
        deadline = time.monotonic() + max(0, timeout)
        while True:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if time.monotonic() >= deadline:
                    raise TimeoutError("замок состояния задачи занят")
                time.sleep(min(0.01, max(0, deadline - time.monotonic())))
        try:
            data = read(home, root, task)
        except FileNotFoundError:
            if not create:
                raise
            data = {"version": 1, "root": os.path.realpath(root),
                    "task": task.upper(), "stopped": False}
        yield data


def save(home, root, task, data):
    name = path(home, root, task)
    raw = json.dumps(data, ensure_ascii=False, allow_nan=False) + "\n"
    if len(raw.encode("utf-8")) > 65536:
        raise ValueError("слишком большое состояние задачи")
    fd, tmp = tempfile.mkstemp(prefix=".state-", dir=name.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as stream:
            stream.write(raw)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(tmp, name)
        _sync_directory(name.parent)
    finally:
        try:
            os.unlink(tmp)
        except FileNotFoundError:
            pass


def register_handoff(home, root, task, work, kind, stage_round, harness, timeout=30):
    with locked(home, root, task, timeout=timeout, create=True) as data:
        if data["stopped"]:
            return False
        if (data.get("handoff") or {}).get("work") != work:
            data["handoff"] = {"work": work, "kind": kind,
                               "round": stage_round, "harness": harness}
            save(home, root, task, data)
        return True


def return_handoff(home, root, task, work, timeout=30):
    with locked(home, root, task, timeout=timeout) as data:
        h = data.get("handoff") or {}
        if h.get("work") != work or "returned" in h:
            return False
        h["returned"] = {}
        save(home, root, task, data)
        return True


def acknowledge(home, root, task, run_id, pid):
    with locked(home, root, task) as data:
        run = data.get("run") or {}
        if data["stopped"] or not run_id or run.get("id") != run_id:
            raise ValueError("остановка либо другой исходный запуск")
        run["pid"] = pid
        run["group"] = os.getpgid(pid)
        if run.get("handoff"):
            handoff = data.get("handoff") or {}
            if (handoff.get("work") != run["handoff"] or
                    not isinstance(handoff.get("returned"), dict) or
                    handoff.get("run") not in (None, run_id)):
                raise ValueError("передача либо подтверждённый запуск изменились")
            handoff["run"] = run_id
        save(home, root, task, data)
        return run.get("handoffPending") is True


@contextlib.contextmanager
def handoff_launch(home, root, task, run_id, owner, owns_lock):
    """Подтвердить первый проход после успешного запуска клиента."""
    with locked(home, root, task) as data:
        run = data.get("run") or {}
        handoff = data.get("handoff") or {}
        if (data["stopped"] or handoff.get("cancelled") or run.get("id") != run_id
                or handoff.get("run") != run_id or run.get("pid") != owner
                or not run.get("handoff") or run["handoff"] != handoff.get("work")
                or not owns_lock()):
            raise ValueError("владелец передачи изменился до запуска клиента")
        yield
        if run.pop("handoffPending", False):
            save(home, root, task, data)


def identity(home, root, task, pid):
    data = read(home, root, task)
    run = data.get("run") or {}
    if data["stopped"] or run.get("pid") != pid or not run.get("id"):
        return None
    return dict(run)


def progress(home, root, task, run_id, attempt, pid, session):
    if not attempt:
        return
    if not re.fullmatch(r"RV-[0-9a-f]{32}", attempt):
        raise ValueError("неверная метка восстановления")
    with locked(home, root, task) as data:
        run = data.get("run") or {}
        if (data["stopped"] or run.get("id") != run_id or
                run.get("pid") != pid or run.get("attempt") != attempt or not session):
            raise ValueError("ход другого либо остановленного запуска")
        from datetime import datetime
        journal = os.environ.get("DEVKIT_RECOVERY_LOG") or str(Path(home) / ".devkit" / "recovery.jsonl")
        directory = Path(journal + ".proofs")
        directory.mkdir(mode=0o700, parents=True, exist_ok=True)
        target = directory / (attempt + ".json")
        proof = {"attempt": attempt, "root": os.path.realpath(root), "task": task,
                 "pid": pid, "run_id": run_id, "session": session,
                 "stage": "turn", "when": datetime.now().strftime("%Y-%m-%dT%H:%M:%S")}
        fd, tmp = tempfile.mkstemp(prefix=".proof-", dir=directory)
        try:
            with os.fdopen(fd, "w", encoding="utf-8") as stream:
                json.dump(proof, stream)
                stream.flush()
                os.fsync(stream.fileno())
            os.replace(tmp, target)
            dfd = os.open(directory, os.O_RDONLY)
            try:
                os.fsync(dfd)
            finally:
                os.close(dfd)
        finally:
            try:
                os.unlink(tmp)
            except FileNotFoundError:
                pass
