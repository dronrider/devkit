"""Тесты живого круга selfcheck (DK-158).

Круг гоняется по подставному PATH с настоящими бинарями, собранными из копии
devkit: заглушки доску и ветку не двигают, а проверяется связка в движении.
Как и у FreshConnectTest, это тяжёлый класс сюиты, бинари собираются один раз
на класс.
"""
import unittest
from pathlib import Path

import selfcheck
import testenv
from testenv import SandboxCase, go_cache_env, run, write

TOOLS = ("taskctl", "shipctl", "agentctl", "regcheck")


class FixtureVerifierTest(unittest.TestCase):
    def test_failed_scenario_keeps_verification_stage_unset(self):
        calls = []

        def failed(args, cwd=None, env=None):
            calls.append(args)
            return 1, "проверка не прошла"

        self.assertEqual(selfcheck.verify_fixture(failed, Path("."), "WT-002"),
                         (1, "проверка не прошла"))
        self.assertEqual(calls, [["python3", "-I", "src/wt_002_test.py"]])


class SelfcheckTest(SandboxCase):
    """Живой круг связки: временный проект, строка, вердикт, ветка, слияние."""

    @classmethod
    def setUpClass(cls):
        super().setUpClass()
        # Автор коммитов: new делает первый коммит, а в чистом CI git его
        # не угадывает.
        write(cls.box.home / ".gitconfig", "[user]\n\tname = t\n\temail = t@t\n")
        # Бинари утилит собираются из копии devkit и встают вперёд заглушек
        # стенда. Обёртка devkitctl уже лежит в dkbin (стенд кладёт её с путём
        # к devkitctl.py копии), круг берёт её оттуда, как машина после установки.
        cls.bin = cls.box.root / "circlebin"
        cls.bin.mkdir()
        for tool in TOOLS:
            env = go_cache_env()
            env["GOWORK"] = "off"
            rc, out = run(["go", "build", "-o", str(cls.bin / tool), "."],
                          cwd=str(cls.box.dk / "tools" / tool), env=env)
            assert rc == 0, "%s не собрался: %s" % (tool, out)
        cls.path = "%s:%s:%s:%s" % (cls.bin, cls.box.dkbin, cls.box.bin, cls.box.sys)

    def run_selfcheck(self, where, path=None, sabotage=None):
        import selfcheck
        lines = []

        def cmd_run(args, cwd=None, env=None):
            if sabotage:
                sabotage(args, cwd)
            return testenv.run(args, cwd=cwd, env=env, path=path or self.path,
                               home=self.box.home)

        rc = selfcheck.main(cmd_run=cmd_run, where=where, log=lines.append,
                            standards=self.box.dk)
        return rc, "\n".join(lines)

    def test_live_circle_passes_and_cleans_up(self):
        where = self.box.root / "circle"
        where.mkdir()
        proj, origin = where / "proj", where / "origin.git"
        source = selfcheck.fixture_work(selfcheck.TASK)[0]
        observed = []

        def watch_release(args, cwd):
            if args == ["shipctl", "-C", str(proj), "push"]:
                self.assertFalse((proj / selfcheck.DEPLOY_MARKER).exists())
                self.assertTrue((proj / source).is_file())
                cmd = ["git", "-C", str(origin), "cat-file", "-e", "HEAD:" + source]
                rc, _ = run(cmd, home=self.box.home, path=self.path)
                self.assertNotEqual(rc, 0, "слияние опередило публикацию")
                observed.append("push")
            if args == ["shipctl", "-C", str(proj), "deploy", selfcheck.TASK]:
                self.assertFalse((proj / selfcheck.DEPLOY_MARKER).exists())
                cmd = ["git", "-C", str(origin), "cat-file", "-e", "HEAD:" + source]
                rc, out = run(cmd, home=self.box.home, path=self.path)
                self.assertEqual(rc, 0, "выкат опередил публикацию: %s" % out)
                observed.append("deploy")
            if args[:4] == ["taskctl", "-C", str(proj), "close"]:
                self.assertTrue((proj / selfcheck.DEPLOY_MARKER).is_file())
                cmd = ["git", "-C", str(origin), "cat-file", "-e", "deployed:" + source]
                rc, out = run(cmd, home=self.box.home, path=self.path)
                self.assertEqual(rc, 0, "выкат не опубликовал код и тег: %s" % out)
                observed.append("close")

        rc, out = self.run_selfcheck(where, sabotage=watch_release)
        self.assertEqual(rc, 0, "живой круг не прошёл:\n%s" % out)
        self.assertEqual(observed, ["push", "deploy", "close"])
        # Доктор в стендовом окружении всегда называет находки раскладки
        # (rc=1), и круг их провалом не считает: проверяется, что шаг был и
        # находки перечислены в конце, а не строка «доктор: ок», которая на
        # реальной машине после установки одна и есть.
        self.assertIn("доктор:", out, "шаг доктора не назван в отчёте")
        for step in ("подключение", "строка на доске", "вердикт pick",
                     "ветка задачи", "работа задачи", "сценарий задачи", "отчёт аудита ревью",
                     "обкатка сценария", "уровень ревью",
                     "локальное слияние", "публикация", "выкат", "проверка выката", "отметка smoke",
                     "разбор долга", "закрытие задачи"):
            self.assertIn("%s: ок" % step, out, "шаг «%s» не назван в отчёте" % step)
        self.assertIn("связка жива", out, "отчёт не назвал итог")
        # Уборка: место круга после него обязано быть таким же, как до. Слепок
        # в отчёте молчит об изменениях, а каталог проверяется напрямую: круг
        # не оставляет ни проекта, ни дерева задачи.
        self.assertNotIn("за кругом осталось", out,
                         "круг оставил за собой след: %s" % out)
        self.assertEqual(sorted(p.name for p in where.iterdir()), [],
                         "круг оставил за собой файлы: %s"
                         % [p.name for p in where.iterdir()])

    def test_missing_utility_fails_named_step(self):
        # taskctl нет в PATH: подключение и доктор прошли (обёртка devkitctl
        # и git на месте), а круг обязан упасть на шаге доски с выводом, не
        # молча и не «всё живо».
        where = self.box.root / "circle-notaskctl"
        where.mkdir()
        rc, out = self.run_selfcheck(where, path="%s:%s" % (self.box.dkbin, self.box.sys))
        self.assertEqual(rc, 1, "круг без taskctl прошёл:\n%s" % out)
        self.assertIn("строка на доске: не прошёл", out, "провал не назван шагом доски")
        self.assertIn("taskctl", out, "вывод провала не называет утилиту")
        self.assertNotIn("связка жива", out, "сломанная связка названа живой")

    def test_audit_refuses_an_extra_committed_file(self):
        where = self.box.root / "circle-extra-code"
        where.mkdir()

        def add_code(args, cwd):
            if args[:2] == ["git", "merge-base"] and Path(cwd).name == "proj-sc-001":
                write(Path(cwd) / "extra.py", "value = 7\n")
                write(Path(cwd) / "extra_test.py", "from extra import value\nassert value == 7\n")
                for command in (["git", "add", "extra.py", "extra_test.py"],
                                ["git", "commit", "-qm", "chore: SC-001 дополнительная правка"]):
                    rc, out = testenv.run(command, cwd=cwd, path=self.path, home=self.box.home)
                    self.assertEqual(rc, 0, out)

        rc, out = self.run_selfcheck(where, sabotage=add_code)
        self.assertEqual(rc, 1, out)
        self.assertIn("отчёт аудита ревью: не прошёл", out)
        self.assertIn("состав правки отличается от задачи стенда", out)
        self.assertIn("extra.py", out)

    def test_audit_refuses_an_unknown_rule(self):
        where = self.box.root / "circle-unknown-rule"
        where.mkdir()
        rules = self.box.dk / "RULES.style.md"
        original = rules.read_text(encoding="utf-8")
        rules.write_text(original + "\n- **STYLE-991.** В карточке SC-001 должна быть "
                         "строка «два проверенных выката».\n", encoding="utf-8")
        try:
            rc, out = self.run_selfcheck(where)
        finally:
            rules.write_text(original, encoding="utf-8")
        self.assertEqual(rc, 1, out)
        self.assertIn("отчёт аудита ревью: не прошёл", out)
        self.assertIn("неизвестное стенду правило: common-style:STYLE-991", out)

    def test_audit_refuses_an_incorrect_deploy_marker(self):
        where = self.box.root / "circle-wrong-marker"
        where.mkdir()

        def change_marker(args, cwd):
            if args[:2] == ["git", "merge-base"] and Path(cwd).name == "proj-sc-001":
                doc = Path(cwd) / "docs" / "tasks" / "SC-001.md"
                text = doc.read_text(encoding="utf-8")
                self.assertIn(".devkit/selfcheck-deployed", text)
                doc.write_text(text.replace(".devkit/selfcheck-deployed", ".devkit/second-marker"),
                               encoding="utf-8")
                rc, out = testenv.run(["git", "commit", "-qm", "docs(tasks): SC-001 другая метка",
                                       "--", str(doc)], cwd=cwd, path=self.path, home=self.box.home)
                self.assertEqual(rc, 0, out)

        rc, out = self.run_selfcheck(where, sabotage=change_marker)
        self.assertEqual(rc, 1, out)
        self.assertIn("отчёт аудита ревью: не прошёл", out)
        self.assertIn("STYLE-016: изменения в docs/tasks/SC-001.md", out)

    def test_broken_path_fails_first_step_with_output(self):
        # Ни одной утилиты devkit в PATH: круг падает на первом же шаге и
        # печатает вывод, а не молчит.
        where = self.box.root / "circle-broken"
        where.mkdir()
        rc, out = self.run_selfcheck(where, path=str(self.box.sys))
        self.assertEqual(rc, 1, "круг со сломанным PATH прошёл:\n%s" % out)
        self.assertIn("доктор: не прошёл", out, "провал не назван первым шагом")
        self.assertIn("devkitctl", out, "вывод провала пуст")

    def test_silent_deploy_fails_ship_step(self):
        # Команда выпуска возвращает успех, а подставной деплой не пишет
        # метку. Круг обязан назвать провал выката после успешного слияния.
        where = self.box.root / "circle-silent-deploy"
        where.mkdir()
        real_stub = selfcheck.deploy_stub

        def silent_stub(root):
            real_stub(root)
            dep = Path(root) / ".devkit" / "deploy.local"
            dep.write_text("deploy = python3 -c pass\ntest = %s\nautonomous = true\n"
                           % selfcheck.TEST_CMD, encoding="utf-8")

        selfcheck.deploy_stub = silent_stub
        try:
            rc, out = self.run_selfcheck(where)
        finally:
            selfcheck.deploy_stub = real_stub
        self.assertEqual(rc, 1, "тихий выкат прошёл круг живым:\n%s" % out)
        self.assertIn("локальное слияние: ок", out)
        self.assertIn("выкат: не прошёл", out, "провал выката не назван шагом")
        self.assertIn("выкат не оставил метку", out, "провал не назвал причину")
        self.assertNotIn("связка жива", out, "несработавший выкат назван живым")

    def test_board_step_commits_task_file(self):
        # Коммит шага доски обязан брать docs/TASKS.md вместе с файлом задачи:
        # оставленный untracked файл отказывалось затирать слияние, и круг падал
        # на локальном слиянии. Грязь спрашивается до слияния, на перехвате
        # вызова pick: строка и файл уже заведены, ветки ещё нет.
        where = self.box.root / "circle-untracked-file"
        where.mkdir()
        dirty = {}

        def watch_task_file(args, cwd):
            if args == ["agentctl", "-C", str(where / "proj"), "pick", selfcheck.TASK]:
                rc, out = testenv.run(
                    ["git", "-C", str(where / "proj"), "status", "--porcelain",
                     "--", "docs/tasks/%s.md" % selfcheck.TASK],
                    path=self.path, home=self.box.home)
                dirty["out"] = out.strip()

        rc, out = self.run_selfcheck(where, sabotage=watch_task_file)
        self.assertEqual(rc, 0, "живой круг не прошёл:\n%s" % out)
        self.assertIn("out", dirty, "назначение исполнителя не вызвано")
        self.assertEqual(dirty["out"], "",
                         "файл задачи не закоммичен шагом доски: %s"
                         % dirty["out"])

    def test_leftover_branch_reported(self):
        # Уборка судится веткам задачи в репозитории проекта, и смерть этой
        # проверки (вопрос не тому пути, пустой список на любом отказе) не
        # роняла бы ни один тест: саботаж оставляет лишнюю ветку и требует,
        # чтобы круг её назвал, а не молчал о чистоте.
        where = self.box.root / "circle-leftover-branch"
        where.mkdir()
        planted = {}

        def plant_extra_branch(args, cwd):
            # Ветка подкладывается один раз, на перехвате вызова слияния, до
            # его прогона: раньше репозитория проекта ещё нет, позже
            # круг снесёт проект.
            if args[:2] == ["shipctl", "-C"] and args[-1] == selfcheck.TASK \
                    and "merge" in args and "planted" not in planted:
                planted["planted"] = True
                testenv.run(["git", "-C", str(where / "proj"), "branch", "sc-002"],
                            path=self.path, home=self.box.home)

        rc, out = self.run_selfcheck(where, sabotage=plant_extra_branch)
        self.assertIn("за кругом осталась ветка задачи", out,
                      "лишняя ветка не названа в отчёте: %s" % out)


class RunDropsPipelineTail(unittest.TestCase):
    """run снимает хвост конвейера вызывающей сессии со стендовых команд."""

    def test_pipeline_tail_dropped(self):
        # Иностранный DEVKIT_TASK_RUN_ID из живой сессии ломал стендовому
        # task-run подтверждение запуска: запись восстановления не находилась,
        # и воронка снимала голову кодом 2 (DK-1694). Хвост снимается с
        # окружения команды целиком, стенд заводит собственные записи.
        import os
        import sys
        names = ("DEVKIT_CHAT_SESSION_ID", "DEVKIT_EFFORT", "DEVKIT_TASK", "DEVKIT_RUN_DEPTH",
                 "DEVKIT_TASK_LOCK_FROM",
                 "DEVKIT_TASK_HEAD_SESSION", "DEVKIT_TASK_HEAD_SESSION_ARGS",
                 "DEVKIT_TASK_RUN_ID", "DEVKIT_TASK_RUN_MODEL",
                 "DEVKIT_RECOVERY_ATTEMPT")
        for name in names:
            os.environ[name] = "foreign"
        try:
            rc, out = selfcheck.run(
                [sys.executable, "-c",
                 "import os; print(','.join(n for n in %r if n in os.environ))"
                 % (names,)])
        finally:
            for name in names:
                del os.environ[name]
        self.assertEqual(rc, 0)
        self.assertEqual(out, "", "хвост конвейера доехал до команды стенда")
        self.assertEqual(sorted(names), sorted(selfcheck.PIPE_ENV_DROP),
                         "список хвоста разъехался с константой стенда")


if __name__ == "__main__":
    unittest.main()
