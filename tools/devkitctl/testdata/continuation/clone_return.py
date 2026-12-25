"""DK-1852. Возврат задачи из локального клона в исходный чат."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import runpy
import shlex
import shutil
import subprocess
import sys
import tempfile
import uuid

HERE = Path(__file__).resolve().parent
FIXTURE = runpy.run_path(str(HERE.parent / "codex-continuation.py"))
SOURCE = HERE.parents[3]
TASK = FIXTURE["TASK"]
BRANCH = TASK.lower() + "-copy"
PLAN = Path(f"docs/tasks/{TASK}-plan.json")


def require(ok, detail):
    if not ok:
        raise AssertionError(detail)


def summary(d):
    return {k: d[k] for k in ("project_id", "plan_revision", "step_key", "state", "progress")}


class Case:
    def __init__(self, base, binaries):
        self.a, self.b = base / "A", base / "B"
        self.owner = str(uuid.uuid4())
        self.turn = str(uuid.uuid4())
        home = base / "home"
        for path in (home, self.a, base / "tmp"):
            path.mkdir()
        self.env = {
            "HOME": str(home), "TMPDIR": str(base / "tmp"), "DEVKIT_HOME": str(SOURCE),
            "CODEX_THREAD_ID": self.owner, "CODEX_HOME": str(home / ".codex"),
            "PATH": os.pathsep.join([str(binaries), "/usr/bin", "/bin", "/usr/local/bin"]),
            "GIT_CONFIG_NOSYSTEM": "1", "GIT_ALLOW_PROTOCOL": "file", "GIT_TERMINAL_PROMPT": "0",
            "GIT_CONFIG_COUNT": "3", "GIT_CONFIG_KEY_0": "core.hooksPath",
            "GIT_CONFIG_VALUE_0": "/dev/null", "GIT_CONFIG_KEY_1": "user.name",
            "GIT_CONFIG_VALUE_1": "Fixture", "GIT_CONFIG_KEY_2": "user.email",
            "GIT_CONFIG_VALUE_2": "fixture@example.invalid",
        }
        FIXTURE["seed"](self.a, home, self.env)
        template = self.a / ".devkit/plans/task.toml"
        template.write_text('name = "task"\ntitle = "IRC-195"\ntypes = ["task"]\n' + "".join(
            f'\n[{key}]\ntitle = "{key}"\nby = "сам"\ntrace = "{trace}"\nconfirm = "auto"\n'
            for key, trace in (("plan", "слово"), ("tests", "tests"), ("proofread", "слово"))))
        (self.a / "version.txt").write_text("base\n")
        self.git(self.a, "add", ".")
        self.git(self.a, "commit", "-qm", f"test: {TASK} подготовить две копии")
        self.git(self.a, "clone", "-q", "--no-local", str(self.a), str(self.b))
        self.git(self.b, "remote", "remove", "origin")
        (self.a / "version.txt").write_text("local only\n")
        require(self.hook("UserPromptSubmit") == {}, "unexpected initial dispatch")

    def command(self, cwd, *args, data=None, check=True):
        result = subprocess.run(args, cwd=cwd, env=self.env, input=data, capture_output=True,
                                text = True, timeout=30)
        if check and result.returncode:
            raise RuntimeError(f"{cwd} {args} exit={result.returncode} {result.stderr} {result.stdout}")
        return result

    def git(self, cwd, *args):
        return self.command(cwd, "git", "-C", str(cwd), *args).stdout.strip()

    def hook(self, event, root=None, session=None):
        root = root or self.a
        payload = {"hook_event_name": event, "cwd": str(root), "session_id": session or self.owner,
                   "turn_id": self.turn, "prompt": "Возьми " + TASK if event == "UserPromptSubmit" else ""}
        return json.loads(self.command(root, "agentctl", "codex", "hook", data=json.dumps(payload)).stdout)

    def decision(self, root):
        return json.loads(self.command(root, "agentctl", "plan", "next", TASK, "--json").stdout)

    def work(self, root):
        paths = self.git(root, "worktree", "list", "--porcelain")
        trees = [Path(row.removeprefix("worktree ")) for row in paths.splitlines() if row.startswith("worktree ")]
        matches = [p for p in trees if self.git(p, "branch", "--show-current").startswith(TASK.lower())]
        require(len(matches) == 1, paths)
        return matches[0]

    def take_local(self, root):
        self.command(root, "taskctl", "move", TASK, "in-progress", "-m", f"docs(tasks): {TASK} в работу")
        self.git(root, "worktree", "add", "-q", "-b", BRANCH, str(root.parent / "work-local"), "main")

    def binding(self):
        request = {"version": 1, "op": "status", "source": {
            "adapter": "codex", "mode": "standalone", "session_id": self.owner}}
        status = json.loads(self.command(self.a, "agentctl", "continuation", TASK, "--json",
                                         data = json.dumps(request)).stdout)
        claim = status["binding"]
        require(claim["run_id"] and claim["project_id"] == self.decision(self.a)["project_id"], status)
        return claim

    def start_contention(self, side, direct):
        root = self.a if side == "A" else self.b
        take = (self.a, "shipctl", "-C", str(self.b), "start", TASK, "--from", str(self.a))
        ordinary = ((root, "taskctl", "move", TASK, "in-progress",
                     "-m", f"docs(tasks): {TASK} старт в одной копии") if direct
                    else (root, "shipctl", "start", TASK))
        def start(args):
            return self.command(*args, check=False)

        with ThreadPoolExecutor(max_workers=2) as pool:
            linked, local = list(pool.map(start, (take, ordinary)))
        active = [r for r in (self.a, self.b) if (r / PLAN).exists()]
        require(len(active) == 1, ( linked, local, active))
        branches = [self.git(r, "branch", "--list", TASK.lower() + "*") for r in (self.a, self.b)]
        require(sum(bool(v) for v in branches) <= 1, branches)
        if linked.returncode == 0:
            require(active == [ self.b] and local.returncode != 0 and self.binding(), ( linked, local))
        else:
            require(active == [ root], ( linked, local))
            require(not (Path(self.env["HOME"]) / ".devkit/task-links").exists() or
                    not any((Path(self.env["HOME"]) / ".devkit/task-links").glob("*/*.json")),
                    "winning ordinary start was adopted")
        print("PASS contested start", side, "move" if direct else "shipctl", "one plan", flush=True)

    def race(self):
        rival = self.a.parent / "C"
        self.git(self.a, "clone", "-q", "--no-local", "--template=", str(self.a), str(rival))
        self.git(rival, "remote", "remove", "origin")
        def take(root):
            return self.command(self.a, "shipctl", "-C", str(root), "start",
                                TASK, "--from", str(self.a), check=False)

        with ThreadPoolExecutor(max_workers=2) as pool:
            outcomes = list(pool.map(take, (self.b, rival)))
        require(sum(p.returncode == 0 for p in outcomes) == 1, outcomes)
        if outcomes[0].returncode:
            self.b, rival = rival, self.b
        require(not (rival / PLAN).exists(), "losing clone took the task")
        print("PASS one owner after concurrent start", flush=True)

    def back_twice(self):
        args = ("shipctl", "handback", TASK, "--from", str(self.b))
        with ThreadPoolExecutor(max_workers=2) as pool:
            replies = list(pool.map(lambda _: self.command(self.a, *args), range(2)))
        require(all(p.returncode == 0 for p in replies), replies)

    def foreign(self):
        args = ("shipctl", "-C", str(self.b), "start", TASK, "--from", str(self.a))
        self.decline(self.a, "shipctl", "-C", str(self.b), "start", TASK,
                     "--from", str(self.a.parent / "missing"))
        self.take_local(self.b)
        self.command(self.b, "agentctl", "continuation", TASK, "--json",
                     data = json.dumps({"version": 1, "op": "bind", "source": {
                         "adapter": "opencode", "mode": "standalone", "session_id": "previous"}}))
        self.decline(self.a, * args)
        require(not (self.a / PLAN).exists(), "foreign plan imported")
        self.decline(self.a, "agentctl", "codex", "status", TASK)
        print("PASS independent project with same task and Git base rejected", flush=True)

    def two_stops(self):
        with ThreadPoolExecutor(max_workers=2) as pool:
            outputs = list(pool.map(self.hook, ["Stop", "Stop"]))
        return sorted(outputs, key=lambda reply: "decision" not in reply)

    def decline(self, root, *args):
        result = self.command(root, *args, check=False)
        require(result.returncode and (result.stderr or result.stdout), (args, result))

    def preflight(self):
        for adapter, mode in (("dashboard", "managed"), ("opencode", "standalone")):
            for root in (self.a, self.b):
                request = {"version": 1, "op": "bind", "source": {
                    "adapter": adapter, "mode": mode, "session_id": "independent"}}
                answer = json.loads(self.command(root, "agentctl", "continuation", TASK, "--json",
                                                  data = json.dumps(request)).stdout)
                require(answer["outcome"] == "ignored" and not answer.get("binding"), answer)
        self.decline(self.b, "agentctl", "codex", "bind", TASK)
        self.decline(self.a, "shipctl", "-C", str(self.b), "start", TASK, "--from", str(self.a.parent / "other"))
        print("PASS single owner for Codex, OpenCode, dashboard", flush=True)

    def cut_start(self):
        wrapper = self.a.parent / "break"
        wrapper.mkdir()
        real = Path(self.env["PATH"].split(os.pathsep)[0]) / "taskctl"
        cmd = wrapper / "taskctl"
        cmd.write_text("#!/bin/sh\n" + shlex.quote(str(real)) +
                       ' "$@" || exit $?\nfor arg in "$@" ; do [ "$arg" = move ] && exit 81 ; done\nexit 0\n')
        cmd.chmod(0o700)
        path = self.env["PATH"]
        self.env["PATH"] = str(wrapper) + os.pathsep + path
        self.decline(self.a, "shipctl", "-C", str(self.b), "start", TASK, "--from", str(self.a))
        self.env["PATH"] = path
        plan = (self.b / PLAN).read_bytes()
        self.decline(self.b, "agentctl", "plan", "next", TASK, "--json")
        self.command(self.a, "shipctl", "-C", str(self.b), "start", TASK, "--from", str(self.a))
        require((self.b / PLAN).read_bytes() == plan, "retry changed snapshot")
        print("PASS start recovered after board write", flush=True)

    def boundaries(self, owner):
        args = ("shipctl", "handback", TASK, "--from", str(self.b))
        data = (self.a / PLAN).read_bytes()
        (self.a / PLAN).write_bytes(data + b" ")
        self.decline(self.a, *args)
        self.decline(self.a, "agentctl", "plan", "next", TASK, "--json")
        (self.a / PLAN).write_bytes(data)
        version = self.work(self.a) / "version.txt"
        previous = version.read_bytes()
        version.write_bytes(previous + b"dirty")
        self.decline(self.a, *args)
        version.write_bytes(previous)
        other = self.env["CODEX_THREAD_ID"]
        self.env["CODEX_THREAD_ID"] = str(uuid.uuid4())
        self.hook("UserPromptSubmit", session=self.env["CODEX_THREAD_ID"])
        self.decline(self.a, *args)
        self.env["CODEX_THREAD_ID"] = other
        require(owner == self.binding(), "ownership changed on failed return")
        print("PASS independent plan, dirty tree, wrong chat rejected", flush=True)

    def stale_copy(self, before):
        after = self.decision(self.b)
        self.decline(self.b, "agentctl", "plan", "record", TASK, "proofread",
                     "--progress", before["progress"], "--outcome", "passed", "--note", "late")
        require(summary(after) == summary(self.decision(self.a)), "late result advanced plan")
        old = self.a.parent / "former-B"
        self.b.rename(old)
        self.git(self.a, "clone", "--no-local", "-q", str(self.a), str(self.b))
        self.decline(self.b, "agentctl", "plan", "next", TASK, "--json")
        self.decline(self.a, "shipctl", "handback", TASK, "--from", str(self.b))
        require(self.decision(self.a)["step_key"] == "proofread", "old owner")
        print("PASS retired writer and substituted clone rejected", flush=True)

    def complete(self, root):
        tree = self.work(root)
        (tree / "version.txt").write_text("candidate\n")
        (tree / "test_version.py").write_text(
            "import unittest\nfrom pathlib import Path\n\n"
            "class VersionTest(unittest.TestCase):\n"
            "    def test_candidate(self):\n"
            "        self.assertEqual(Path('version.txt').read_text(), 'candidate\\n')\n")
        self.git(tree, "add", "version.txt", "test_version.py")
        self.git(tree, "commit", "-qm", f"feat: {TASK} проверить версию")
        FIXTURE["record_fact"]("plan", "passed", self.env, root)
        require(self.decision(root)["step_key"] == "tests", self.decision(root))
        result = self.command(tree, "agentctl", "plan", "test", TASK, "tests",
                              "--", sys.executable, "-B", "-m", "unittest")
        require("Ran 1 test" in result.stdout + result.stderr, result)
        before = self.decision(root)
        require(before["step_key"] == "proofread" and before["state"] == "ready", before)
        return before

    def rpc(self, op, claim, kind=None, **extra):
        request = {"version": 1, "op": op, "source": {
            "adapter": "codex", "mode": "standalone", "session_id": self.owner}}
        if op in ("event", "stop"):
            request["binding"]=claim
        if kind:
            request["event"]={"kind": kind, "event_id": str(uuid.uuid4()), ** extra}
        return json.loads(self.command(self.a, "agentctl", "continuation", TASK, "--json",
                                       data = json.dumps(request)).stdout)

    def prevent_retake(self):
        for root in (self.a, self.b):
            before = (self.git(root, "rev-parse", "HEAD"), self.git(root, "worktree", "list", "--porcelain"),
                      (root / "docs/TASKS.md").read_bytes(), (root / PLAN).read_bytes() if (root / PLAN).exists() else None)
            self.decline(root, "shipctl", "start", TASK)
            if root == self.a:
                self.decline(root, "taskctl", "move", TASK, "in-progress", "-m", f"docs(tasks): {TASK} повторный старт")
            now = (self.git(root, "rev-parse", "HEAD"), self.git(root, "worktree", "list", "--porcelain"),
                   (root / "docs/TASKS.md").read_bytes(), ( root / PLAN).read_bytes() if (root / PLAN).exists() else None)
            require(now == before, "duplicate start wrote task state")
        print("PASS retake and direct move left board, commits and worktrees intact", flush=True)

    def open_question(self, owner):
        local = self.a.parent / "ask.git"
        self.git(self.a, "clone", "--bare", "-q", "--template=", str(self.a), str(local))
        self.git(self.b, "remote", "add", "origin", local.as_uri())
        self.command(self.b, "taskctl", "ask", TASK, "--question", "Выбрать версию?")
        require(not (self.b / ".devkit/chat" / f"task-{TASK}.ask").exists(), "clone holds private question")
        current = self.rpc("status", owner)
        require(current["outcome"] == "question" and "Выбрать версию?" in current["question"]["text"], current)
        output = self.hook("Stop")
        require("Выбрать версию?" in json.dumps(output, ensure_ascii=False), output)
        return current["question"]

    def prompt(self, text, repeat=1):
        self.turn = str(uuid.uuid4())
        payload = {"hook_event_name": "UserPromptSubmit", "cwd": str(self.a), "session_id": self.owner,
                   "turn_id": self.turn, "prompt": text}
        for _ in range(repeat):
            self.command(self.a, "agentctl", "codex", "hook", data=json.dumps(payload))

    def answer_first(self, owner, q):
        require(self.rpc("status", owner)["question"] == q, "question changed on handback")
        require("Выбрать версию?" not in str(self.hook("Stop")), "question shown twice")
        self.prompt("Вторую версию", repeat=2)
        current = self.rpc("status", owner)
        require(not current.get("question") and "assignment" not in current, current)
        require(self.decision(self.a)["step_key"] == "proofread", current)

    def repeat_question(self, owner, q):
        self.git(self.a, "remote", "add", "origin", (self.a.parent / "ask.git").as_uri())
        self.command(self.a, "taskctl", "ask", TASK, "--question", "Выбрать версию?")
        second = self.rpc("status", owner)["question"]
        require(second["id"] != q["id"] and second["text"] == q["text"], (q, second))
        self.prompt("Сколько времени заняли тесты?")
        require(self.rpc("status", owner)["question"] == second, "unseen question consumed by unrelated input")
        require(second["text"] in json.dumps(self.hook("Stop"), ensure_ascii=False), "second question hidden")
        require(second["text"] not in str(self.hook("Stop")), "second question duplicated")
        self.prompt("Берём первую версию")
        require(not self.rpc("status", owner).get("question"), "second question still pending")
        print("PASS one question across return, identical new question displayed separately", flush=True)

    def offer(self, owner):
        res = self.rpc("event", owner, "codex_stop", turn_id=self.turn)
        require(res["outcome"] == "dispatch" and str(self.work(self.b)) in res["assignment"]["instruction"], res)
        return res["assignment"]["id"]

    def stop_offered(self, owner, offer):
        state = self.rpc("stop", owner)
        require(state["reason_code"] == "explicit_stop" and state["delivery"]["state"] == "offered", state)
        self.command(self.a, "agentctl", "codex", "resume", TASK)
        pending = self.rpc("status", owner)
        require(pending["outcome"] == "stopped" and pending["delivery"] == state["delivery"], pending)

    def verify_non_delivery(self, owner, offer):
        for attempt, expected in ((2, "ignored"), (1, "stopped"), (1, "ignored")):
            receipt = self.rpc("event", owner, "delivery", assignment_id=offer, attempt=attempt,
                               delivery_state="not_delivered", evidence_id="history")
            require(receipt["outcome"] == expected and "assignment" not in receipt, receipt)
        current = self.rpc("status", owner)
        require(current["outcome"] == "stopped" and not current.get("delivery"), current)

    def stop_uncertain(self, owner, offer):
        state = self.rpc("event", owner, "delivery", assignment_id=offer, delivery_state="unknown")
        require(state["delivery"]["state"] == "unknown", state)
        stopped = self.rpc("stop", owner)
        require(stopped["reason_code"] == "explicit_stop" and "assignment" not in stopped, stopped)
        self.decline(self.a, "shipctl", "handback", TASK, "--from", str(self.b))
        for actor in ("status", "resume"):
            result = self.rpc(actor, owner)
            require(result["outcome"] == "stopped" and "assignment" not in result, result)
        self.rpc("event", owner, "delivery", assignment_id="other", delivery_state="accepted")
        self.decline(self.a, "shipctl", "handback", TASK, "--from", str(self.b))
        receipt = self.rpc("event", owner, "delivery", assignment_id=offer, delivery_state="accepted")
        require(receipt["outcome"] == "stopped" and "assignment" not in receipt, receipt)

    def retry_here(self, owner, offer):
        res = self.rpc("event", owner, "delivery", assignment_id=offer, delivery_state="not_delivered", evidence_id="history")
        issued = res["assignment"]
        require(issued["attempt"] == 2 and issued["id"] == offer and str(self.work(self.a)) in issued["instruction"]
                and str(self.work(self.b)) not in issued["instruction"], res)
        require("assignment" not in self.rpc("event", owner, "delivery", assignment_id=offer,
                delivery_state = "not_delivered", evidence_id="late"), "stale delivery dispatched again")
        print("PASS retry after verified non-delivery targets only A", flush=True)

    def arm_publication(self):
        remote = self.a.parent / "release.git"
        self.git(self.a, "clone", "-q", "--bare", "--template=", str(self.a), str(remote))
        for root in (self.a, self.b):
            self.git(root, "remote", "add", "origin", remote.as_uri())
        marker = self.a.parent / "attempts"
        hook = remote / "hooks" / "pre-receive"
        hook.parent.mkdir(exist_ok=True)
        hook.write_text("#!/bin/sh\ncat >> " + shlex.quote(str(marker)) + "\n")
        hook.chmod(0o700)
        deploy = remote / "hooks" / "post-receive"
        deploy.write_text("#!/bin/sh\ncat >> " + shlex.quote(str(marker.parent / "deployments")) + "\n")
        deploy.chmod(0o700)
        (self.b / "release.txt").write_text("candidate\n")
        self.git(self.b, "add", "release.txt")
        self.git(self.b, "commit", "-qm", f"feat: {TASK} учесть локальный выпуск")
        self.command(self.b, "shipctl", "push")
        first = self.command(self.b, "shipctl", "push", "--question").stdout
        code = first.strip().split()[-1]
        require(len(code) == 32 and not marker.exists(), first)
        print("PASS pending question, no publication", flush=True)
        return code, marker

    def cut_return(self, code, marker):
        # Reproduce a crash after staging A's question, before changing the owner.
        directory = Path(self.env["HOME"]) / ".devkit/task-links"
        files = list(directory.glob(f"*/{TASK}.json"))
        require(len(files) == 2, files)
        original = {p: p.read_bytes() for p in files}
        back = ("shipctl", "handback", TASK, "--from", str(self.b))
        self.command(self.a, *back)
        for path, data in original.items():
            path.write_bytes(data)
        self.decline(self.a, "shipctl", "push", "--answer", code, "yes")
        self.command(self.b, "shipctl", "push", "--answer", code, "yes")
        self.decline(self.a, *back)
        require(not marker.exists() and all(path.read_bytes() == data for path, data in original.items()),
                "lost an intervening reply or sent code")
        print("PASS interrupted handback rejected stale request after answer in B", flush=True)

    def publish_once(self, code, marker, change):
        if change == "composition":
            (self.a / "more.txt").write_text("extra\n")
            self.git(self.a, "add", "more.txt")
            self.git(self.a, "commit", "-qm", f"fix: {TASK} дополнить проверку состава")
        if change == "destination":
            origin = self.a.parent / "release.git"
            other = self.a.parent / "other.git"
            self.git(self.a, "clone", "-q", "--bare", "--template=", str(origin), str(other))
            (other / "hooks").mkdir(exist_ok=True)
            shutil.copy2(origin / "hooks/pre-receive", other / "hooks/pre-receive")
            shutil.copy2(origin / "hooks/post-receive", other / "hooks/post-receive")
            self.git(self.a, "remote", "set-url", "origin", other.as_uri())
        if change:
            self.decline(self.a, "shipctl", "push", "--answer", code, "yes")
        require((self.a / "version.txt").read_text() == "local only\n", "lost unrelated edit")
        self.git(self.a, "stash", "push", "--quiet", "--", "version.txt")
        path = self.a / ".devkit/deploy.local"
        path.write_text("autonomous = true\n")
        self.command(self.a, "shipctl", "push")
        question = self.command(self.a, "shipctl", "push", "--question").stdout
        fresh = question.strip().split()[-1]
        require((fresh != code) == bool(change) and not marker.exists(), question)
        if change:
            self.decline(self.a, "shipctl", "push", "--answer", code, "yes")
        code = fresh
        self.command(self.a, "shipctl", "push", "--answer", code, "yes")
        require(not marker.exists(), "answer sent code")
        self.command(self.a, "shipctl", "push")
        require(marker.exists() and len(marker.read_text().splitlines()) == 1, "no single push")
        self.command(self.a, "shipctl", "push", "--answer", code, "yes", check=False)
        self.command(self.a, "shipctl", "push", check=False)
        require(len(marker.read_text().splitlines()) == 1, "duplicate push")
        self.git(self.a, "stash", "pop", "--quiet")
        require((self.a / "version.txt").read_text() == "local only\n", "lost unrelated edit")
        deployed = (marker.parent / "deployments").read_text().splitlines()
        require(deployed == marker.read_text().splitlines() and len(deployed) == 1, "wrong local release")
        print("PASS code publication attempts before answer=0 after=1 repeated=1", flush=True)

    def transfer_git(self):
        branch = self.git(self.work(self.b), "branch", "--show-current")
        self.git(self.a, "fetch", "-q", str(self.b), "main:refs/heads/board-copy", f"{branch}:refs/heads/{branch}")
        self.git(self.a, "switch", "-q", "-C", "main", "board-copy")
        self.git(self.a, "worktree", "add", "-q", str(self.a.parent / "work-A"), branch)
        require(self.git(self.work(self.a), "rev-parse", "HEAD") ==
                self.git(self.work(self.b), "rev-parse", "HEAD"), "task commits differ")
        require((self.a / PLAN).read_bytes() == (self.b / PLAN).read_bytes(), "snapshot changed")
        require((self.a / "version.txt").read_text() == "local only\n", "lost local change")

    def verify(self, before, control=False):
        after = self.decision(self.a)
        print(json.dumps({"work": summary(before), "A": summary(after)}, indent=2), flush=True)
        outputs = self.two_stops()
        print("Stop:", outputs, flush=True)
        require(after["step_key"] == "proofread", f"IRC-195: B proofread -> A {after['step_key']}")
        require(summary(after) == summary(before), "different run or version")
        if not control:
            require(summary(after) == summary(self.decision(self.b)), "different decision in B")
        require(outputs[0].get("decision") == "block" and "[proofread]" in outputs[0]["reason"], outputs)
        require("decision" not in outputs[1], outputs)
        require("decision" not in self.hook("Stop", self.b), "former executor dispatched")
        require("decision" not in self.hook("Stop", session=str(uuid.uuid4())), "other chat dispatched")
        print("PASS IRC-195, one assignment on Stop", flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--bin", type=Path)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--regression", action="store_true")
    mode.add_argument("--git-only", action="store_true")
    mode.add_argument("--repeat-ask", action="store_true")
    mode.add_argument("--ask", action="store_true")
    mode.add_argument("--offered", action="store_true")
    mode.add_argument("--receipt", action="store_true")
    mode.add_argument("--retry", action="store_true")
    mode.add_argument("--contention", action="store_true")
    mode.add_argument("--race", action="store_true")
    mode.add_argument("--foreign", action="store_true")
    mode.add_argument("--control", action="store_true")
    mode.add_argument("--composition", action="store_true")
    mode.add_argument("--destination", action="store_true")
    mode.add_argument("--interrupt", action="store_true")
    mode.add_argument("--publication", action="store_true")
    mode.add_argument("--faults", action="store_true")
    mode.add_argument("--linked", action="store_true")
    args = parser.parse_args()
    if args.regression:
        if args.bin:
            parser.error("--regression builds the current checkout and cannot use --bin")
        with tempfile.TemporaryDirectory(prefix="clone-regression-") as directory:
            args.bin = Path(directory).resolve()
            select_workflow(args)
            run(args)
    elif args.bin:
        run(args)
    else:
        parser.error("--bin is required outside --regression")


def select_workflow(args):
    # regcheck copies only this test to the old checkout. Build from the
    # current directory on both sides, never from installed tools or PATH.
    for name in ("agentctl", "taskctl", "shipctl"):
        subprocess.run(["go", "-C", str(SOURCE / "tools" / name), "build", "-p", "2",
                        "-o", str(args.bin / name), "."], check=True,
                       env={**os.environ, "GOWORK": "off", "GOPROXY": "off", "GOTOOLCHAIN": "local"})
    usage = subprocess.check_output([str(args.bin / "shipctl"), "--help"], cwd=SOURCE, text=True)
    starts = [line.split() for line in usage.splitlines() if line.strip().startswith("start ")]
    require(starts, "shipctl help has no start command")
    args.linked = any("--from" in fields for fields in starts)
    args.git_only = not args.linked
    print("Transfer:", "start --from and handback" if args.linked else "Git only", flush=True)


def run(args):
    if args.contention:
        for copy in ("A", "B"):
            for direct in (True, False):
                with tempfile.TemporaryDirectory(prefix="xr195-start-") as directory:
                    case = Case(Path(directory).resolve(), args.bin.resolve())
                    case.start_contention(copy, direct)
        return
    with tempfile.TemporaryDirectory(prefix="irc195-") as directory:
        case = Case(Path(directory).resolve(), args.bin.resolve())
        if args.foreign:
            case.foreign()
            return
        if args.control:
            case.take_local(case.a)
            case.command(case.a, "agentctl", "codex", "bind", TASK, "--json")
            owner = case.binding()
            case.verify(case.complete(case.a), control=True)
            require(not (Path(case.env["HOME"]) / ".devkit/task-links").exists(), "unlinked worktree created registration")
            require(owner == case.binding(), "worktree changed owner")
            return
        if args.race:
            case.race()
            owner = case.binding()
        elif args.faults:
            case.cut_start()
            owner = case.binding()
            case.preflight()
        elif args.git_only:
            case.take_local(case.b)
        else:
            chat, clone = case.a, case.b
            if args.linked:
                chat, clone = case.a.parent / "chat-alias", case.b.parent / "clone-alias"
                chat.symlink_to(case.a, target_is_directory=True)
                clone.symlink_to(case.b, target_is_directory=True)
            case.command(case.a, "shipctl", "-C", str(clone), "start", TASK, "--from", str(chat))
            owner = case.binding()
        if args.linked:
            case.prevent_retake()
        before = case.complete(case.b)
        if args.linked:
            require(before["project_id"] == owner["project_id"], "project changed at start")
            case.decline(case.a, "taskctl", "move", TASK, "in-progress")
            case.decline(case.b, "taskctl", "move", TASK, "in-progress")
        if args.ask:
            active = case.open_question(owner)
        if args.retry or args.receipt or args.offered:
            offer = case.offer(owner)
        if args.interrupt or args.publication or args.composition or args.destination:
            code, marker = case.arm_publication()
        case.transfer_git()
        if args.repeat_ask:
            active = case.open_question(owner)
            case.answer_first(owner, active)
        if args.offered:
            case.stop_offered(owner, offer)
        if args.receipt:
            case.stop_uncertain(owner, offer)
        if args.interrupt or args.publication or args.composition or args.destination:
            question = case.command(case.b, "shipctl", "push", "--question").stdout
            require(code in question and not marker.exists(), "lost question during Git transfer")
        if args.interrupt:
            case.cut_return(code, marker)
            return
        if args.faults:
            case.boundaries(owner)
        if args.race:
            case.back_twice()
        elif args.git_only:
            case.command(case.a, "agentctl", "codex", "bind", TASK, "--json")
        else:
            case.command(case.a, "shipctl", "handback", TASK, "--from", str(case.b))
        if args.git_only:
            case.binding()
        else:
            require(case.binding() == owner, "new owner after handback")
        if args.publication or args.composition or args.destination:
            case.publish_once(code, marker, "composition" if args.composition else "destination" if args.destination else "")
            return
        if args.ask or args.repeat_ask:
            if args.ask:
                case.answer_first(owner, active)
            case.repeat_question(owner, active)
            return
        if args.retry:
            case.retry_here(owner, offer)
            return
        if args.offered:
            case.verify_non_delivery(owner, offer)
        if args.receipt or args.offered:
            require(case.rpc("status", owner)["outcome"] == "stopped", "handback restarted work")
            require("decision" not in case.hook("Stop"), "Stop restarted work")
            require(case.rpc("status", owner)["outcome"] == "stopped", "lost manual stop")
            if args.offered:
                current = case.rpc("status", owner)
                require(not current.get("delivery") and current["reason_code"] == "explicit_stop", current)
                result = case.command(case.a, "agentctl", "codex", "resume", TASK)
                require(str(case.work(case.a)) in result.stdout and str(case.work(case.b)) not in result.stdout, result)
                require("decision" not in case.hook("Stop"), "second dispatch after resume")
            else:
                resumed = case.rpc("resume", owner)
                require(resumed["outcome"] not in ("wait", "ignored") and resumed.get("reason_code") != "explicit_stop", resumed)
            print("PASS explicit stop retained, receipt verified, explicit resume", flush=True)
            return
        if args.faults:
            case.command(case.a, "shipctl", "handback", TASK, "--from", str(case.b))
            case.stale_copy(before)
            return
        case.verify(before)
        if args.linked:
            for root in (chat, clone):
                require(summary(case.decision(root)) == summary(before), "alias changed project or progress")
            print("PASS one project_id for real roots and both symlinks", flush=True)
            (case.work(case.a) / "version.txt").write_text("different code\n")
            changed = case.decision(case.a)
            require(changed["step_key"] == "tests" and changed["state"] == "ready", changed)
            require(changed["progress"] != before["progress"], "stale test result")


if __name__ == "__main__":
    main()
