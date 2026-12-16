#!/usr/bin/env python3
"""Подъём работы, оставшейся без живой сессии (DK-1157).

Доска тут подделана выводом `taskctl list --json`, потому что проверяется
именно разбор чужого ответа и решения по нему. Настоящая доска дала бы те же
поля дороже. Процессы и замки настоящие: мера смерти владельца это сигнал
нулём, и подделать её нечем.
"""
import json
import os
import re
import subprocess
import tempfile
import time
import unittest
import unittest.mock
from pathlib import Path

import lift
import taskstate


def board(rows, key="in-progress", backlog=None):
    """Ответ `taskctl list --json` с названными строками."""
    return json.dumps({"prefix": "DK", "sections": [
        {"key": "backlog", "title": "Backlog", "rows": backlog or []},
        {"key": key, "title": "In progress", "rows": rows},
    ]}, ensure_ascii=False)


def stamp(age=0):
    """Метка времени строки входа, той же формой, какой её пишет панель: сейчас
    либо на age секунд раньше."""
    return time.strftime(lift.LINE_STAMP, time.localtime(time.time() - age))


def row(tid, stage, session):
    return {"id": tid, "title": "строка " + tid, "stage": stage,
            "stage_session": session}


def since(age=0):
    """Метка открытия этапа на age секунд раньше сейчас, той же формой, какой
    её отдаёт `taskctl list --json` в поле stage_since."""
    return time.time() - age


class Fake:
    """Подстава подпроцесса: помнит вызовы и отдаёт заготовленные ответы."""

    def __init__(self, out="", code=0):
        self.calls = []
        self.out = out
        self.code = code

    def __call__(self, argv, **kw):
        self.calls.append(argv)
        return subprocess.CompletedProcess(argv, self.code, self.out, "")


class OrphanRowsCase(unittest.TestCase):
    """Выбор строк: поднимается работа без сессии, ожидание не трогается."""

    def test_work_without_session(self):
        rows = [row("DK-1", "слияние", "сессии нет, брошена")]
        self.assertEqual([r["id"] for r in lift.orphan_rows(rows)], ["DK-1"])

    def test_closed_work_without_head(self):
        rows = [{"id": "DK-489", "stage": "слияние", "stage_state": "закрыт",
                 "stage_head": "головы нет", "stage_end": since(),
                 "stage_round": 234}]
        self.assertEqual(lift.orphan_rows(rows), rows)
        self.assertIn("головы нет", lift.row_why(rows[0]))

    def test_goal_is_not_resumed_as_an_ordinary_task(self):
        rows = [{"id": "DK-1", "title": "Цель: продолжить работу", "stage": "слияние",
                 "stage_state": "закрыт", "stage_head": "головы нет"}]
        self.assertEqual(lift.orphan_rows(rows), [])

    def test_closed_work_with_head_or_unknown_liveness(self):
        for head in ("голова жива", "голова молчит 3 часа", ""):
            with self.subTest(head=head):
                rows = [{"id": "DK-1", "stage": "ревью", "stage_state": "закрыт",
                         "stage_head": head}]
                self.assertEqual(lift.orphan_rows(rows), [])

    def test_closed_waits_and_human_check_left_alone(self):
        rows = [{"id": "DK-1", "stage": stage, "stage_state": "закрыт",
                 "stage_head": "головы нет"}
                for stage in ("ждёт очереди", "ждёт человека", "ждёт события")]
        rows += [{"id": "DK-2", "stage": "проверка", "stage_state": "закрыт",
                  "stage_head": "головы нет", "_section": "check", "accept": accept}
                 for accept in ("mixed", "user")]
        self.assertEqual(lift.orphan_rows(rows), [])

    def test_open_stage_does_not_use_stale_head(self):
        rows = [{"id": "DK-1", "stage": "разработка", "stage_state": "идёт",
                 "stage_head": "головы нет", "stage_session": "сессия жива"}]
        self.assertEqual(lift.orphan_rows(rows), [])

    def test_live_head_counts_as_busy(self):
        rows = [{"id": "DK-1", "stage_state": "закрыт", "stage_head": "голова жива"},
                row("DK-2", "разработка", "сессия жива"),
                {"id": "DK-3", "stage_state": "закрыт", "stage_head": "головы нет"}]
        self.assertEqual(lift.busy_count(rows), 2)

    def test_wait_stages_left_alone(self):
        rows = [row("DK-2", "ждёт очереди", "сессии нет, брошена"),
                row("DK-3", "ждёт человека", "сессии нет, брошена"),
                row("DK-4", "ждёт события", "сессии нет, брошена")]
        self.assertEqual(lift.orphan_rows(rows), [])

    def test_live_session_left_alone(self):
        rows = [row("DK-5", "разработка", "сессия жива")]
        self.assertEqual(lift.orphan_rows(rows), [])

    def test_check_under_human_left_alone(self):
        """Строка Check с приёмкой человека подъёму не подлежит: голова на ней
        останавливается сама. Агентская приёмка в Check поднимается по-прежнему."""
        human = row("DK-30", "проверка", "сессии нет, брошена")
        human.update({"_section": "check", "accept": "mixed"})
        agent = row("DK-31", "проверка", "сессии нет, брошена")
        agent.update({"_section": "check", "accept": "agent"})
        work = row("DK-32", "разработка", "сессии нет, брошена")
        work.update({"_section": "in-progress", "accept": "user"})
        self.assertEqual([r["id"] for r in lift.orphan_rows([human, agent, work])],
                         ["DK-31", "DK-32"])

    def test_busy_counted(self):
        rows = [row("DK-6", "разработка", "сессия жива"),
                row("DK-7", "слияние", "сессии нет, брошена")]
        self.assertEqual(lift.busy_count(rows), 1)


class SilentCase(unittest.TestCase):
    """Молчание дольше рубежа поднимается как брошенная строка (DK-1361).

    Сессии DK-1317 и DK-1323 умерли молча и стояли в рабочих этапах сутками:
    подъём брал только брошенные, и строки молча ждали рук. Смерть исполнителя
    доказывает одно молчание, начавшееся на самом этапе, а молчание старше
    этапа принадлежит окну, которое строку лишь перевело, и такую строку
    подъём не трогает.
    """

    def test_past_edge_picked(self):
        rows = [dict(row("DK-40", "ревью", "сессия молчит 125 минут"),
                     stage_since=since(3 * 60 * 60))]
        self.assertEqual([r["id"] for r in lift.orphan_rows(rows)], ["DK-40"])

    def test_below_edge_left_alone(self):
        rows = [dict(row("DK-41", "ревью", "сессия молчит 25 минут"),
                     stage_since=since(3 * 60 * 60))]
        self.assertEqual(lift.orphan_rows(rows), [])

    def test_without_age_left_alone(self):
        """Запись без времени касания возраста молчания не несёт, и подъём по
        ней не судит: строка остаётся за исполнителем."""
        rows = [row("DK-42", "ревью", "сессия молчит, касания не записано")]
        self.assertEqual(lift.orphan_rows(rows), [])

    def test_older_than_stage_left_alone(self):
        rows = [dict(row("DK-43", "разработка", "сессия молчит 2776 минут"),
                     stage_since=since(30 * 60))]
        self.assertEqual(lift.orphan_rows(rows), [])

    def test_touch_grace_still_stage_touch(self):
        """Касание за час до открытия этапа считается касанием этапа: сессия,
        перевёдшая строку и замолчавшая на ней, это умерший исполнитель."""
        rows = [dict(row("DK-49", "разработка", "сессия молчит 125 минут"),
                     stage_since=since(70 * 60))]
        self.assertEqual([r["id"] for r in lift.orphan_rows(rows)], ["DK-49"])

    def test_dead_and_silent_alike(self):
        """Мёртвый процесс и молчание дольше рубежа идут одной дорогой."""
        rows = [row("DK-44", "слияние", "сессии нет, брошена"),
                dict(row("DK-45", "ревью", "сессия молчит 125 минут"),
                     stage_since=since(3 * 60 * 60))]
        self.assertEqual([r["id"] for r in lift.orphan_rows(rows)],
                         ["DK-44", "DK-45"])

    def test_wait_stage_left_alone(self):
        rows = [dict(row("DK-46", "ждёт человека", "сессия молчит 125 минут"),
                     stage_since=since())]
        self.assertEqual(lift.orphan_rows(rows), [])

    def test_silent_not_busy(self):
        rows = [row("DK-47", "разработка", "сессия жива"),
                dict(row("DK-48", "ревью", "сессия молчит 125 минут"),
                     stage_since=since(3 * 60 * 60))]
        self.assertEqual(lift.busy_count(rows), 1)


class SettleCase(unittest.TestCase):
    """Выдержка: строка, поднятая только что, второй раз не поднимается.

    Сессия харнеса заводит транскрипт не мгновенно, и до первой записи доска
    честно говорит «сессии нет». На живом прогоне это подняло одну строку
    дважды за минуту.
    """

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home)]))

    def test_fresh_mark_holds_second_lift(self):
        call = Fake(board([row("DK-8", "слияние", "сессии нет, брошена")]))
        lift.mark_lifted("/root", "DK-8", home=str(self.home))
        lines, raised = lift.lift_root("/root", call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 0)
        self.assertIn("подняты недавно", " ".join(lines))

    def test_stale_mark_lets_lift(self):
        old = time.time() - lift.SETTLE - 60
        lift.mark_lifted("/root", "DK-9", home=str(self.home), now=old)
        self.assertEqual(lift.recent(home=str(self.home)), {})

    def test_log_does_not_grow(self):
        """Забытые строки журнала уносит та же запись следа. Запись живёт сутки,
        а не выдержку: по ней считается число попыток подряд."""
        old = time.time() - lift.FORGET - 60
        for n in range(5):
            lift.mark_lifted("/root", "DK-%d" % n, home=str(self.home), now=old)
        lift.mark_lifted("/root", "DK-new", home=str(self.home))
        with open(lift.log_path(str(self.home)), encoding="utf-8") as fh:
            text = fh.read()
        self.assertEqual(len(text.strip().splitlines()), 1)


class OrderCase(unittest.TestCase):
    """Реплика подъёма называет строку и запрещает брать другую работу.

    На живом прогоне поднятая сессия вместо своей строки взяла с доски ту,
    которую вёл человек: слова «продолжай» ей хватило, чтобы пойти за работой
    самой.
    """

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home)]))

    def test_order_names_the_row(self):
        call = Fake(board([row("DK-10", "проверка", "сессии нет, брошена")]))
        lift.lift_root("/root", call=call, taskctl="taskctl", home=str(self.home))
        orders = [a for a in call.calls if "run" in a]
        self.assertTrue(orders, "заказа не было")
        argv = orders[0]
        self.assertIn("DK-10", argv[argv.index("--order") + 1])
        self.assertIn("Другую работу с доски не бери", argv[argv.index("--order") + 1])


class LiftCall:
    """Подстава подпроцесса для подъёма с деревом: git отдаёт список worktree,
    всё остальное ответ доски. Один Fake на всё роняет разбор поручения:
    worktree list получил бы json доски и вернул пустой список."""

    def __init__(self, out="", trees=""):
        self.calls = []
        self.out = out
        self.trees = trees

    def __call__(self, argv, **kw):
        self.calls.append(argv)
        if argv and argv[0] == "git":
            return subprocess.CompletedProcess(argv, 0, self.trees, "")
        return subprocess.CompletedProcess(argv, 0, self.out, "")


class LiftRowsCase(unittest.TestCase):
    """Подъём строки с поручением (DK-1322): задание, запись в задаче и
    уведомление.

    Очередь слияний кладёт при снятии поручение строкой записи в файл задачи
    на ветке, а подъём передаёт его исполнителю в заказе: уведомление без
    поручения не кончается разбором, и строка стоит мёртвым грузом."""

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home)]))
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.root)]))
        tasks = self.root / "docs" / "tasks"
        tasks.mkdir(parents=True)
        self.task_file = tasks / "DK-7.md"

    def stand(self, rows, task_text):
        self.task_file.write_text(task_text, encoding="utf-8")
        trees = "worktree %s\nbranch refs/heads/dk-7-fix\n" % self.root
        return LiftCall(board(rows), trees)

    def test_lift_passes_assignment(self):
        call = self.stand(
            [row("DK-7", "слияние", "сессии нет, брошена")],
            "# DK-7: строка\n\n## Выкат\n\n- 2026-10-09 снята с очереди слияний: "
            "краснота в диффе задачи; поручение: разобрать снятие и вернуть "
            "строку в очередь (shipctl queue --free DK-7)\n")
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 1)
        orders = [" ".join(a) for a in call.calls if "run" in a]
        self.assertTrue(orders, "заказа не было")
        self.assertIn("Поручение: разобрать снятие и вернуть строку в очередь",
                      orders[0])
        doc = self.task_file.read_text(encoding="utf-8")
        self.assertIn("строка поднята тиком", doc)
        tail = doc.split("строка поднята тиком", 1)[1]
        self.assertIn("поручение: разобрать снятие", tail)
        self.assertRegex(doc, r"- \d{4}-\d{2}-\d{2} \d{2}:\d{2} строка поднята тиком, "
                              r"поручение: разобрать снятие")
        said = " ".join(lines)
        self.assertIn("уведомление о подъёме", said)
        self.assertIn("запись подъёма в", said)

    def test_closed_work_resumes_existing_tree(self):
        call = self.stand(
            [{"id": "DK-7", "stage": "слияние", "stage_state": "закрыт",
              "stage_head": "головы нет"}],
            "# DK-7: строка\n\n## Ревью\n\n- блокирует: исправить выбор документа\n")
        unfinished = self.root / "unfinished.py"
        unfinished.write_text("unfinished work\n", encoding="utf-8")
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 1)
        orders = [a for a in call.calls if "run" in a]
        self.assertEqual(len(orders), 1)
        self.assertEqual(orders[0][:5], ["taskctl", "-C", str(self.root), "run", "DK-7"])
        self.assertIn("существующем дереве", orders[0][-1])
        self.assertIn("незакоммиченные", orders[0][-1])
        self.assertEqual(unfinished.read_text(encoding="utf-8"), "unfinished work\n")
        self.assertFalse(any("reset" in a or "clean" in a or "worktree" in a and "add" in a
                             for a in call.calls))
        self.assertIn("головы нет", " ".join(lines))

    def test_lift_without_assignment_keeps_plain_order(self):
        """Строка без поручения поднимается обычным заказом, без чужих слов."""
        call = self.stand(
            [row("DK-7", "разработка", "сессии нет, брошена")],
            "# DK-7: строка\n\n## Ход работы\n")
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 1)
        orders = [" ".join(a) for a in call.calls if "run" in a]
        self.assertTrue(orders, "заказа не было")
        self.assertIn("продолжай DK-7", orders[0])
        self.assertNotIn("Поручение", orders[0])
        doc = self.task_file.read_text(encoding="utf-8")
        self.assertIn("строка поднята тиком", doc)
        self.assertIn("## Выкат", doc)

    def test_lift_silent_row_with_record_and_notice(self):
        """Молчащая дольше рубежа поднимается тем же заказом и получает запись
        в задаче и уведомление (DK-1361)."""
        call = self.stand(
            [dict(row("DK-7", "ревью", "сессия молчит 125 минут"),
                  stage_since=since(3 * 60 * 60))],
            "# DK-7: строка\n\n## Ход работы\n")
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 1)
        orders = [" ".join(a) for a in call.calls if "run" in a]
        self.assertTrue(orders, "заказа не было")
        self.assertIn("продолжай DK-7", orders[0])
        self.assertIn("сессия молчит 125 минут", " ".join(lines))
        doc = self.task_file.read_text(encoding="utf-8")
        self.assertIn("строка поднята тиком", doc)
        said = " ".join(lines)
        self.assertIn("уведомление о подъёме", said)
        self.assertIn("запись подъёма в", said)

    def test_lift_record_carries_time_and_reason(self):
        """Строка подъёма несёт время до минуты и повод из того же места, что
        и уведомление: повторы одного дня различимы без журнала тика
        (DK-1449)."""
        call = self.stand(
            [row("DK-7", "разработка", "сессии нет, брошена")],
            "# DK-7: строка\n\n## Выкат\n\n- 2026-10-09 строка поднята тиком\n")
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 1)
        doc = self.task_file.read_text(encoding="utf-8")
        self.assertRegex(doc, r"(?m)^- \d{4}-\d{2}-\d{2} \d{2}:\d{2} "
                              r"строка поднята тиком, задание: продолжать строку$")
        self.assertIn("- 2026-10-09 строка поднята тиком\n", doc)


class HandoffCase(unittest.TestCase):
    def test_closed_review_without_return_is_recovered_once(self):
        with tempfile.TemporaryDirectory() as base:
            home = Path(base) / "home"
            root = Path(base) / "proj"
            root.mkdir()
            name = taskstate.path(home, root, "DK-7")
            name.parent.mkdir(parents=True)
            handoff = {"work": "review-lost", "kind": "ревью", "round": 2, "harness": "stub"}
            state = {"version": 1, "root": str(root.resolve()), "task": "DK-7",
                     "stopped": False, "handoff": handoff}
            name.write_text(json.dumps(state), encoding="utf-8")
            closed = dict(row("DK-7", "ревью", ""), stage_state="закрыт",
                          stage_round=2, stage_head="головы нет", stage_work="review-lost")
            launches = []

            def call(argv, **kwargs):
                if argv[3:5] == ["run", "DK-7"]:
                    launches.append(argv)
                    handoff.update(returned={}, run="recovered")
                    name.write_text(json.dumps(state), encoding="utf-8")
                return subprocess.CompletedProcess(argv, 0, board([closed]), "")

            for expected in (1, 0):
                _, raised = lift.lift_root(str(root), call=call, taskctl="taskctl",
                                           agentctl="agentctl", home=str(home / ".devkit"))
                self.assertEqual(raised, expected)
            self.assertEqual(len(launches), 1)
            self.assertIn("--handoff", launches[0])
            self.assertIn("review-lost", launches[0])

    def test_reopens_acknowledged_handoff_when_first_pass_has_not_started(self):
        with tempfile.TemporaryDirectory() as base:
            home = Path(base) / "home"
            root = Path(base) / "proj"
            root.mkdir()
            name = taskstate.path(home, root, "DK-7")
            name.parent.mkdir(parents=True)
            state = {
                "version": 1, "root": str(root.resolve()), "task": "DK-7",
                "stopped": False,
                "run": {"id": "died-run", "pid": 0, "handoff": "pending-job",
                        "handoffPending": True},
                "handoff": {"work": "pending-job", "kind": "разработка", "round": 1,
                            "harness": "stub", "returned": {}, "run": "died-run"},
            }
            name.write_text(json.dumps(state), encoding="utf-8")
            closed = dict(row("DK-7", "разработка", ""), stage_state="закрыт",
                          stage_round=1, stage_head="голова жива", stage_work="pending-job")
            call = Fake(board([closed]))
            _, raised = lift.lift_root(str(root), call=call, taskctl="taskctl",
                                       agentctl="agentctl", home=str(home / ".devkit"))
            self.assertEqual(raised, 1)
            launches = [argv for argv in call.calls if "run" in argv]
            self.assertEqual(len(launches), 1)
            self.assertIn("--handoff", launches[0])
            self.assertIn("pending-job", launches[0])

    def test_returned_work_survives_interrupted_tick_without_second_launch(self):
        with tempfile.TemporaryDirectory() as base:
            home = Path(base) / "home"
            root = Path(base) / "proj"
            root.mkdir()
            devhome = home / ".devkit"
            name = taskstate.path(home, root, "DK-7")
            name.parent.mkdir(parents=True)
            state = {
                "version": 1, "root": str(root.resolve()), "task": "DK-7",
                "stopped": False,
                "handoff": {
                    "work": "job-1768", "kind": "разработка", "round": 1,
                    "harness": "stub", "returned": {"code": 0},
                },
            }
            name.write_text(json.dumps(state), encoding="utf-8")
            closed = dict(row("DK-7", "разработка", ""), stage_state="закрыт",
                          stage_round=1, stage_head="голова жива")
            launches = []

            def call(argv, **kwargs):
                if argv[3:5] == ["run", "DK-7"]:
                    self.assertIn("--handoff", argv)
                    self.assertIn("job-1768", argv)
                    launches.append(argv)
                    state["handoff"]["run"] = "run-1768"
                    name.write_text(json.dumps(state), encoding="utf-8")
                    raise RuntimeError("тик прерван после подтверждения запуска")
                return subprocess.CompletedProcess(argv, 0, board([closed]), "")

            with self.assertRaisesRegex(RuntimeError, "тик прерван"):
                lift.lift_root(str(root), call=call, taskctl="taskctl",
                               agentctl="agentctl", home=str(devhome))
            closed["stage_head"] = "головы нет"
            _, raised = lift.lift_root(str(root), call=call, taskctl="taskctl",
                                       agentctl="agentctl", home=str(devhome))
            self.assertEqual(raised, 0)
            self.assertEqual(len(launches), 1)


class CapacityCase(unittest.TestCase):
    """Ёмкость: поднимается не больше свободных мест."""

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home)]))

    def test_busy_rows_eat_capacity(self):
        rows = [row("DK-11", "разработка", "сессия жива"),
                row("DK-12", "разработка", "сессия жива")]
        free, why = lift.capacity("/root", rows, call=Fake("batch: 2"),
                                  agentctl="agentctl")
        self.assertEqual(free, 0)
        self.assertIn("живых сессий 2", why)

    def test_machine_limit_caps_lift(self):
        """Потолок на машину режет подъём, даже когда у корня места есть."""
        rows = [row("DK-13", "слияние", "сессии нет, брошена"),
                row("DK-14", "слияние", "сессии нет, брошена")]
        call = Fake(board(rows))
        lines, raised = lift.lift_root("/root", call=call, taskctl="taskctl",
                                       home=str(self.home), left=1)
        self.assertEqual(raised, 1)
        self.assertIn("место кончилось", " ".join(lines))


class LocksCase(unittest.TestCase):
    """Замки задач: снимается замок мёртвого владельца, живой не трогается."""

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home)]))

    def lock(self, name, pid):
        d = self.home / ("task-%s.lock" % name)
        d.mkdir()
        (d / "pid").write_text(str(pid), encoding="utf-8")
        return d

    def test_dead_owner_lock_dropped(self):
        p = subprocess.Popen(["true"])
        p.wait()
        d = self.lock("DK-15", p.pid)
        lift.stale_locks(str(self.home))
        self.assertFalse(d.exists())

    def test_live_owner_lock_kept(self):
        d = self.lock("DK-16", os.getpid())
        lift.stale_locks(str(self.home))
        self.assertTrue(d.exists())

    def test_dry_run_keeps_lock(self):
        p = subprocess.Popen(["true"])
        p.wait()
        d = self.lock("DK-17", p.pid)
        lines = lift.stale_locks(str(self.home), act=False)
        self.assertTrue(d.exists())
        self.assertIn("снялся бы", " ".join(lines))

    def test_frozen_owner_lock_dropped(self):
        # Живой pid без признаков жизни держал бы замок вечно (DK-1454): замок
        # замерзшего владельца снимается тем же обходом, что и мёртвого.
        # Порог тут литералом, а не константой lift: тест обязан падать на
        # старом коде самим фактом живого замка, а не отсутствием имени.
        d = self.lock("DK-18", os.getpid())
        old = time.time() - 3 * 60 * 60
        os.utime(d / "pid", (old, old))
        lines = lift.stale_locks(str(self.home))
        self.assertFalse(d.exists())
        self.assertIn("признаков жизни нет", " ".join(lines))

    def test_fresh_beat_keeps_lock(self):
        d = self.lock("DK-19", os.getpid())
        (d / "beat").write_text("", encoding="utf-8")
        lift.stale_locks(str(self.home))
        self.assertTrue(d.exists())

    def test_head_up_reads_beat_not_pid(self):
        # Голова вверх это работа со свежей отметкой жизни, а не живой pid:
        # замерзшее окно головой не считается.
        d = self.lock("DK-20", os.getpid())
        self.assertTrue(lift.head_up("DK-20", str(self.home)))
        (d / "beat").write_text("", encoding="utf-8")
        old = time.time() - 3 * 60 * 60
        os.utime(d / "beat", (old, old))
        self.assertFalse(lift.head_up("DK-20", str(self.home)))


class StalePairCase(unittest.TestCase):
    """Одно число порога замерзания у замка, сторожа и оболочки."""

    def test_stale_after_matches_lock_and_shell(self):
        root = Path(__file__).resolve().parents[2]
        go = (root / "internal" / "taskhead" / "lock.go").read_text(
            encoding="utf-8")
        m = re.search(r"lockStale = (\d+) \* time\.(Hour|Minute)", go)
        self.assertIsNotNone(m, "в lock.go нет lockStale, с кем сверяться")
        secs = int(m.group(1)) * (3600 if m.group(2) == "Hour" else 60)
        self.assertEqual(lift.STALE_AFTER, secs,
                         "порог сторожа разошёлся с замком taskhead")
        shell = (root / "kit" / "skills" / "board-task" /
                 "task-run.py").read_text(encoding="utf-8")
        s = re.search(r"(?m)^STALE_AFTER = (\d+)", shell)
        self.assertIsNotNone(s, "у оболочки конвейера нет порога замерзания")
        self.assertEqual(lift.STALE_AFTER, int(s.group(1)),
                         "порог сторожа разошёлся с оболочкой конвейера")


class OrphanProcCase(unittest.TestCase):
    """Образец сиротского процесса ловит нагрузку сценария."""

    def test_pattern_matches_load(self):
        line = ("/Library/Developer/CommandLineTools/Library/Frameworks/"
                "Python3.framework/Versions/3.9/Resources/Python.app/Contents/"
                "MacOS/Python -c while True: pass")
        self.assertTrue(any(rx.search(line) for rx in lift.ORPHAN_PATTERNS))

    def test_pattern_matches_run_tree(self):
        line = "go test ./... /private/var/folders/x1/T/shipctl-merge-546185521/tree"
        self.assertTrue(any(rx.search(line) for rx in lift.ORPHAN_PATTERNS))

    def test_pattern_spares_work_tree_build(self):
        """Прогон человека в дереве задачи под образец не идёт.

        Рабочее дерево зовётся devkit-dk-<ID>, и его имя лежит в аргументах
        обычного `go test`. Образец по голому имени унёс бы живой прогон под
        сигнал, стоит его родителю уйти в pid 1.
        """
        for line in ("go test ./... /Users/x/projects/devkit-dk-1157/tools/devkitctl",
                     "go build github.com/x/devkit-dk-1157/tools/taskctl"):
            self.assertFalse(any(rx.search(line) for rx in lift.ORPHAN_PATTERNS), line)

    def test_pattern_spares_ordinary_python(self):
        self.assertFalse(any(rx.search("python3 manage.py runserver")
                             for rx in lift.ORPHAN_PATTERNS))


class TriesCase(unittest.TestCase):
    """Потолок попыток: строку, чья сессия не удерживается, заход бросает.

    На живом прогоне сессия строки в Check гибла сразу после старта, и заказ
    при этом уходил успешно. Строка возвращалась в находки следующего захода, и
    без потолка её дёргало бы вечно.
    """

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home)]))

    def test_tries_counted(self):
        for n in range(3):
            got = lift.mark_lifted("/root", "DK-20", home=str(self.home),
                                   now=time.time() - lift.SETTLE * (3 - n) - 60)
        self.assertEqual(got, 3)

    def test_forgotten_mark_starts_over(self):
        lift.mark_lifted("/root", "DK-22", home=str(self.home),
                         now=time.time() - lift.FORGET - 60)
        self.assertEqual(lift.marks(home=str(self.home)), {})


class DutyCase(unittest.TestCase):
    """Исчерпание попыток подъёма кончается исходом дежурному (DK-1361):
    инцидентом в журнале и фоновым уведомлением, как исчерпание подъёма
    упавшего хода (DK-1460). Строка не остаётся ждать человека молча."""

    def setUp(self):
        self.dir = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.dir)]))
        # Дом состояния это ~/.devkit, а журнал инцидентов лежит на дом
        # выше: временный каталог держит оба, и стенд не пишет в общий
        # родитель машинных временных каталогов.
        self.home = self.dir / "state" / ".devkit"
        self.home.mkdir(parents=True)
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.root)]))
        tasks = self.root / "docs" / "tasks"
        tasks.mkdir(parents=True)
        self.task_file = tasks / "DK-21.md"
        self.task_file.write_text("# DK-21: строка\n\n## Ход работы\n",
                                  encoding="utf-8")

    def incidents(self):
        import duty
        return duty.incidents_mod().read(home=str(self.dir / "state"))

    def spent(self):
        for _ in range(lift.LIFT_TRIES):
            lift.mark_lifted(str(self.root), "DK-21", home=str(self.home),
                             now=time.time() - lift.SETTLE - 60)

    def test_exhaustion_escalates_once(self):
        self.spent()
        call = Fake(board([row("DK-21", "проверка", "сессии нет, брошена")]))
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 0)
        said = " ".join(lines)
        self.assertIn("сессия не удержалась", said)
        self.assertIn("исход дежурному", said)
        recs = self.incidents()
        self.assertEqual(len(recs), 1, recs)
        import watch
        self.assertEqual(recs[0]["reason"], watch.SPENT_REASON, recs)
        self.assertIn("подъём не помог 3 раз подряд", recs[0]["why"])
        self.assertNotIn("эскалация дежурному",
                         self.task_file.read_text(encoding="utf-8"),
                         "исход лёг строкой в файл задачи")
        # Второй заход по той же строке не повторяет ни записи, ни зова:
        # счётчик попыток сверх потолка значит, что исход уже ушёл.
        lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                       home=str(self.home))
        shouts = [a for a in call.calls if "notify.py" in " ".join(a)]
        self.assertEqual(len(shouts), 1)
        self.assertEqual(len(self.incidents()), 1, self.incidents())

    def test_missing_stage_with_dependency_escalates_without_starting(self):
        waiting = {"id": "DK-21", "held_by": ["DK-543"], "accept": "mixed"}
        call = Fake(board([waiting]))
        for _ in range(2):
            lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                           home=str(self.home))
            self.assertEqual(raised, 0)
            self.assertIn("DK-543", " ".join(lines))
            self.assertIn("исход дежурному", " ".join(lines))
        self.assertFalse(any("run" in a for a in call.calls))
        recs = self.incidents()
        self.assertEqual(len(recs), 1, recs)
        why = "%s: %s" % (recs[0]["reason"], recs[0]["why"])
        self.assertIn("состояние исполнителя неизвестно", why)
        self.assertIn("запуск работы запрещён", why)
        self.assertIn("без разработки и снятия зависимостей", why)
        self.assertEqual(waiting["held_by"], ["DK-543"])

    def test_missing_stage_without_dependency_also_needs_diagnosis(self):
        call = Fake(board([{"id": "DK-21"}]))
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home), act=False)
        self.assertEqual(raised, 0)
        self.assertIn("без записи этапа", " ".join(lines))
        self.assertIn("передалась бы дежурному", " ".join(lines))
        self.assertEqual(self.incidents(), [], "сухой прогон записал инцидент")
        self.assertFalse(any("run" in a for a in call.calls))

    def test_dependency_blocks_resume_of_known_orphan(self):
        waiting = dict(row("DK-21", "разработка", "сессии нет, брошена"),
                       held_by=["DK-543"])
        call = Fake(board([waiting]))
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 0)
        self.assertIn("запуск работы запрещён", " ".join(lines))
        self.assertFalse(any("run" in a for a in call.calls))

    def test_missing_stage_live_owner_or_session_is_left_alone(self):
        lock = self.home / "task-DK-21.lock"
        lock.mkdir()
        (lock / "pid").write_text(str(os.getpid()), encoding="utf-8")
        for extra in ({}, {"stage_head": "голова жива"},
                      {"stage_session": "сессия жива"}):
            with self.subTest(extra=extra):
                call = Fake(board([dict({"id": "DK-21"}, **extra)]))
                lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                               home=str(self.home))
                self.assertEqual(raised, 0)
                self.assertNotIn("исход дежурному", " ".join(lines))
            if not extra:
                (lock / "pid").unlink()
                lock.rmdir()
        import watch
        with unittest.mock.patch.object(watch, "session_rows", return_value=[
                {"задача": "DK-21", "сессия": "live"}]), \
                unittest.mock.patch.object(watch, "session_alive", return_value=True):
            call = Fake(board([{"id": "DK-21"}]))
            lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                           home=str(self.home))
        self.assertEqual(raised, 0)
        self.assertNotIn("исход дежурному", " ".join(lines))

    def test_missing_stage_does_not_diagnose_goals_or_check(self):
        for waiting, section in (({"id": "DK-21", "title": "Цель: работа"}, "in-progress"),
                                 ({"id": "DK-21", "accept": "mixed"}, "check")):
            call = Fake(board([waiting], key=section))
            lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                           home=str(self.home))
            self.assertEqual(raised, 0)
            self.assertNotIn("исход дежурному", " ".join(lines))


class GoalCycleCase(unittest.TestCase):
    """Строка живого цикла цели не поднимается вторым окном (DK-1442):
    исполнителя ей поднимает сам цикл, и конвейер отказывается поднимать
    соседа в то же дерево. Мера живости цикла это pid замка цели."""

    GOAL_TASK = ("# DK-7: строка\n\n"
                 "Цель: [tasks/DK-900.md](../../tasks/DK-900.md)\n\n"
                 "## Ход работы\n")
    PLAIN_TASK = "# DK-7: строка\n\n## Ход работы\n"

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home)]))
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.root)]))
        tasks = self.root / "docs" / "tasks"
        tasks.mkdir(parents=True)
        self.task_file = tasks / "DK-7.md"
        (tasks / "DK-900.md").write_text("# DK-900: цель\n", encoding="utf-8")

    def stand(self, rows, text=GOAL_TASK):
        self.task_file.write_text(text, encoding="utf-8")
        trees = "worktree %s\nbranch refs/heads/dk-7-fix\n" % self.root
        return LiftCall(board(rows), trees)

    def cycle(self, pid):
        lock = self.root / ".devkit" / "goal-DK-900.lock"
        lock.mkdir(parents=True)
        (lock / "pid").write_text(str(pid), encoding="utf-8")

    def dead_pid(self):
        gone = subprocess.Popen(["true"])
        gone.wait()
        return gone.pid

    def test_live_cycle_keeps_orphan_row_down(self):
        """Брошенная на вид строка с живым циклом цели не поднимается, а
        говорится словами: молчание было бы неотличимо от поднятого окна."""
        self.cycle(os.getpid())
        call = self.stand([row("DK-7", "разработка", "сессии нет, брошена")])
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 0)
        self.assertIn("цикл цели DK-900", " ".join(lines))
        self.assertIn("второе окно не поднимается", " ".join(lines))
        self.assertFalse(any("run" in a for a in call.calls))

    def test_dead_cycle_releases_row(self):
        """Мёртвый pid замка цикла никого не держит: строка поднимается."""
        self.cycle(self.dead_pid())
        call = self.stand([row("DK-7", "разработка", "сессии нет, брошена")])
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 1)
        self.assertFalse(any("цикл цели" in ln for ln in lines))

    def test_row_without_goal_link_lifts(self):
        """Без строки связи с целью ограждение не работает: обычный подъём."""
        call = self.stand([row("DK-7", "разработка", "сессии нет, брошена")],
                          text=self.PLAIN_TASK)
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 1)

    def test_live_cycle_saves_missing_stage_from_duty(self):
        """Строка без записи этапа с живым циклом не уходит дежурному: работа
        идёт у цикла, и диагностика подняла бы второго исполнителя."""
        self.cycle(os.getpid())
        call = self.stand([{"id": "DK-7"}])
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 0)
        said = " ".join(lines)
        self.assertIn("цикл цели DK-900", said)
        self.assertNotIn("исход дежурному", said)
        self.assertNotIn("эскалация дежурному",
                         self.task_file.read_text(encoding="utf-8"))

    def test_goal_of_reads_header_until_section(self):
        """Ключ цели берётся из шапки: строка ниже раздела и ссылка в пустоту
        связи не делают."""
        self.task_file.write_text(self.GOAL_TASK, encoding="utf-8")
        self.assertEqual(lift.goal_of(str(self.root), "DK-7"), "DK-900")
        self.task_file.write_text(
            "# DK-7: строка\n\n## Ход работы\n\nЦель: [tasks/DK-900.md]"
            "(../../tasks/DK-900.md)\n", encoding="utf-8")
        self.assertEqual(lift.goal_of(str(self.root), "DK-7"), "")
        self.task_file.write_text(
            "# DK-7: строка\n\nЦель: [tasks/DK-404.md](../../tasks/DK-404.md)\n\n"
            "## Ход работы\n", encoding="utf-8")
        self.assertEqual(lift.goal_of(str(self.root), "DK-7"), "")
        self.assertEqual(lift.goal_of(str(self.root), "DK-404"), "")


class TickCase(unittest.TestCase):
    """Врезка в тик сторожка отдаёт строки отчёта, а не пару.

    Тик складывает ответы работ в один список и пишет их построчно. Пара,
    возвращённая туда как есть, роняла весь тик на конкатенации списка со
    строкой, и сторожок молчал до починки.
    """

    def test_watch_work_returns_lines(self):
        import watch
        lines = watch.lift_rows("/root", call=Fake(board([])), taskctl="taskctl")
        self.assertIsInstance(lines, list)
        for ln in lines:
            self.assertIsInstance(ln, str)


class TreesCase(unittest.TestCase):
    """Уборка деревьев прогона: находки считает разбор доктора, снимает он же.

    Уборка необратима, каталог уходит с диска вместе с записью о дереве, и
    поведение сухого прогона тут важнее прочего.
    """

    def setUp(self):
        import runtrees
        self.mod = runtrees
        self.found = [("/T/shipctl-merge-1/tree", "/repo", "/T/shipctl-merge-1/tree")]
        self.dropped = []
        self.old_ab = runtrees.abandoned
        self.old_drop = runtrees.drop
        runtrees.abandoned = lambda *a, **kw: self.found
        runtrees.drop = lambda path, repo, tree: self.dropped.append(path)

        def back():
            runtrees.abandoned = self.old_ab
            runtrees.drop = self.old_drop
        self.addCleanup(back)

    def test_act_drops_trees(self):
        lines = lift.stale_trees()
        self.assertEqual(self.dropped, ["/T/shipctl-merge-1/tree"])
        self.assertIn("снято брошенных деревьев прогона 1", " ".join(lines))

    def test_dry_run_keeps_trees(self):
        lines = lift.stale_trees(act=False)
        self.assertEqual(self.dropped, [])
        self.assertIn("снялись бы", " ".join(lines))

    def test_nothing_found(self):
        self.found = []
        self.assertIn("брошенных деревьев прогона нет", " ".join(lift.stale_trees()))

    def test_broken_discovery_does_not_break_sweep(self):
        """Отказ разбора уборку не роняет: замки и процессы убираются дальше."""
        def boom(*a, **kw):
            raise RuntimeError("разбор отказал")
        self.mod.abandoned = boom
        lines = lift.stale_trees()
        self.assertIn("посчитать не вышло", " ".join(lines))


class ReplyCase(unittest.TestCase):
    """Лежащая во входе чата реплика человека это повод для подъёма в любом
    статусе строки (DK-1194).

    Прежде такую строку не брал никто. Реплика в задачу, стоящую в Check с
    приёмкой человека, пролежала во входе двадцать минут: панель зовёт подъём
    только у припаркованной вопросом строки, обход ждущих смотрит на Blocked, а
    подъём сирот проверенную строку с приёмкой человека пропускает нарочно.
    """

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home), str(self.root)]))
        self.hook = lift.chat_hook()
        self.assertIsNotNone(self.hook, "подхват реплики hooks/chat-in.py не загрузился")

    def lying(self, tid, text="продолжай, пожалуйста", age=0, head=True):
        """Реплика во входе чата задачи, той же строкой, какую пишет панель.
        Возраст двигает метку времени в начале строки, а без head строка идёт
        рукописной, без метки вовсе."""
        d = self.root / ".devkit" / "chat"
        d.mkdir(parents=True, exist_ok=True)
        line = ("%s, из дашборда: %s" % (stamp(age), text)) if head else text
        (d / ("task-%s.in" % tid)).write_text(line + "\n", encoding="utf-8")

    def addressed(self, tid, sid="aaaa-1111"):
        """Реплика с адресатом: написана живому окну, а не задаче."""
        d = self.root / ".devkit" / "chat"
        d.mkdir(parents=True, exist_ok=True)
        (d / ("task-%s.in" % tid)).write_text(
            "%s, сессии %s, из дашборда: продолжай\n" % (stamp(), sid), encoding="utf-8")

    def checked(self, tid="DK-40", **extra):
        """Строка в Check с приёмкой человека: ровно та, что лежала молча."""
        r = row(tid, "проверка", "сессии нет, брошена")
        r.update({"_section": "check", "accept": "mixed"})
        r.update(extra)
        return r

    def find(self, rows):
        return [r["id"] for r in lift.reply_rows(str(self.root), rows,
                                                home=str(self.home), hook=self.hook)]

    def test_reply_in_check_under_human(self):
        rows = [self.checked()]
        self.assertEqual(lift.orphan_rows(rows), [],
                         "строка Check с приёмкой человека сиротой не считается")
        self.lying("DK-40")
        self.assertEqual(self.find(rows), ["DK-40"])

    def test_empty_input_is_not_a_reason(self):
        self.assertEqual(self.find([self.checked()]), [])

    def test_addressed_line_is_not_a_reason(self):
        """Адрес у реплики это адресат разговора: строка живому окну подъёма не
        просит, его ждёт та сессия, которой она написана."""
        self.addressed("DK-40")
        self.assertEqual(self.find([self.checked()]), [])

    def test_live_head_left_alone(self):
        """Живая голова прочитает реплику сама, и второй ей не надо. Замок тут
        точнее выдержки: панель поднимает голову сразу и следа не оставляет."""
        self.lying("DK-40")
        lock = self.home / "task-DK-40.lock"
        lock.mkdir(parents=True)
        (lock / "pid").write_text("%d\n" % os.getpid(), encoding="utf-8")
        self.assertEqual(self.find([self.checked()]), [])

    def test_dead_head_lets_lift(self):
        """Замок мёртвого владельца подъёму не мешает: работы за ним нет."""
        self.lying("DK-40")
        lock = self.home / "task-DK-40.lock"
        lock.mkdir(parents=True)
        (lock / "pid").write_text("999999\n", encoding="utf-8")
        self.assertEqual(self.find([self.checked()]), ["DK-40"])

    def test_backlog_row_not_read(self):
        """Строку Backlog реплика не поднимает: работу по ней никто не брал, и
        голова на ней шла бы мимо вердикта и перевода в работу. Секции те же,
        что у сирот: доска отдаёт заходу только In progress и Check, и до
        разбора входов строка Backlog не доезжает."""
        self.lying("DK-41")
        call = Fake(board([], backlog=[row("DK-41", "постановка", "сессии нет")]))
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 0)
        self.assertFalse([a for a in call.calls if "run" in a], "строку Backlog подняли")
        self.assertIn("реплик без адресата нет", " ".join(lines))

    def test_stale_reply_left_alone(self):
        """Реплика старше суток головы не поднимает. Первый тик после выката
        нашёл бы во входах реплики недельной давности к строкам, которые давно
        никто не ведёт, и потратил бы сессии на ответы, которых человек уже не
        ждёт."""
        self.lying("DK-40", age=lift.REPLY_TTL + 60)
        fresh, stale = lift.split_reply_rows(str(self.root), [self.checked()],
                                             home=str(self.home), hook=self.hook)
        self.assertEqual([r["id"] for r in fresh], [])
        self.assertEqual([r["id"] for r in stale], ["DK-40"])

    def test_reply_within_a_day_is_fresh(self):
        self.lying("DK-40", age=lift.REPLY_TTL - 60)
        self.assertEqual(self.find([self.checked()]), ["DK-40"])

    def test_line_without_a_stamp_is_fresh(self):
        """Рукописной строке без метки срок мерить нечем, и она считается
        свежей: прочитает её первая же поднятая голова."""
        self.lying("DK-40", text="продолжай", head=False)
        self.assertEqual(self.find([self.checked()]), ["DK-40"])

    def test_stale_reply_named_in_report(self):
        """О реплике, пролежавшей срок, заход не молчит: строка отчёта называет
        её, а подъёма не заказывает."""
        self.lying("DK-40", age=lift.REPLY_TTL + 60)
        # Строка под приёмкой человека: сиротой её подъём не считает, и поднять
        # её мог бы только повод реплики.
        r = dict(row("DK-40", "проверка", "сессии нет, брошена"), accept="mixed")
        call = Fake(board([r], key="check"))
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 0)
        self.assertFalse([a for a in call.calls if "run" in a], "устаревшую реплику подняли")
        said = " ".join(lines)
        self.assertIn("реплики старше суток", said)
        # Обещание «прочитает ближайшая голова» тут не годится: на строке в Check
        # обычная голова до реплики не доходит, и отчёт даёт готовую команду.
        self.assertIn("taskctl run DK-40 -C %s --reply" % self.root, said)

    def test_goal_row_left_alone(self):
        """У цели своя оболочка, переписку она читает сама."""
        self.lying("DK-40")
        self.assertEqual(self.find([self.checked(title="Цель: пробный цикл")]), [])

    def test_codex_work_reply_stays_with_dashboard(self):
        import taskstate

        self.lying("DK-40")
        devhome = self.home / ".devkit"
        root = str(self.root)
        state = taskstate.path(self.home, root, "DK-40")
        state.parent.mkdir(parents=True)
        data = {"version": 1, "root": os.path.realpath(root), "task": "DK-40",
                "stopped": False, "run": {"id": "run-one", "appChat": "as-original",
                "harness": "codex", "model": "sol", "pid": 999999}}
        for active, terminal, stopped in ((True, False, False), (False, True, False),
                                          (False, False, True)):
            with self.subTest(active=active, terminal=terminal, stopped=stopped):
                data["run"].update(appRecovery=active, appRecoveryTerminal=terminal)
                data["stopped"] = stopped
                taskstate.save(self.home, root, "DK-40", data)
                call = Fake(board([row("DK-40", "разработка", "сессии нет, брошена")]))
                lines, raised = lift.lift_root(root, call=call, taskctl="taskctl",
                                               home=str(devhome))
                self.assertEqual(raised, 0, lines)
                self.assertFalse([a for a in call.calls if "run" in a], call.calls)
                self.assertIn("Codex", " ".join(lines))
                self.assertTrue((self.root / ".devkit/chat/task-DK-40.in").is_file())

        data["stopped"] = False
        taskstate.save(self.home, root, "DK-40", data)
        call = Fake(board([row("DK-40", "разработка", "сессии нет, брошена")]))
        _, raised = lift.lift_root(root, call=call, taskctl="taskctl", home=str(devhome))
        self.assertEqual(raised, 1)
        self.assertTrue([a for a in call.calls if "--reply" in a], call.calls)

    def test_lift_root_raises_with_reply_order(self):
        """Заход поднимает строку с репликой своим заказом: «продолжай» увело бы
        голову в работу мимо слов человека."""
        self.lying("DK-40")
        call = Fake(board([row("DK-40", "проверка", "сессии нет, брошена")], key="check"))
        lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 1)
        orders = [a for a in call.calls if "run" in a]
        self.assertTrue(orders, "заказа не было")
        argv = orders[0]
        # Текст заказа собирает сама лестница по флагу: у захода копии нет.
        self.assertIn("--reply", argv)
        self.assertNotIn("--order", argv)
        self.assertIn("во входе чата лежит реплика человека", " ".join(lines))

    def test_reply_lift_notifies_the_reply_task(self):
        """Уведомление подъёма строки с репликой называет задание ответить
        человеку, а не продолжать строку: продолжение увело бы голову в
        старую работу мимо слов человека (DK-1322)."""
        self.lying("DK-40")
        call = Fake(board([row("DK-40", "проверка", "сессии нет, брошена")], key="check"))
        with unittest.mock.patch("watch.shout", return_value="отправлено") as shout:
            lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                           home=str(self.home))
        self.assertEqual(raised, 1)
        self.assertEqual(shout.call_count, 1, "уведомления о подъёме не было")
        body = shout.call_args[0][1]
        self.assertIn("ответить на лежащую реплику", body)
        self.assertNotIn("задание: продолжать строку", body)


class ReplyCallCase(unittest.TestCase):
    """Зов человеку к реплике, которой не досталось головы за три попытки.

    Молчание в ответ человеку неотличимо от штатного ожидания, и об исчерпанном
    потолке зовут громко, с готовой командой подъёма. Зовут один раз: троттлинг
    уведомителя короче тика, и без своей памяти баннер повторялся бы каждые пять
    минут.
    """

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home), str(self.root)]))
        d = self.root / ".devkit" / "chat"
        d.mkdir(parents=True)
        (d / "task-DK-50.in").write_text(
            "%s, из дашборда: продолжай\n" % stamp(), encoding="utf-8")
        # Потолок попыток уже исчерпан, и отметка старше выдержки: иначе строка
        # считалась бы только что поднятой.
        old = time.time() - lift.SETTLE - 60
        for _ in range(lift.LIFT_TRIES):
            lift.mark_lifted(str(self.root), "DK-50", home=str(self.home), now=old)

    def lift(self):
        call = Fake(board([row("DK-50", "проверка", "сессии нет, брошена")], key="check"))
        with unittest.mock.patch("watch.shout", return_value="отправлено") as shout:
            lines, raised = lift.lift_root(str(self.root), call=call, taskctl="taskctl",
                                          home=str(self.home))
        return lines, raised, shout

    def test_spent_reply_calls_human_once(self):
        lines, raised, shout = self.lift()
        self.assertEqual(raised, 0)
        self.assertIn("поднималась %d раза подряд" % lift.LIFT_TRIES, " ".join(lines))
        self.assertEqual(shout.call_count, 1, "зова не было либо он не один")
        title, body = shout.call_args[0][0], shout.call_args[0][1]
        self.assertIn("DK-50", title)
        # Команда с --reply: без флага голова на строке в Check с приёмкой встала
        # бы стопом до первого хода, и реплика лежала бы дальше.
        self.assertIn("taskctl run DK-50 -C %s --reply" % self.root, body)
        # Второй заход о том же молчит: зов состоялся, а строка так и лежит.
        _, _, again = self.lift()
        self.assertEqual(again.call_count, 0, "баннер повторился на следующем тике")


class ReplyRefusalCase(unittest.TestCase):
    """Отказ подъёма по реплике: зовут не на всякий код возврата.

    Занятый замок значит, что голову задачи держит живая работа, и реплику она
    прочитает подхватом. Баннер «реплика лежит недоставленной» там был бы
    неправдой, а сломанная раскладка машины это настоящее молчание в ответ.
    """

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home), str(self.root)]))
        d = self.root / ".devkit" / "chat"
        d.mkdir(parents=True)
        (d / "task-DK-60.in").write_text(
            "%s, из дашборда: продолжай\n" % stamp(), encoding="utf-8")

    def lift(self, code):
        """Заход, где заказ подъёма отвечает названным кодом."""
        rows = board([row("DK-60", "проверка", "сессии нет, брошена")], key="check")
        call = Fake(rows)

        def run(argv, **kw):
            call.calls.append(argv)
            if "run" in argv:
                return subprocess.CompletedProcess(argv, code, "слова заказа", "")
            return subprocess.CompletedProcess(argv, 0, rows, "")

        with unittest.mock.patch("watch.shout", return_value="отправлено") as shout:
            lines, raised = lift.lift_root(str(self.root), call=run, taskctl="taskctl",
                                          home=str(self.home))
        return lines, raised, shout

    def test_busy_lock_calls_nobody(self):
        lines, raised, shout = self.lift(3)
        self.assertEqual(raised, 0)
        self.assertIn("подъём отбит кодом 3", " ".join(lines))
        self.assertEqual(shout.call_count, 0, "баннер ушёл при живой голове задачи")

    def test_ladder_call_is_not_doubled(self):
        """Кодом 1 лестница говорит, что человека позвала сама."""
        _, _, shout = self.lift(1)
        self.assertEqual(shout.call_count, 0, "баннер о том же молчании ушёл вторым")

    def test_broken_setup_calls_human(self):
        lines, _, shout = self.lift(2)
        self.assertEqual(shout.call_count, 1, "сломанная раскладка осталась без зова")
        self.assertIn("человек позван к лежащей реплике", " ".join(lines))


class IncidentLiftCase(unittest.TestCase):
    """Приостановка автоматического подъёма по открытым инцидентам (DK-1415).

    Мёртвый замок при строке в работе значит погибший процесс конвейера:
    остановка получает запись инцидента, а строка стоит до разбора дежурным.
    Ответ человеку приостановка не трогает.
    """

    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(self.home)]))
        import duty
        self.hook = duty.incidents_mod()
        os.environ[self.hook.LOG_ENV] = str(self.home / "incidents.jsonl")
        self.addCleanup(os.environ.pop, self.hook.LOG_ENV, None)

    def dead_lock(self, tid):
        gone = subprocess.Popen(["/usr/bin/true"])
        gone.wait()
        lock = self.home / ("task-%s.lock" % tid)
        lock.mkdir()
        (lock / "pid").write_text("%d\n" % gone.pid, encoding="utf-8")

    def test_dead_lock_opens_incident_and_holds_the_row(self):
        self.dead_lock("DK-77")
        call = Fake(board([row("DK-77", "разработка", "сессии нет, брошена")]))
        lines, raised = lift.lift_root("/root", call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 0)
        self.assertEqual([a for a in call.calls if "run" in a], [],
                         "строка с инцидентом поднялась: %s" % call.calls)
        joined = " ".join(lines)
        self.assertIn("конвейер исчез без стопа", joined)
        self.assertIn("приостановлен", joined)
        rec = self.hook.open_for("DK-77")
        self.assertTrue(rec, "инцидент не записался")
        self.assertEqual(rec.get("reason"), self.hook.PROC_GONE)

    def test_repeat_of_dead_lock_grows_the_same_incident(self):
        self.dead_lock("DK-78")
        rows = board([row("DK-78", "разработка", "сессии нет, брошена")])
        first = lift.lift_root("/root", call=Fake(rows), taskctl="taskctl",
                               home=str(self.home))
        second = lift.lift_root("/root", call=Fake(rows), taskctl="taskctl",
                                home=str(self.home))
        records = self.hook.read()
        self.assertEqual(len(records), 1, records)
        self.assertGreater(records[0].get("seen"), 1)
        self.assertIn("приостановлен", " ".join(first[0] + second[0]))

    def test_open_incident_of_any_reason_holds_the_row(self):
        ident = self.hook.report("DK-79", self.hook.PASSES_OUT, "проходы исчерпаны",
                                 root="/root")
        self.assertTrue(ident)
        call = Fake(board([row("DK-79", "разработка", "сессии нет, брошена")]))
        lines, raised = lift.lift_root("/root", call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 0)
        self.assertEqual([a for a in call.calls if "run" in a], [],
                         "строка с открытым инцидентом поднялась: %s" % call.calls)
        self.assertIn("автоматический подъём приостановлен", " ".join(lines))

    def test_reply_is_still_answered(self):
        root = Path(tempfile.mkdtemp())
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", str(root)]))
        self.hook.report("DK-80", self.hook.HEAD_EXIT, "голова вышла", root=str(root))
        call = Fake(board([row("DK-80", "разработка", "сессии нет, брошена")]))
        d = root / ".devkit" / "chat"
        d.mkdir(parents=True)
        (d / "task-DK-80.in").write_text(
            "%s, из дашборда: что там со слиянием\n" % stamp(), encoding="utf-8")
        lines, raised = lift.lift_root(str(root), call=call, taskctl="taskctl",
                                       home=str(self.home))
        orders = [a for a in call.calls if "run" in a]
        self.assertEqual(len(orders), 1, call.calls)
        self.assertIn("--reply", orders[0])
        self.assertIn("приостановлен", " ".join(lines))

    def test_live_lock_keeps_the_usual_lift(self):
        lock = self.home / "task-DK-81.lock"
        lock.mkdir()
        (lock / "pid").write_text("%d\n" % os.getpid(), encoding="utf-8")
        call = Fake(board([row("DK-81", "разработка", "сессии нет, брошена")]))
        lines, raised = lift.lift_root("/root", call=call, taskctl="taskctl",
                                       home=str(self.home))
        self.assertEqual(raised, 1)
        self.assertTrue([a for a in call.calls if "run" in a], "заказа не было")
        self.assertEqual(self.hook.read(), [], "живой замок дал запись инцидента")

    def test_dry_run_reports_without_writing(self):
        self.dead_lock("DK-82")
        call = Fake(board([row("DK-82", "разработка", "сессии нет, брошена")]))
        lines, raised = lift.lift_root("/root", call=call, taskctl="taskctl",
                                       home=str(self.home), act=False)
        self.assertEqual(self.hook.read(), [], "dry-run записал инцидент")
        self.assertIn("записался бы инцидент", " ".join(lines))


if __name__ == "__main__":
    unittest.main()
