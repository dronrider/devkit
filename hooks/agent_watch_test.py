#!/usr/bin/env python3
"""Самопроверка сторожа фоновых работ (DK-519, разряд команд DK-571): реестр
запущенных работ и сдача сессии того, о чём её не уведомили. Разбор идёт с
живых образцов запуска и конца хода, стенд это временный каталог реестра и
подложный транскрипт, а время и ожидание вести подставляются, чтобы прогон не
зависел ни от часов, ни от sleep.
Хук вдобавок гоняется подпроцессом с подсунутым stdin: важно не только что
функция считает, но и что команда из settings.json печатает решение и уходит
нулём.
"""
from concurrent.futures import ThreadPoolExecutor
import importlib
import io
import json
import os
import subprocess
import sys
import tempfile
from threading import Event
import time
import unittest
from datetime import datetime
from unittest.mock import patch

HERE = os.path.dirname(os.path.abspath(__file__))
HOOK = os.path.join(HERE, "agent-watch.py")
DATA = os.path.join(HERE, "testdata", "claude-code")

sys.path.insert(0, HERE)
import hookio  # noqa: E402
import stagerun  # noqa: E402
watch = importlib.import_module("agent-watch")

SID = "0ebb6e3b-7d4e-4b8b-8a82-a340dd843209"
AID = "a555b8615fe4588f3"
# ID фоновой команды и сама команда: ID у харнеса короткий и не похож на ID
# субагента, и путать их в стенде незачем.
SHID = "boat3slub"
CMD = "shipctl merge DK-571"
NOW = 1787657000.0


def sample(name):
    with open(os.path.join(DATA, name + ".json"), encoding="utf-8") as f:
        return json.load(f)


def event(kind, session=SID, transcript="", agent_id="", agent_type="general-purpose",
          description="", output="", message="", jobs=(), active=False,
          job_kind="subagent", command="", owner="", model="", duration=0.0, report="",
          cwd="/tmp/work", agent_transcript="", failed=False):
    return hookio.Agent(kind=kind, session=session, cwd=cwd, transcript=transcript,
                        agent_id=agent_id, owner=owner, job=job_kind, agent_type=agent_type,
                        description=description, command=command, output=output,
                        message=message, jobs=jobs, active=active, model=model,
                        duration=duration, report=report, agent_transcript=agent_transcript,
                        failed=failed)


def job(agent_id=AID, kind="subagent", status="running", description="разбор", command=""):
    return hookio.Job(id=agent_id, kind=kind, status=status, description=description,
                      command=command)


def notice(job_id=SHID, code=0, name="Слияние ветки"):
    """Весть харнеса о конце фоновой команды, снятая живьём (DK-571): очередь
    несёт её в транскрипт целиком, вместе с кодом возврата в тексте."""
    return ('{"type":"queue-operation","operation":"enqueue","content":"<task-notification>\\n'
            '<task-id>%s</task-id>\\n<status>completed</status>\\n'
            '<summary>Background command \\"%s\\" completed (exit code %d)</summary>\\n'
            '</task-notification>"}\n' % (job_id, name, code))


class Sleeper(object):
    """Подставное ожидание: считает, сколько сторож просидел бы на транскрипте."""

    def __init__(self):
        self.slept = 0.0

    def __call__(self, seconds):
        self.slept += seconds


class Watch(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp(prefix="dk519-")
        self.env = {watch.DIR_ENV: self.dir}
        self.out = []

    def handle(self, ev, now=NOW, env=None):
        """Событие через сторожа. Возвращает напечатанное решение либо None."""
        sink = _Sink()
        self.sleeper = Sleeper()
        watch.handle(ev, self.env if env is None else env, now, self.sleeper, sink)
        return sink.value()

    def registry(self):
        return watch.load_registry(watch.registry_path(SID, self.env))

    def transcript(self, text=""):
        path = os.path.join(self.dir, "session.jsonl")
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)
        return path

    def launch(self, agent_id=AID, description="разбор черновиков", output="/tmp/out.txt",
               now=NOW):
        return self.handle(event(hookio.AGENT_LAUNCHED, agent_id=agent_id,
                                 description=description, output=output), now=now)

    def finish(self, agent_id=AID, message="разобрано три черновика", now=NOW):
        return self.handle(event(hookio.SUBAGENT_DONE, agent_id=agent_id, message=message),
                           now=now)

    def launch_shell(self, job_id=SHID, command=CMD, description="слияние задачи", now=NOW):
        return self.handle(event(hookio.AGENT_LAUNCHED, agent_id=job_id, agent_type="",
                                 job_kind="shell", command=command,
                                 description=description), now=now)

    def send(self, agent_id=AID, description="Замечания ревью", failed=False,
             now=NOW + 30):
        return self.handle(event(hookio.MESSAGE_SENT, agent_id=agent_id,
                                 description=description, failed=failed), now=now)

    def journal(self):
        with open(os.path.join(self.dir, "agents.log"), encoding="utf-8") as f:
            return f.read()

    # Разбор живых образцов

    def test_launch_sample_is_a_background_agent(self):
        ev = hookio.parse_agent("claude-code", sample("tool-done-agent-launch"))
        self.assertEqual(ev.kind, hookio.AGENT_LAUNCHED)
        self.assertEqual(ev.agent_id, "ac08b50abbc64e119")
        self.assertEqual(ev.agent_type, "general-purpose")
        self.assertTrue(ev.output.endswith(".output"))

    def test_plain_tool_turn_is_not_a_launch(self):
        self.assertIsNone(hookio.parse_agent("claude-code", sample("tool-done-bash")))

    def test_turn_sample_carries_the_background_jobs(self):
        ev = hookio.parse_agent("claude-code", sample("turn-done-background"))
        self.assertEqual(ev.kind, hookio.TURN_DONE)
        self.assertEqual([(j.id, j.kind, j.status) for j in ev.jobs],
                         [("ac08b50abbc64e119", "subagent", "running")])

    def test_subagent_sample_names_the_agent(self):
        ev = hookio.parse_agent("claude-code", sample("subagent-done"))
        self.assertEqual(ev.kind, hookio.SUBAGENT_DONE)
        self.assertEqual(ev.agent_id, "a7131ebeaabc745f2")

    # Реестр

    def test_launch_lands_in_the_registry(self):
        self.launch()
        entry = self.registry()[AID]
        self.assertEqual(entry["state"], watch.RUNNING)
        self.assertEqual(entry["description"], "разбор черновиков")
        self.assertEqual(entry["output"], "/tmp/out.txt")

    def test_finish_marks_the_entry_done(self):
        self.launch()
        self.finish()
        entry = self.registry()[AID]
        self.assertEqual(entry["state"], watch.DONE)
        self.assertEqual(entry["message"], "разобрано три черновика")

    def test_synchronous_agent_stays_out_of_the_registry(self):
        # Конец субагента, которого никто не запускал фоном: он отчитался ходом
        # инструмента, и сторожу тут делать нечего.
        self.finish(agent_id="deadbeef")
        self.assertEqual(self.registry(), {})

    # Сдача

    def test_finished_agent_without_a_notice_is_handed_over(self):
        # Регрессия DK-519: ход кончился, отчёт субагента до сессии не дошёл, и
        # без сторожа сессия ушла бы спать, считая его работающим.
        path = self.transcript("")
        self.launch()
        self.finish()
        said = self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 60)
        self.assertIsNotNone(said)
        self.assertEqual(said["decision"], "block")
        self.assertIn(AID, said["reason"])
        self.assertIn("разобрано три черновика", said["reason"])
        self.assertIn("/tmp/out.txt", said["reason"])
        self.assertTrue(self.registry()[AID]["told"])

    def test_delivered_notice_keeps_the_watchdog_quiet(self):
        path = self.transcript('{"type":"queue-operation","content":"<task-notification>\\n'
                               '<task-id>%s</task-id>"}\n' % AID)
        self.launch()
        self.finish()
        self.assertIsNone(self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 60))
        self.assertTrue(self.registry()[AID]["told"])

    def test_fresh_finish_waits_for_the_notice(self):
        # Конец, случившийся секунду назад: весть харнеса ещё в пути, и сторож
        # пережидает её, а не сдаёт наперегонки.
        path = self.transcript("")
        self.launch()
        self.finish()
        self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 1)
        self.assertAlmostEqual(self.sleeper.slept, watch.GRACE - 1, places=3)

    def test_pack_of_finishes_waits_once(self):
        # Замечание ревью: диспетчер поднимает исполнителей пачкой, и три конца
        # подряд не должны складывать задержку конца хода. Срок у пачки один.
        path = self.transcript("")
        for n in range(3):
            self.launch(agent_id="agent%d" % n, description="работа %d" % n)
            self.finish(agent_id="agent%d" % n, message="готово %d" % n)
        said = self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 1)
        self.assertAlmostEqual(self.sleeper.slept, watch.GRACE - 1, places=3)
        for n in range(3):
            self.assertIn("работа %d" % n, said["reason"])

    def test_old_finish_is_handed_over_at_once(self):
        path = self.transcript("")
        self.launch()
        self.finish()
        self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 60)
        self.assertEqual(self.sleeper.slept, 0.0)

    def test_handover_happens_once(self):
        path = self.transcript("")
        self.launch()
        self.finish()
        self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 60)
        self.assertIsNone(self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 61))

    def test_running_agent_is_left_alone(self):
        path = self.transcript("")
        self.launch()
        self.assertIsNone(self.handle(event(hookio.TURN_DONE, transcript=path, jobs=(job(),)),
                                      now=NOW + 60))
        self.assertEqual(self.registry()[AID]["state"], watch.RUNNING)

    def test_agent_gone_from_the_job_list_is_reported_lost(self):
        # Субагент, убитый перезапуском процесса харнеса: конца его сессия не
        # видела, и в перечне фоновых работ его больше нет.
        path = self.transcript("")
        self.launch()
        said = self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 60)
        self.assertIn("кончился молча", said["reason"])
        self.assertEqual(self.registry()[AID]["state"], watch.LOST)

    def test_failed_job_is_reported(self):
        path = self.transcript("")
        self.launch()
        said = self.handle(event(hookio.TURN_DONE, transcript=path,
                                 jobs=(job(status="failed"),)), now=NOW + 60)
        self.assertIn("кончился молча", said["reason"])

    def test_someone_elses_job_does_not_count(self):
        # Фоновая команда оболочки с тем же ID сторожа не касается: он смотрит
        # только на работы разряда subagent.
        path = self.transcript("")
        self.launch()
        said = self.handle(event(hookio.TURN_DONE, transcript=path,
                                 jobs=(job(kind="shell"),)), now=NOW + 60)
        self.assertIsNotNone(said)

    # Возобновление сообщением (DK-1415). Образцы хода SendMessage собраны
    # по форме входа инструмента, живого снимка на машине не было: свидетельства
    # ночной остановки лежат на другой машине, и разбор ответа оборонителен.

    def test_send_sample_is_a_message_to_the_agent(self):
        ev = hookio.parse_agent("claude-code", sample("tool-done-send-message"))
        self.assertEqual(ev.kind, hookio.MESSAGE_SENT)
        self.assertEqual(ev.agent_id, AID)
        self.assertEqual(ev.description, "Замечания ревью DK-1415")
        self.assertFalse(ev.failed)

    def test_send_error_sample_is_a_failed_message(self):
        ev = hookio.parse_agent("claude-code", sample("tool-done-send-error"))
        self.assertEqual(ev.kind, hookio.MESSAGE_SENT)
        self.assertTrue(ev.failed)

    def test_message_returns_the_finished_agent_to_running(self):
        # Регрессия DK-1415: голова возобновила завершённого исполнителя
        # SendMessage'ом, реестр остался в done, конвейер трижды посчитал
        # проход пустым и погасил окно вместе с живой работой.
        self.launch()
        self.finish()
        self.send()
        entry = self.registry()[AID]
        self.assertEqual(entry["state"], watch.RUNNING)
        self.assertEqual(entry["resumed"], NOW + 30)
        self.assertFalse(entry["told"])
        self.assertEqual(entry["message"], "")
        self.assertIn("возобновление сообщением", self.journal())

    def test_composite_address_finds_the_agent(self):
        self.launch()
        self.finish()
        self.send(agent_id="worker [%s]" % AID)
        self.assertEqual(self.registry()[AID]["state"], watch.RUNNING)

    def test_repeat_message_does_not_duplicate_the_launch(self):
        self.launch()
        self.finish()
        self.send()
        self.send(now=NOW + 40)
        self.assertEqual(self.journal().count("возобновление сообщением"), 1)
        self.assertEqual(self.registry()[AID]["resumed"], NOW + 30)

    def test_message_to_a_running_agent_is_not_a_launch(self):
        # Сообщение работающему это разговор с живой работой, а не запуск.
        self.launch()
        self.send()
        self.assertNotIn("resumed", self.registry()[AID])
        self.assertNotIn("возобновление", self.journal())

    def test_message_to_a_stranger_is_not_a_launch(self):
        self.send(agent_id="deadbeef")
        self.assertEqual(self.registry(), {})

    def test_failed_send_does_not_resume(self):
        self.launch()
        self.finish()
        self.send(failed=True)
        self.assertEqual(self.registry()[AID]["state"], watch.DONE)

    def test_resumed_agent_finishes_and_hands_over_again(self):
        # Сдача конца ставится заново: первое завершение сессии уже узнала,
        # а конец возобновлённой работы должен поднять ей ход.
        path = self.transcript("")
        self.launch()
        self.finish()
        self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 60)
        self.send(now=NOW + 90)
        self.finish(message="замечания исправлены", now=NOW + 120)
        said = self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 180)
        self.assertIsNotNone(said)
        self.assertEqual(said["decision"], "block")
        self.assertIn("замечания исправлены", said["reason"])

    # Разряд команд оболочки (DK-571)

    def test_background_command_sample_is_a_launch(self):
        ev = hookio.parse_agent("claude-code", sample("tool-done-bash-background"))
        self.assertEqual(ev.kind, hookio.AGENT_LAUNCHED)
        self.assertEqual(ev.job, "shell")
        self.assertEqual(ev.agent_id, "bpmzinhpl")
        self.assertIn("sleep 8", ev.command)

    def test_shell_turn_sample_carries_the_command(self):
        ev = hookio.parse_agent("claude-code", sample("turn-done-shell"))
        self.assertEqual([(j.id, j.kind, j.status) for j in ev.jobs],
                         [("boat3slub", "shell", "running")])
        self.assertIn("sleep 40", ev.jobs[0].command)

    def test_command_launch_lands_in_the_registry(self):
        self.launch_shell()
        entry = self.registry()[SHID]
        self.assertEqual(entry["job"], "shell")
        self.assertEqual(entry["command"], CMD)
        self.assertEqual(entry["state"], watch.RUNNING)
        line = self.journal()
        self.assertIn("разряд shell", line)
        self.assertIn("событие запуск", line)
        self.assertIn(CMD, line)

    def test_command_from_a_subagent_keeps_both_records(self):
        # Предмет DK-966. Исполнитель пустил фоновую команду, и до правки её
        # запись ложилась ключом субагента: живой исполнитель пропадал из
        # реестра, оболочка конвейера считала фоновую работу конченной и
        # снимала окно вместе с ним. Событие собрано из двух живых образцов:
        # номер фоновой работы взят у команды, ID субагента у хода внутри
        # субагента.
        raw = sample("tool-done-bash-background")
        inside = sample("tool-done-subagent")
        raw["agent_id"] = inside["agent_id"]
        raw["agent_type"] = inside["agent_type"]
        ev = hookio.parse_agent("claude-code", raw)._replace(session=SID)
        self.assertEqual(ev.agent_id, "bpmzinhpl")
        self.assertEqual(ev.owner, inside["agent_id"])
        self.launch(agent_id=inside["agent_id"])
        self.handle(ev, now=NOW)
        got = self.registry()
        self.assertEqual(sorted(got), sorted([inside["agent_id"], "bpmzinhpl"]))
        self.assertEqual(got[inside["agent_id"]]["job"], "subagent")
        self.assertEqual(got[inside["agent_id"]]["state"], watch.RUNNING)
        self.assertEqual(got["bpmzinhpl"]["job"], "shell")
        self.assertIn("запущено субагентом %s" % inside["agent_id"], self.journal())

    def test_command_from_the_job_list_is_registered(self):
        # Раскладка хуков, положенная до разряда команд, зовёт сторожа одним
        # инструментом делегирования, и запуск команды до него не доходит.
        # Перечень работ конца хода приходит всегда, и счёт заводится по нему.
        said = self.handle(event(hookio.TURN_DONE, transcript=self.transcript(""),
                                 jobs=(job(SHID, kind="shell", command=CMD),)), now=NOW + 60)
        self.assertIsNone(said)
        entry = self.registry()[SHID]
        self.assertEqual(entry["job"], "shell")
        self.assertEqual(entry["command"], CMD)
        self.assertEqual(entry["state"], watch.RUNNING)
        self.assertIn("событие запуск", self.journal())

    def test_running_command_is_not_counted_lost(self):
        # Команда, которую харнес всё ещё числит своей, идёт, и сдавать про неё
        # нечего: пропажа считается только по субагентам.
        self.launch_shell()
        said = self.handle(event(hookio.TURN_DONE, transcript=self.transcript(""),
                                 jobs=(job(SHID, kind="shell", command=CMD),)), now=NOW + 60)
        self.assertIsNone(said)
        self.assertEqual(self.registry()[SHID]["state"], watch.RUNNING)

    def test_command_alive_at_the_end_of_the_turn_leaves_a_line(self):
        # Ход кончился, команда идёт: разбудить сессию её концу нечем, и умрёт
        # она вместе с сессией. Строка журнала это единственный след.
        self.launch_shell()
        self.handle(event(hookio.TURN_DONE, transcript=self.transcript(""),
                          jobs=(job(SHID, kind="shell", command=CMD),)), now=NOW + 60)
        line = self.journal()
        self.assertIn("событие ожидание", line)
        self.assertIn("разряд shell", line)
        self.assertIn("вместе с сессией", line)

    def test_command_gone_from_the_job_list_is_finished(self):
        # Своего события про конец команды у харнеса нет, и конец её виден
        # только тем, что работы в перечне не стало. Код возврата приезжает
        # вестью харнеса, и она же значит, что сессия про конец знает.
        path = self.transcript(notice())
        self.launch_shell()
        said = self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 60)
        self.assertIsNone(said)
        entry = self.registry()[SHID]
        self.assertEqual(entry["state"], watch.DONE)
        line = self.journal()
        self.assertIn("событие конец", line)
        self.assertIn("код возврата 0", line)
        self.assertIn(CMD, line)

    def test_finished_command_without_a_notice_is_handed_over(self):
        # Регрессия DK-571: фоновое слияние доехало, весть о нём потерялась, и
        # сессия ушла бы спать, считая команду идущей.
        path = self.transcript("")
        self.launch_shell()
        said = self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 60)
        self.assertIsNotNone(said)
        self.assertEqual(said["decision"], "block")
        self.assertIn("фоновая команда", said["reason"])
        self.assertIn(CMD, said["reason"])
        self.assertIn(SHID, said["reason"])
        self.assertTrue(self.registry()[SHID]["told"])
        self.assertIn("событие сдача", self.journal())

    def test_failed_command_carries_its_exit_code(self):
        # Код возврата читается из вести харнеса, а не выдумывается: упавшее
        # слияние отличается от прошедшего только им.
        path = self.transcript(notice(code=1))
        self.launch_shell()
        self.handle(event(hookio.TURN_DONE, transcript=path), now=NOW + 60)
        self.assertEqual(self.registry()[SHID]["message"], "1")
        self.assertIn("код возврата 1", self.journal())

    def test_continued_turn_is_not_handed_over_twice(self):
        path = self.transcript("")
        self.launch()
        self.finish()
        self.assertIsNone(self.handle(event(hookio.TURN_DONE, transcript=path, active=True),
                                      now=NOW + 60))

    def test_stale_entries_are_swept(self):
        self.launch()
        self.handle(event(hookio.TURN_DONE, transcript=self.transcript("")),
                    now=NOW + watch.LIFETIME + 1)
        self.assertEqual(self.registry(), {})

    def test_log_follows_the_registry_dir(self):
        # Журнал стенда лежит в своём каталоге: дописывать машинный файл, по
        # которому разбирают живые жалобы, самопроверка не вправе.
        self.launch()
        with open(os.path.join(self.dir, "agents.log"), encoding="utf-8") as f:
            line = f.read()
        self.assertIn("событие запуск", line)
        self.assertIn(AID, line)
        self.assertEqual(watch.log_path({}), watch.LOG)

    def test_busy_lock_does_not_break_the_turn(self):
        # Замок держит соседний ход той же сессии: сторож пропускает правку и
        # уходит нулём, а не роняет чужую работу из-за своего файла.
        self.launch()
        path = watch.registry_path(SID, self.env)
        held = watch.take_lock(path)
        self.assertIsNotNone(held)
        try:
            said = self.handle(event(hookio.SUBAGENT_DONE, agent_id=AID, message="готово"))
            self.assertIsNone(said)
            self.assertEqual(self.registry()[AID]["state"], watch.RUNNING)
        finally:
            watch.drop_lock(held)
        self.finish()
        self.assertEqual(self.registry()[AID]["state"], watch.DONE)

    def test_parallel_launches_both_land(self):
        # Диспетчер поднимает исполнителей пачкой, и два хода инструмента правят
        # один файл: без замка запись про один запуск затирала бы соседнюю.
        import threading
        done = []

        def run(n):
            watch.handle(event(hookio.AGENT_LAUNCHED, agent_id="agent%d" % n,
                               description="работа %d" % n), self.env, NOW, time.sleep, _Sink())
            done.append(n)

        threads = [threading.Thread(target=run, args=(n,)) for n in range(6)]
        for t in threads:
            t.start()
        for t in threads:
            t.join()
        self.assertEqual(sorted(done), list(range(6)))
        self.assertEqual(sorted(self.registry()), ["agent%d" % n for n in range(6)])

    def test_switch_off_stops_the_watchdog(self):
        env = dict(self.env)
        env[watch.OFF_ENV] = "1"
        code = watch.run_hook("claude-code", env)
        self.assertEqual(code, 0)
        self.assertEqual(self.registry(), {})

    # Прогон командой из settings.json

    def test_hook_prints_the_decision_and_exits_zero(self):
        # Единственный заход, где время берётся с часов: сторож в подпроцессе
        # считает now сам, и запись, заведённая застывшей датой, вымелась бы у
        # него по LIFETIME на следующий день после написания теста.
        path = self.transcript("")
        live = time.time()
        self.launch(now=live)
        self.finish(now=live)
        turn = sample("turn-done")
        turn["session_id"] = SID
        turn["transcript_path"] = path
        env = dict(os.environ)
        env[watch.DIR_ENV] = self.dir
        env["DEVKIT_AGENT_WATCH_GRACE"] = "0"
        run = subprocess.run([sys.executable, HOOK, "--hook", "claude-code"],
                             input=json.dumps(turn), capture_output=True, text=True, env=env)
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual(json.loads(run.stdout)["decision"], "block")

    def test_hook_counts_a_background_command(self):
        # Ход Bash с фоновым ответом, снятый живьём: сторож стоит на нём тем же
        # матчером, что и на делегировании, и команда обязана попасть в реестр.
        launch = sample("tool-done-bash-background")
        launch["session_id"] = SID
        env = dict(os.environ)
        env[watch.DIR_ENV] = self.dir
        run = subprocess.run([sys.executable, HOOK, "--hook", "claude-code"],
                             input=json.dumps(launch), capture_output=True, text=True, env=env)
        self.assertEqual(run.returncode, 0, run.stderr)
        entry = self.registry()["bpmzinhpl"]
        self.assertEqual(entry["job"], "shell")
        self.assertIn("sleep 8", entry["command"])
        self.assertIn("разряд shell", self.journal())

    def test_unknown_protocol_is_a_refusal(self):
        run = subprocess.run([sys.executable, HOOK, "--hook", "нетакого"],
                             input="{}", capture_output=True, text=True)
        self.assertEqual(run.returncode, 2)
        self.assertIn("нетакого", run.stderr)

    def test_junk_on_stdin_does_not_break_the_session(self):
        run = subprocess.run([sys.executable, HOOK, "--hook", "claude-code"],
                             input="не json", capture_output=True, text=True)
        self.assertEqual(run.returncode, 0)
        self.assertEqual(run.stdout, "")


class _Sink(object):
    """Куда сторож печатает решение: канал сдачи ждёт файлоподобный объект."""

    def __init__(self):
        self.text = ""

    def write(self, text):
        self.text += text

    def value(self):
        return json.loads(self.text) if self.text.strip() else None


if __name__ == "__main__":
    unittest.main()


class Stages(unittest.TestCase):
    """Этап задачи по спавну субагента (DK-911): временный репозиторий с
    деревом задачи, временный дом под ~/.devkit/runs, ни одной команды
    диспетчера."""

    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(lambda: subprocess.run(["rm", "-rf", self.tmp]))
        self.home = os.path.join(self.tmp, "home")
        self.root = os.path.join(self.tmp, "proj")
        subprocess.run(["git", "init", "-q", "-b", "main", self.root], check=True)
        subprocess.run(["git", "-C", self.root, "-c", "user.email=t@t", "-c", "user.name=t",
                        "commit", "-q", "--allow-empty", "-m", "seed"], check=True)
        self.tree = os.path.join(self.tmp, "proj-dk-911")
        subprocess.run(["git", "-C", self.root, "worktree", "add", "-q", self.tree, "-b", "dk-911"],
                       check=True)
        self.env = {watch.DIR_ENV: os.path.join(self.tmp, "agents"), "HOME": self.home}
        self.sleeper = Sleeper()

    def handle(self, ev, now=NOW):
        watch.handle(ev, self.env, now, self.sleeper, io.StringIO())

    def stages(self, task="DK-911"):
        return stagerun.load(stagerun.path(self.home, os.path.realpath(self.root), task))["stages"]

    def spawn(self, agent_type, description, agent_id=AID, cwd=None, model="opus", now=NOW):
        self.handle(event(hookio.AGENT_LAUNCHED, agent_id=agent_id, agent_type=agent_type,
                          description=description, model=model, cwd=cwd or self.root), now=now)

    def test_review_spawn_opens_review_with_model_and_work(self):
        self.spawn("review-high", "Ревью DK-911")
        stages = self.stages()
        self.assertEqual([s["kind"] for s in stages], [stagerun.REVIEW])
        self.assertEqual(stages[0]["note"],
                         "субагент opus/high по определению review-high, работа " + AID)
        self.assertEqual(stages[0]["work"], AID)
        self.assertEqual(stages[0]["session"], SID)
        self.assertEqual(stages[0]["end"], "")

    def test_proofread_spawn_opens_proof(self):
        self.spawn("proofread", "Вычитка файла задачи DK-911")
        self.assertEqual([s["kind"] for s in self.stages()], [stagerun.PROOF])

    def test_exec_after_review_is_rework(self):
        self.spawn("exec-high", "Исполнитель DK-911", agent_id="e1")
        self.spawn("review-high", "Ревью DK-911", agent_id="r1")
        self.spawn("exec-high", "Замечания ревью DK-911", agent_id="e2")
        self.assertEqual([s["kind"] for s in self.stages()],
                         [stagerun.DEV, stagerun.REVIEW, stagerun.REWORK])

    def test_helper_agents_open_nothing(self):
        self.spawn("Explore", "Найти вызовы DK-911")
        self.spawn("general-purpose", "Разбор DK-911")
        self.assertFalse(os.path.exists(stagerun.path(self.home, os.path.realpath(self.root), "DK-911")))

    def test_task_from_the_tree_name_when_description_is_mute(self):
        self.spawn("review-high", "Ревью ветки", cwd=self.tree)
        stages = self.stages()
        self.assertEqual(len(stages), 1, "запись не легла по имени дерева либо легла в чужой корень")

    def test_task_from_the_order_env(self):
        self.env["DEVKIT_TASK"] = "DK-911"
        self.spawn("exec-medium", "Правка по замечаниям")
        self.assertEqual([s["kind"] for s in self.stages()], [stagerun.DEV])

    def test_without_a_task_nothing_is_written_and_the_log_says_why(self):
        self.spawn("review-high", "Ревью ветки")
        self.assertFalse(os.listdir(stagerun.runs_dir(self.home)) if os.path.isdir(stagerun.runs_dir(self.home)) else [])
        with open(watch.log_path(self.env), encoding="utf-8") as f:
            self.assertIn("задача не названа", f.read())

    def test_concurrent_duplicate_background_launch_keeps_one_handoff_round(self):
        docs = os.path.join(self.root, "docs")
        os.mkdir(docs)
        with open(os.path.join(docs, "TASKS.md"), "w", encoding="utf-8") as stream:
            stream.write("## In progress\n| DK-911 | работа |\n")
        first_at_write, release_first, first_done = Event(), Event(), Event()
        original = stagerun.put
        launch = event(hookio.AGENT_LAUNCHED, agent_id=AID, agent_type="exec-high",
                       description="Правка DK-911", model="opus", cwd=self.tree)

        def write_stage(*args, **kwargs):
            if first_at_write.is_set():
                result = original(*args, **kwargs)
                release_first.set()
                return result
            first_at_write.set()
            self.assertTrue(release_first.wait(10), "второй запуск не дошёл до записи или замка")
            return original(*args, **kwargs)

        def first_launch():
            try:
                self.handle(launch)
            finally:
                first_done.set()

        def wait_for_registry(_pause):
            release_first.set()
            self.assertTrue(first_done.wait(10), "первый запуск не освободил реестр")

        with patch.object(stagerun, "put", side_effect=write_stage), ThreadPoolExecutor(2) as pool:
            first = pool.submit(first_launch)
            self.assertTrue(first_at_write.wait(10), "первый запуск не дошёл до записи этапа")
            second = pool.submit(watch.handle, launch, self.env, NOW + 1, wait_for_registry, io.StringIO())
            first.result()
            second.result()

        self.handle(event(hookio.SUBAGENT_DONE, agent_id=AID, message="Правка готова"), now=NOW + 2)
        stages = self.stages()
        self.assertEqual([stage["work"] for stage in stages], [AID])
        self.assertTrue(stages[0]["end"])
        transfer = watch.taskstate.read(self.home, self.root, "DK-911")["handoff"]
        self.assertEqual(transfer["work"], AID)
        self.assertEqual(transfer["round"], 1)
        self.assertEqual(transfer["returned"], {})

    def test_slow_stage_keeps_other_launch_and_completion_events(self):
        docs = os.path.join(self.root, "docs")
        os.mkdir(docs)
        with open(os.path.join(docs, "TASKS.md"), "w", encoding="utf-8") as stream:
            stream.write("## In progress\n| DK-911 | A |\n| DK-912 | B |\n| DK-913 | C |\n")
        self.spawn("exec-high", "Правка DK-912", agent_id="work-b")
        started, release_first = Event(), Event()
        original = stagerun.put

        def write_stage(home, root, task, *args, **kwargs):
            if task == "DK-911":
                started.set()
                self.assertTrue(release_first.wait(10), "первая задача не получила сигнал")
            return original(home, root, task, *args, **kwargs)

        with patch.object(stagerun, "put", side_effect=write_stage), ThreadPoolExecutor(1) as pool:
            first = pool.submit(self.spawn, "exec-high", "Правка DK-911", "work-a")
            try:
                self.assertTrue(started.wait(10), "первая задача не дошла до записи этапа")
                self.handle(event(hookio.SUBAGENT_DONE, agent_id="work-b", message="Готово"), now=NOW + 1)
                self.spawn("exec-high", "Правка DK-913", agent_id="work-c", now=NOW + 2)
                self.assertTrue(self.stages("DK-912")[0]["end"])
                self.assertEqual([stage["work"] for stage in self.stages("DK-913")], ["work-c"])
                state = watch.taskstate.read(self.home, self.root, "DK-912")
                self.assertEqual(state["handoff"]["returned"], {})
            finally:
                release_first.set()
            first.result()

    def test_completion_arriving_during_background_stage_is_applied_after_write(self):
        docs = os.path.join(self.root, "docs")
        os.mkdir(docs)
        with open(os.path.join(docs, "TASKS.md"), "w", encoding="utf-8") as stream:
            stream.write("## In progress\n| DK-911 | работа |\n")
        stage_started, release_stage = Event(), Event()
        original = stagerun.put

        def write_stage(*args, **kwargs):
            stage_started.set()
            self.assertTrue(release_stage.wait(10), "конец работы не был доставлен")
            return original(*args, **kwargs)

        with patch.object(stagerun, "put", side_effect=write_stage), ThreadPoolExecutor(1) as pool:
            launch = pool.submit(self.spawn, "exec-high", "Правка DK-911")
            try:
                self.assertTrue(stage_started.wait(10), "запуск не дошёл до записи этапа")
                self.handle(event(hookio.SUBAGENT_DONE, agent_id=AID, message="Готово"), now=NOW + 1)
            finally:
                release_stage.set()
            launch.result()

        self.assertTrue(self.stages()[0]["end"])
        state = watch.taskstate.read(self.home, self.root, "DK-911")
        self.assertEqual(state["handoff"]["returned"], {})
        entry = watch.load_registry(watch.registry_path(SID, self.env))[AID]
        self.assertEqual(entry["state"], watch.DONE)

    def test_early_completion_survives_stage_lock_and_registry_attachment_refusal(self):
        docs = os.path.join(self.root, "docs")
        os.mkdir(docs)
        with open(os.path.join(docs, "TASKS.md"), "w", encoding="utf-8") as stream:
            stream.write("## In progress\n| DK-911 | A |\n| DK-912 | B |\n")
        registry = watch.registry_path(SID, self.env)
        waited, release = Event(), Event()
        root = stagerun.main_root(hookio.tree_root(self.root) or self.root)
        stage_file = os.path.basename(stagerun.path(self.home, root, "DK-911"))
        stage_lock = watch.take_lock(os.path.join(os.path.dirname(registry), stage_file))
        self.assertIsNotNone(stage_lock)

        def wait_for_stage(_pause):
            waited.set()
            self.assertTrue(release.wait(10), "замок этапа не освобождён")

        launched = event(hookio.AGENT_LAUNCHED, agent_id="work-a", agent_type="exec-high",
                         description="Правка DK-911", model="opus", cwd=self.root)
        with ThreadPoolExecutor(1) as pool:
            job = pool.submit(watch.handle, launched, self.env, NOW, wait_for_stage)
            try:
                self.assertTrue(waited.wait(10), "первая запись не дошла до замка этапа")
                self.handle(event(hookio.SUBAGENT_DONE, agent_id="work-a", message="Готово"), now=NOW + 1)
            finally:
                watch.drop_lock(stage_lock)
                release.set()
            job.result()

        wrote, attach = Event(), Event()
        original = watch.stage_write

        def write_stage(*args):
            mark = original(*args)
            wrote.set()
            self.assertTrue(attach.wait(10), "не получен сигнал привязки этапа")
            return mark

        with patch.object(watch, "stage_write", side_effect=write_stage), ThreadPoolExecutor(1) as pool:
            job = pool.submit(self.spawn, "exec-high", "Правка DK-912", "work-b")
            self.assertTrue(wrote.wait(10), "вторая запись не дошла до привязки")
            registry_lock = watch.take_lock(registry)
            try:
                attach.set()
                job.result()
            finally:
                watch.drop_lock(registry_lock)
        self.handle(event(hookio.SUBAGENT_DONE, agent_id="work-b", message="Готово"), now=NOW + 1)

        agents = watch.load_registry(registry)
        for task, work in (("DK-911", "work-a"), ("DK-912", "work-b")):
            with self.subTest(task=task):
                stages = self.stages(task)
                self.assertEqual([stage["work"] for stage in stages], [work])
                self.assertTrue(stages[0]["end"])
                self.assertEqual(watch.taskstate.read(self.home, self.root, task)["handoff"]["returned"], {})
                self.assertNotIn("stage_pending", agents[work])

    def test_stage_close_reports_busy_handoff_without_changing_records(self):
        task = "DK-911"
        root = os.path.realpath(self.root)
        self.assertTrue(watch.taskstate.register_handoff(self.home, root, task, AID, stagerun.DEV, 1, "claude-code"))
        stage_path = stagerun.put(self.home, root, task, stagerun.DEV, "Правка", SID, NOW, work=AID)
        entry = {
            "stage": {"root": root, "task": task, "kind": stagerun.DEV, "started": NOW, "handoff": True},
            "done": NOW + 1,
            "message": "Готово",
            "stage_done_transcript": "",
        }
        stage_before = stagerun.load(stage_path)
        state_before = watch.taskstate.read(self.home, root, task)
        with watch.taskstate.locked(self.home, root, task):
            self.assertIs(watch.stage_close(entry, SID, AID, self.env), False)
            self.assertEqual(stagerun.load(stage_path), stage_before)
            self.assertEqual(watch.taskstate.read(self.home, root, task), state_before)

        self.assertIs(watch.stage_close(entry, SID, AID, self.env), True)
        self.assertEqual(watch.taskstate.read(self.home, root, task),
                         {**state_before, "handoff": {**state_before["handoff"], "returned": {}}})
        stages = stagerun.load(stage_path)["stages"]
        self.assertEqual(len(stages), 1)
        self.assertEqual(stages[0]["work"], AID)
        self.assertEqual(stages[0]["end"], stagerun.stamp(NOW + 1))

    def test_failed_handoff_return_is_retried_without_a_dispatcher_turn(self):
        docs = os.path.join(self.root, "docs")
        os.mkdir(docs)
        with open(os.path.join(docs, "TASKS.md"), "w", encoding="utf-8") as stream:
            stream.write("## In progress\n| DK-911 | работа |\n")
        self.spawn("exec-high", "Правка DK-911", cwd=self.tree)
        done = event(hookio.SUBAGENT_DONE, agent_id=AID, message="Готово")
        with patch.object(watch.taskstate, "return_handoff", side_effect=OSError("сбой записи")):
            self.handle(done, now=NOW + 1)
        registry = watch.registry_path(SID, self.env)
        self.assertIn("stage_done_transcript", watch.load_registry(registry)[AID])
        self.assertFalse(self.stages()[0]["end"])
        machine = importlib.import_module("watch")
        with (patch.dict(os.environ, self.env),
              patch.object(machine, "quota_snap", return_value=("", "")),
              patch.object(machine, "signal_app_task_tick"),
              patch.object(machine, "resume_failed", return_value=[]),
              patch.object(machine, "run_roots", return_value=[])):
            for now in (NOW + 10, NOW + 11):
                machine.run(now=datetime.fromtimestamp(now), home=self.home, out=io.StringIO())
        self.assertEqual(len(self.stages()), 1)
        self.assertTrue(self.stages()[0]["end"])
        self.assertEqual(watch.taskstate.read(self.home, self.root, "DK-911")["handoff"]["returned"], {})
        self.assertNotIn("stage_done_transcript", watch.load_registry(registry)[AID])

    def test_resumed_work_keeps_stage_when_first_return_failed(self):
        docs = os.path.join(self.root, "docs")
        os.mkdir(docs)
        with open(os.path.join(docs, "TASKS.md"), "w", encoding="utf-8") as stream:
            stream.write("## In progress\n| DK-911 | работа |\n")
        self.spawn("exec-high", "Правка DK-911", cwd=self.tree)
        first = event(hookio.SUBAGENT_DONE, agent_id=AID, message="Ходов было много, ходов 3")
        with patch.object(watch.taskstate, "return_handoff", side_effect=OSError("сбой записи")):
            self.handle(first, now=NOW + 1)
        self.handle(event(hookio.MESSAGE_SENT, agent_id=AID, description="Доработай"), now=NOW + 2)
        with patch.dict(os.environ, self.env):
            watch.recover_tick(self.home, NOW + 3)
        self.assertFalse(self.stages()[0]["end"])
        self.assertNotIn("returned", watch.taskstate.read(self.home, self.root, "DK-911")["handoff"])
        last = event(hookio.SUBAGENT_DONE, agent_id=AID, message="Готово, ходов 5")
        self.handle(last, now=NOW + 4)
        stages = self.stages()
        self.assertEqual(len(stages), 1)
        self.assertEqual(stages[0]["end"], stagerun.stamp(NOW + 4))
        self.assertTrue(stages[0]["note"].endswith("ходов 5, минут 0"), stages[0])
        self.assertEqual(watch.taskstate.read(self.home, self.root, "DK-911")["handoff"]["returned"], {})

    def test_background_handoff_keeps_first_return_after_duplicate(self):
        docs = os.path.join(self.root, "docs")
        os.mkdir(docs)
        with open(os.path.join(docs, "TASKS.md"), "w", encoding="utf-8") as stream:
            stream.write("## In progress\n| DK-911 | работа |\n")
        self.spawn("exec-high", "Правка DK-911", cwd=self.tree)
        state = watch.taskstate.read(self.home, self.root, "DK-911")
        self.assertEqual(state["handoff"]["work"], AID)
        self.assertEqual(state["handoff"]["round"], 1)
        self.assertNotIn("returned", state["handoff"])
        done = event(hookio.SUBAGENT_DONE, agent_id=AID, message="Правка готова")
        self.handle(done, now=NOW + 40)
        result = watch.taskstate.read(self.home, self.root, "DK-911")["handoff"]
        self.assertEqual(result["returned"], {})
        first_closed_stage = self.stages()
        self.spawn("exec-high", "Правка DK-911", cwd=self.tree, now=NOW + 45)
        self.handle(done, now=NOW + 50)
        self.assertEqual(watch.taskstate.read(self.home, self.root, "DK-911")["handoff"], result)
        self.assertEqual(self.stages(), first_closed_stage)

    def test_subagent_stop_closes_the_stage_with_work_note(self):
        self.spawn("review-high", "Ревью DK-911")
        self.handle(event(hookio.SUBAGENT_DONE, agent_id=AID, message="Итог: ходов 21, замечаний два"),
                    now=NOW + 540)
        stages = self.stages()
        self.assertNotEqual(stages[0]["end"], "")
        self.assertTrue(stages[0]["note"].endswith(", ходов 21, минут 9"), stages[0]["note"])
        self.assertIsNone(stagerun.live(self.home, os.path.realpath(self.root), "DK-911"))

    def test_synchronous_subagent_lands_closed_with_its_span(self):
        self.handle(event(hookio.AGENT_RETURNED, agent_id="s1", agent_type="review-medium",
                          description="Ревью DK-911", model="claude-sonnet-4-5-20250929",
                          duration=1200.0, report="ходов 8, замечаний нет", cwd=self.root),
                    now=NOW)
        stages = self.stages()
        self.assertEqual(len(stages), 1)
        s = stages[0]
        self.assertEqual(s["kind"], stagerun.REVIEW)
        self.assertEqual(s["start"], stagerun.stamp(NOW - 1200))
        self.assertEqual(s["end"], stagerun.stamp(NOW))
        self.assertIn("субагент sonnet/medium по определению review-medium, работа s1, ходов 8, минут 20", s["note"])
        # Синхронный субагент в реестр сторожа по-прежнему не попадает.
        self.assertEqual(watch.load_registry(watch.registry_path(SID, self.env)), {})

    def test_sync_proofread_inside_live_exec_keeps_exec_live(self):
        # DK-911, замечание ревью: закрытая вычитка поверх живой разработки
        # её не гасит, а конец исполнителя закрывает свой этап под ней.
        self.spawn("exec-high", "Правка DK-911", agent_id="d1")
        self.handle(event(hookio.AGENT_RETURNED, agent_id="p1", agent_type="proofread",
                          description="Вычитка DK-911", model="sonnet", duration=300.0,
                          report="1 файл", cwd=self.root), now=NOW + 900)
        root = os.path.realpath(self.root)
        self.assertEqual(stagerun.live(self.home, root, "DK-911")["kind"], stagerun.DEV)
        self.handle(event(hookio.SUBAGENT_DONE, agent_id="d1", message="готово, ходов 30"), now=NOW + 3600)
        self.assertIsNone(stagerun.live(self.home, root, "DK-911"))
        stages = self.stages()
        self.assertEqual([s["kind"] for s in stages], [stagerun.DEV, stagerun.PROOF])
        self.assertTrue(stages[0]["note"].endswith("ходов 30, минут 60"), stages[0]["note"])

    def test_unwritable_home_does_not_break_the_hook(self):
        # DK-911, замечание ревью: провал записи этапа уходит строкой в
        # журнал, а спавн ложится в реестр как обычно.
        os.makedirs(self.home)
        with open(os.path.join(self.home, ".devkit"), "w") as f:
            f.write("не каталог\n")
        self.spawn("review-high", "Ревью DK-911")
        self.assertIn(AID, watch.load_registry(watch.registry_path(SID, self.env)))
        with open(watch.log_path(self.env), encoding="utf-8") as f:
            self.assertIn("DK-911 не записан", f.read())

    def transcript(self, name, model):
        path = os.path.join(self.tmp, name)
        with open(path, "w", encoding="utf-8") as f:
            f.write(json.dumps({"type": "user", "message": {"role": "user", "content": "model: haiku"}}) + "\n")
            f.write(json.dumps({"type": "assistant", "message": {"model": model, "role": "assistant",
                                                                  "content": []}}) + "\n")
            f.write(json.dumps({"type": "progress", "data": {"model": "sonnet"}}) + "\n")
        return path

    def test_model_is_not_inherited_from_the_parent(self):
        # DK-911, второй круг ревью: субагент без параметра model идёт на
        # модели субагента харнеса, а не родителя, и модель сессии в запись не
        # берётся. Запись остаётся без исполнителя до конца субагента.
        parent = self.transcript("session.jsonl", "claude-opus-4-1-20250805")
        self.handle(event(hookio.AGENT_LAUNCHED, agent_id=AID, agent_type="exec-high",
                          description="Правка DK-911", model="", transcript=parent, cwd=self.root))
        self.assertIn("субагент по определению exec-high", self.stages()[0]["note"])
        self.assertNotIn("opus", self.stages()[0]["note"])
        with open(watch.log_path(self.env), encoding="utf-8") as f:
            self.assertIn("модель не названа", f.read())

    def test_subagent_stop_names_the_model_from_its_own_transcript(self):
        # DK-911, второй круг ревью: спавн без model, модель субагента другая,
        # чем у родителя, и конец этапа берёт её из транскрипта субагента.
        parent = self.transcript("session.jsonl", "claude-opus-4-1-20250805")
        own = self.transcript("agent.jsonl", "claude-haiku-4-5-20251001")
        self.handle(event(hookio.AGENT_LAUNCHED, agent_id=AID, agent_type="exec-high",
                          description="Правка DK-911", model="", transcript=parent, cwd=self.root))
        self.handle(event(hookio.SUBAGENT_DONE, agent_id=AID, message="готово, ходов 4", transcript=parent,
                          agent_transcript=own), now=NOW + 120)
        note = self.stages()[0]["note"]
        self.assertTrue(note.startswith("субагент haiku/high по определению exec-high, работа " + AID), note)
        self.assertTrue(note.endswith("ходов 4, минут 2"), note)
        self.assertNotIn("opus", note)

    def test_subagent_stop_keeps_a_named_model(self):
        own = self.transcript("agent.jsonl", "claude-haiku-4-5-20251001")
        self.spawn("review-high", "Ревью DK-911", model="sonnet")
        self.handle(event(hookio.SUBAGENT_DONE, agent_id=AID, message="ходов 2", agent_transcript=own),
                    now=NOW + 60)
        self.assertTrue(self.stages()[0]["note"].startswith("субагент sonnet/high по определению review-high"))

    def test_subagent_stop_sample_carries_its_own_transcript(self):
        got = hookio.claude_code_agent(sample("subagent-done"))
        self.assertTrue(got.agent_transcript.endswith("/subagents/agent-a7131ebeaabc745f2.jsonl"), got.agent_transcript)
        self.assertNotEqual(got.agent_transcript, got.transcript)

    def test_sync_sample_is_parsed_as_returned(self):
        ev = dict(sample("tool-done-agent-launch"))
        ev["tool_response"] = {"status": "completed", "agentId": "s9",
                               "content": [{"type": "text", "text": "ходов 3"}]}
        ev["duration_ms"] = 90000
        got = hookio.claude_code_agent(ev)
        self.assertEqual((got.kind, got.agent_id, got.duration, got.report),
                         (hookio.AGENT_RETURNED, "s9", 90.0, "ходов 3"))
        self.assertEqual(got.model, "")
        launched = hookio.claude_code_agent(sample("tool-done-agent-launch"))
        self.assertEqual(launched.model, "claude-haiku-4-5-20251001")

    def test_hook_writes_the_stage_from_stdin(self):
        # Живой образец запуска: описание работы без ID, задача из заказа.
        env = dict(os.environ, HOME=self.home, DEVKIT_TASK="DK-519")
        env[watch.DIR_ENV] = self.env[watch.DIR_ENV]
        ev = dict(sample("tool-done-agent-launch"))
        ev["cwd"] = self.root
        ev["tool_input"] = dict(ev["tool_input"], subagent_type="exec-low", model="haiku")
        r = subprocess.run([sys.executable, HOOK, "--hook"], input=json.dumps(ev),
                           capture_output=True, text=True, env=env)
        self.assertEqual((r.returncode, r.stderr), (0, ""))
        stages = self.stages("DK-519")
        self.assertEqual([s["kind"] for s in stages], [stagerun.DEV])
        self.assertIn("субагент haiku/low по определению exec-low", stages[0]["note"])

    # DK-1081: исполнителя на строке в Check подняли прогнать сценарий после
    # выката, и это проверка, а не разработка.
    def board(self, section):
        docs = os.path.join(self.root, "docs")
        os.makedirs(docs, exist_ok=True)
        with open(os.path.join(docs, "TASKS.md"), "w", encoding="utf-8") as f:
            f.write("# Доска\n\n## %s\n\n| DK-911 | строка | bug | P1 | 66 | S | ссылка |\n" % section)

    def test_exec_on_a_check_row_opens_verify(self):
        self.board("Check (готово, ждёт проверки пользователем)")
        self.spawn("exec-medium", "Проверка DK-911")
        stages = self.stages()
        self.assertEqual([s["kind"] for s in stages], [stagerun.VERIFY])
        self.assertEqual(stages[0]["note"],
                         "субагент opus/medium по определению exec-medium, работа " + AID)
        self.assertEqual(stages[0]["work"], AID)

    def test_exec_on_an_in_progress_row_stays_development(self):
        self.board("In progress")
        self.spawn("exec-medium", "Исполнитель DK-911")
        self.assertEqual([s["kind"] for s in self.stages()], [stagerun.DEV])

    def test_reviewer_on_a_check_row_stays_review(self):
        self.board("Check (готово, ждёт проверки пользователем)")
        self.spawn("review-high", "Ревью DK-911")
        self.assertEqual([s["kind"] for s in self.stages()], [stagerun.REVIEW])
