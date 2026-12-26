#!/usr/bin/env python3
"""Запись этапов задачи из хуков: тот же файл ~/.devkit/runs/<ID>-<slug>.run,
что пишет internal/stage на go.

Хук спавна субагента ставит ревью, вычитку, разработку и доработку (DK-911), хук
старта сессии ставит постановку. Звать go-утилиту из хука нельзя. Бинарь стоит
не на каждой машине и не в каждом PATH, а молчаливая пропажа этапа из-за него
неотличима от штатной работы. Формат записи из строк «ключ = значение» с
полями этапа через вертикальную черту, и писать его тут дешевле, чем
зависеть от сборки. Формат держится тем же, что у go-стороны. Проверка на
этот счёт лежит в stagerun_test.py и в internal/stage/stage_test.go, на одном
и том же тексте записи.

Поля этапа: вид, начало, текст записи, разговор, конец, номер работы. Конец
пуст у живого этапа, номер работы пуст у этапов без субагента. Перед переносом
в карточку Go сохраняет ключ и длину пакета. Писатели оставляют этот префикс
без изменений.
"""
from contextlib import contextmanager
import fcntl
import os
import re
import subprocess
import tempfile
import time

STAMP = "%Y-%m-%dT%H:%M:%S"

# Словарь видов, тот же, что в internal/stage: восемь этапов работы и три
# ожидания. Слова прежнего словаря («снаружи», «уточнение») хук не пишет.
SETUP = "постановка"
DEV = "разработка"
PROOF = "вычитка"
REVIEW = "ревью"
REWORK = "доработка"
MERGE = "слияние"
DEPLOY = "выкат"
VERIFY = "проверка"
WAIT_HUMAN = "ждёт человека"
WAIT_EVENT = "ждёт события"
WAIT_QUEUE = "ждёт очереди"
WORKS = (SETUP, DEV, PROOF, REVIEW, REWORK, MERGE, DEPLOY, VERIFY)
WAITS = (WAIT_HUMAN, WAIT_EVENT, WAIT_QUEUE)
KINDS = WORKS + WAITS

# Работа исполнителя над кодом: по последнему такому этапу хук решает, идёт
# разработка или доработка после ревью.
EXECS = (DEV, REWORK)


def home_dir(env=None):
    env = os.environ if env is None else env
    return env.get("HOME") or os.path.expanduser("~")


def runs_dir(home):
    return os.path.join(home, ".devkit", "runs")


def slug(root):
    """Имя, годное в имя файла: всё, кроме латиницы и цифр, дефис, как у
    stage.Slug на go."""
    out = "".join(ch if ch.isascii() and ch.isalnum() else "-" for ch in root)
    return out.strip("-")


def main_root(root, run=subprocess.run):
    """Основной чекаут по git-common-dir, как stage.MainRoot: этап разработки
    открывают из дерева задачи, а пакет закрывает смена статуса из основного
    чекаута, и без приведения это были бы две разные записи. Вне git-дерева
    возвращается то, что дали."""
    if not root:
        return root
    try:
        out = run(["git", "-C", root, "rev-parse", "--path-format=absolute", "--git-common-dir"],
                  capture_output=True, text=True, timeout=10)
    except (OSError, subprocess.SubprocessError):
        return root
    if out.returncode != 0:
        return root
    common = (out.stdout or "").strip()
    if not common:
        return root
    main = os.path.dirname(common)
    return main if main and main != "." else root


def path(home, root, task):
    return os.path.join(runs_dir(home), "%s-%s.run" % (task, slug(root)))


def clean(text):
    """Разделитель полей и перевод строки из текста уходят, как у clean на go."""
    return (text or "").replace("|", "/").replace("\n", " ").strip()


def load(file, *, checked=False):
    """Запись целиком: id, root и список этапов словарями. Нет файла, значит
    пустая запись."""
    rec = {"id": "", "root": "", "batch": "", "sealed_count": 0, "stages": []}
    try:
        with open(file, encoding="utf-8") as f:
            lines = f.read().split("\n")
    except FileNotFoundError:
        return rec
    except OSError:
        if checked:
            raise
        return rec
    for number, ln in enumerate(lines, 1):
        ln = ln.strip()
        if not ln or ln.startswith("#"):
            continue
        if "=" not in ln:
            if checked:
                raise ValueError(f"{file}:{number}: нет разделителя записи")
            continue
        key, val = ln.split("=", 1)
        key, val = key.strip(), val.strip()
        if key == "id":
            rec["id"] = val
        elif key == "root":
            rec["root"] = val
        elif key == "пакет":
            rec["batch"] = val
        elif key == "этапов в пакете":
            if not val.isascii() or not val.isdecimal() or len(val) > len(str(len(lines))):
                if checked:
                    raise ValueError(f"{file}:{number}: неверная длина пакета {val!r}")
                continue
            rec["sealed_count"] = int(val)
        elif key == "этап":
            parts = [p.strip() for p in val.split("|")]
            if checked:
                check_stage(parts, file, number)
            if len(parts) < 2:
                continue
            parts += [""] * (6 - len(parts))
            rec["stages"].append({"kind": parts[0], "start": parts[1], "note": parts[2],
                                  "session": parts[3], "end": parts[4], "work": parts[5]})
    if rec["sealed_count"] > len(rec["stages"]) or (rec["sealed_count"] and not rec["batch"]):
        if checked:
            raise ValueError(f"{file}: граница переноса не соответствует журналу")
        rec["sealed_count"] = 0
    return rec


def check_stage(parts, file, number):
    if len(parts) < 2 or parts[0] not in KINDS + ("снаружи", "уточнение"):
        raise ValueError(f"{file}:{number}: неверный вид или поля этапа")
    try:
        time.strptime(parts[1], STAMP)
        if len(parts) > 4 and parts[4]:
            time.strptime(parts[4], STAMP)
    except ValueError as err:
        raise ValueError(f"{file}:{number}: неверное время этапа") from err


def dump(task, root, rec):
    out = ["# этапы задачи %s: пишет конвейер devkit, читает дашборд" % task,
           "id = %s" % task, "root = %s" % root]
    if rec["batch"]:
        out.append("пакет = " + rec["batch"])
        out.append("этапов в пакете = %d" % rec["sealed_count"])
    for s in rec["stages"]:
        out.append("этап = %s | %s | %s | %s | %s | %s" % (
            s["kind"], s["start"], clean(s.get("note")), clean(s.get("session")),
            s.get("end") or "", clean(s.get("work"))))
    return "\n".join(out) + "\n"


def stamp(seconds):
    return time.strftime(STAMP, time.localtime(seconds))


@contextmanager
def locked_record_path(home, root, task):
    os.makedirs(runs_dir(home), exist_ok=True)
    file = path(home, root, task)
    with open(file + ".lock", "a", encoding="utf-8") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        yield file


def save(file, root, task, rec):
    fd, temp = tempfile.mkstemp(dir=os.path.dirname(file))
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(dump(task, root, rec))
            f.flush()
            os.fsync(f.fileno())
        os.replace(temp, file)
    finally:
        try:
            os.unlink(temp)
        except FileNotFoundError:
            pass


def put(home, root, task, kind, note, session, start, end=None, work=""):
    """Дописать этап. Закрытый этап (синхронный субагент, о котором хук узнаёт
    по его концу) кладётся сразу с концом. Возвращает путь записи."""
    if kind not in KINDS:
        raise ValueError("неизвестный вид деятельности %r" % kind)
    with locked_record_path(home, root, task) as file:
        rec = load(file, checked=True)
        rec["stages"].append({"kind": kind, "start": stamp(start), "note": note,
                              "session": session, "end": stamp(end) if end else "",
                              "work": work})
        save(file, root, task, rec)
        return file


def live(home, root, task):
    """Последний незакрытый этап за границей пакета переноса либо None.
    Синхронный субагент ложится закрытым поверх живого и оставляет его открытым."""
    rec = load(path(home, root, task))
    for s in reversed(rec["stages"][rec["sealed_count"]:]):
        if not s["end"]:
            return s
    return None


def last_work(home, root, task):
    """Последний этап работы записи (не ожидание) либо None."""
    for s in reversed(load(path(home, root, task))["stages"]):
        if s["kind"] in WORKS:
            return s
    return None


NAMELESS_RE = re.compile(r"^субагент по определению (\S+?)(?=,|$)")


def name_executor(note, model):
    """Вписать модель в текст записи, где спавн её не назвал: «субагент по
    определению exec-high» становится «субагент haiku/high по определению
    exec-high». Запись с моделью и запись не о субагенте остаются как есть."""
    m = NAMELESS_RE.match(note or "")
    if not m or not model:
        return note
    agent_type = m.group(1)
    effort = agent_type.rsplit("-", 1)[1] if "-" in agent_type else ""
    who = "субагент " + model + ("/" + effort if effort else "")
    return who + note[len("субагент"):]


def close(home, root, task, kind, end, extra="", work="", model=""):
    """Закрыть незакрытый этап названного вида: конец и хвост текста записи.
    Ищется последний незакрытый этап этого вида за границей пакета переноса:
    поверх идущей разработки успевают лечь и закрыться вычитка или ревью, и
    конец разработки находит свой этап под ними. Этап другого вида не
    трогается. Номер работы сверяется, когда назван: у одной задачи бывают два
    субагента подряд, и конец первого не должен закрывать второй. Модель, когда
    названа, вписывается в текст записи без исполнителя: спавн без параметра
    model её не знал, а транскрипт субагента по его концу знает. Возвращает
    True, когда этап закрыт."""
    with locked_record_path(home, root, task) as file:
        rec = load(file, checked=True)
        own = next((stage for stage in reversed(rec["stages"][rec["sealed_count"]:])
                    if not stage["end"] and stage["kind"] == kind), None)
        if own is None or (work and own["work"] and own["work"] != work):
            return False
        own["end"] = stamp(end)
        own["note"] = name_executor(own["note"], model)
        if extra:
            own["note"] = (own["note"] + ", " + extra) if own["note"] else extra
        save(file, root, task, rec)
        return True


TURNS_RE = re.compile(r"ходов (\d+)")


def work_note(text, seconds):
    """Хвост «ходов N, минут M» по отчёту субагента и его длительности: тот же
    канон, что у stage.WorkNote на go, его читает taskctl review stats. Без
    числа ходов в отчёте хвост несёт одни минуты."""
    minutes = max(0, int(round(seconds / 60.0)))
    m = TURNS_RE.search(text or "")
    if not m:
        return "минут %d" % minutes
    return "ходов %s, минут %d" % (m.group(1), minutes)
