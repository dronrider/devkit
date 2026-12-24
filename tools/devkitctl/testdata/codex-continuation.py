"""Run the DK-1842 Codex transport fixture with an isolated local model."""

from contextlib import contextmanager
import gzip
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import shlex
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
import time
import uuid

SCRIPT = Path(__file__).resolve()
DEVKIT = SCRIPT.parents[3]
TASK = "XR-005"
HOOK_TIMEOUTS = {"SessionStart": 15, "UserPromptSubmit": 15, "Stop": 2430, "Interrupt": 3}
MISSING_PROMPT = "--missing-prompt" in sys.argv[1:]
LATE_TRUST = "--late-trust" in sys.argv[1:]
RECOVERY = "--recover" in sys.argv[1:]
INTERRUPT = "--interrupt" in sys.argv[1:]
DISABLE = "--disable" in sys.argv[1:]
CODEX = shutil.which("codex")


def json_lines(path):
    if not path.exists():
        return []
    return [json.loads(line) for line in path.read_text().splitlines()]


def append_json(path, value):
    with path.open("a") as out:
        print(json.dumps(value), file=out)


def answer(text):
    return {"type": "message", "role": "assistant", "content": [{"type": "output_text", "text": text}]}


def tool_call(number, command, workdir, approve=True):
    arguments = {"cmd": command, "workdir": str(workdir), "login": False, "yield_time_ms": 30000}
    if approve:
        arguments.update(
            sandbox_permissions="require_escalated",
            justification="Write the temporary fixture Git metadata for DK-1842?",
        )
    return {
        "type": "function_call",
        "name": "exec_command",
        "call_id": f"call_{number}",
        "arguments": json.dumps(arguments),
    }


def shell(*args):
    return shlex.join([sys.executable, str(SCRIPT), *args])


def strings(value):
    if isinstance(value, str):
        yield value
    elif isinstance(value, dict):
        for item in value.values():
            yield from strings(item)
    elif isinstance(value, list):
        for item in value:
            yield from strings(item)


def fixture_commands():
    if MISSING_PROMPT:
        return (f"shipctl start {TASK}", f"agentctl codex bind {TASK} --json")
    if RECOVERY:
        return (f"shipctl start {TASK}", f"agentctl codex resume {TASK}")
    return (
        f"shipctl start {TASK} && {shell('record', 'tests', 'started')}",
        shell("record", "review"),
        shell("record", "merge_fixture"),
    )


def workflow_replies(project):
    take, review, merge = fixture_commands()
    return [
        ("UNTRUSTED_CHAT", answer("Ordinary answer without hook trust.")),
        ("TAKE_TASK", tool_call(1, take, project)),
        ("fixture tests started", answer("Checkpoint recorded.")),
        ("Этап [review]", tool_call(2, review, project)),
        ("fixture review passed", answer("Checkpoint recorded.")),
        ("Этап [merge_fixture]", tool_call(3, merge, project)),
        ("fixture merge_fixture passed", answer("Confirm mock publication?")),
        ("NEIGHBOR_CHAT", answer("Ordinary answer from the neighboring thread.")),
    ]


def scripted_model(artifacts, project):
    if MISSING_PROMPT:
        take, bind = fixture_commands()
        replies = [
            ("UNTRUSTED_CHAT", answer("Ordinary answer without hook trust.")),
            ("TAKE_TASK", tool_call(1, take, project)),
            ("agentctl codex bind", answer("Saved the plan.")),
            ("RESTORE_BINDING", tool_call(2, bind, project)),
            ("run_id", answer("Binding restored.")),
        ]
    elif RECOVERY:
        take, resume = fixture_commands()
        replies = [
            ("UNTRUSTED_CHAT", answer("Ordinary answer without hook trust.")),
            ("TAKE_TASK", tool_call(1, take, project)),
            ("RESUME_TASK", tool_call(2, resume, project, approve=False)),
            ("разрешите именно этот вызов", tool_call(3, resume, project)),
            ("Этап [tests]", answer("Restored the original task.")),
        ]
    else:
        replies = workflow_replies(project)

    class Model(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_POST(self):
            if self.path != "/v1/responses":
                self.send_error(404)
                return
            raw = self.rfile.read(int(self.headers["Content-Length"]))
            if self.headers.get("Content-Encoding") == "gzip":
                raw = gzip.decompress(raw)
            requests = artifacts / "model.jsonl"
            index = len(json_lines(requests))
            inputs = json.loads(raw)["input"]
            if RECOVERY and index == 2 and not any("RESUME_TASK" in value for value in strings(inputs)):
                # The first server is closed by the fixture while this response is pending.
                time.sleep(25)
                return
            append_json(requests, {"sequence": index + 1, "input": inputs})
            if index >= len(replies):
                self.send_error(400, "unexpected model request")
                return
            expected, item = replies[index]
            if not any(expected in value for value in strings(inputs)):
                self.send_error(400, f"fixture expected {expected}")
                return
            response_id = f"resp_{index + 1}"
            item = dict(item, id=f"msg_{index + 1}", status="completed")
            events = (
                ("response.created", {"response": {"id": response_id, "status": "in_progress"}}),
                ("response.output_item.done", {"item": item}),
                ("response.completed", {"response": {"id": response_id, "status": "completed", "output": []}}),
            )
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            for event, body in events:
                payload = json.dumps(dict(body, type=event))
                self.wfile.write(f"event: {event}\ndata: {payload}\n\n".encode())
            self.wfile.flush()

    return Model


class AppServer:
    def __init__(self, process, artifacts, project):
        self.process = process
        self.artifacts = artifacts
        self.project = project

    def send(self, message):
        print(json.dumps(message), file=self.process.stdin, flush=True)

    def receive(self):
        line = self.process.stdout.readline()
        if not line:
            raise RuntimeError(f"app-server exited. See {self.artifacts / 'app-server.log'}")
        message = json.loads(line)
        append_json(self.artifacts / "rpc.jsonl", message)
        if message.get("method") == "item/commandExecution/requestApproval":
            parameters = message["params"]
            argv = shlex.split(parameters.get("command") or "")
            authorized = (
                parameters.get("cwd") == str(self.project)
                and (parameters.get("command") in fixture_commands()
                     or len(argv) == 3 and argv[1] in ("-c", "-lc") and argv[2] in fixture_commands())
            )
            self.send({"id": message["id"], "result": {"decision": "accept" if authorized else "decline"}})
        elif "id" in message and "method" in message:
            self.send({"id": message["id"], "error": {"code": -32601, "message": "fixture supports no client requests"}})
        if message.get("method") == "error":
            print(f"app-server error: {message['params']}", file=sys.stderr, flush=True)
        return message

    def rpc(self, method, params):
        request_id = str(uuid.uuid4())
        self.send({"id": request_id, "method": method, "params": params})
        while True:
            response = self.receive()
            if response.get("id") != request_id:
                continue
            if "error" in response:
                raise RuntimeError(response["error"])
            return response["result"]

    def hooks(self, project, command):
        result = self.rpc("hooks/list", {"cwds": [str(project)]})["data"][0]
        if result["errors"]:
            raise RuntimeError(result["errors"])
        entries = [hook for hook in result["hooks"] if hook["command"] == command]
        assert len(entries) == len(HOOK_TIMEOUTS), entries
        return entries

    def thread(self, project, ephemeral=True):
        result = self.rpc("thread/start", {
            "cwd": str(project), "ephemeral": ephemeral, "sandbox": "workspace-write",
            "approvalPolicy": "on-request", "modelProvider": "testlocal",
        })
        return result["thread"]["id"]

    def turn(self, thread_id, prompt):
        print(f"turn/start {prompt} thread={thread_id}", flush=True)
        return self.rpc("turn/start", {
            "threadId": thread_id, "input": [{"type": "text", "text": prompt}],
        })["turn"]["id"]

    def finish_turn(self, thread_id, turn_id, on_stop=None, status="completed"):
        while True:
            message = self.receive()
            params = message.get("params", {})
            if (on_stop is not None and message.get("method") == "hook/started"
                    and params.get("threadId") == thread_id and params["run"]["eventName"] == "stop"):
                on_stop()
                on_stop = None
            if message.get("method") == "turn/completed" and params["threadId"] == thread_id:
                turn = params["turn"]
                assert turn["id"] == turn_id and turn["status"] == status, turn
                return


@contextmanager
def app_server(artifacts, project, env):
    with (artifacts / "app-server.log").open("a") as log:
        process = subprocess.Popen(
            [CODEX, "app-server"], env=env, cwd=project, stdin=subprocess.PIPE,
            stdout=subprocess.PIPE, stderr=log, text=True,
        )
        try:
            server = AppServer(process, artifacts, project)
            server.rpc("initialize", {
                "clientInfo": {"name": "dk1842_fixture", "version": "0.1"},
                "capabilities": {"experimentalApi": True},
            })
            server.send({"method": "initialized"})
            yield server
        finally:
            process.terminate()
            try:
                process.wait(timeout=2)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()



def run(command, env, project):
    result = subprocess.run(
        command, cwd=project, env=env, text=True, capture_output=True, timeout=15,
    )
    if result.returncode:
        raise RuntimeError(f"{command}: {result.stderr}\n{result.stdout}")
    return result.stdout


def seed(project, home, env):
    (project / "docs/tasks").mkdir(parents=True)
    (project / ".devkit/plans").mkdir(parents=True)
    (home / ".devkit").mkdir()
    (home / ".devkit/harness.local").write_text('enabled = ["codex"]\n')
    (project / "docs/TASKS.md").write_text(f"""# Доска

## In progress

Нет.

## Check

Нет.

## Blocked

Нет.

## Backlog

| ID | Задача | Тип | P | R | Цена | Ссылка |
|----|--------|-----|---|---|------|-------|
| {TASK} | Стенд Codex | task | P1 | 67 (50+10+3+0+4) | M | [tasks/{TASK}.md](tasks/{TASK}.md) |
""")
    (project / "docs/TASKS-archive.md").write_text("# Архив\n")
    (project / f"docs/tasks/{TASK}.md").write_text("""# Стенд Codex

## Что происходит

Три этапа проходят одним ходом.

## Чего хотим

Получить отдельное поручение после каждого подтверждённого этапа.

## DoD

- Два продолжения и один вопрос.

## Ранг

`50+10+3+0+4 = 67`, P1.

- Серьёзность 50: работа останавливается.
- Ценность 10: проверяем рабочий чат.
- Неопределённость 3: сверяем события клиента.
- Поправка на баг 0: новый адаптер.
- Рычаг 4: общий механизм продолжения.

Цена M. Проверяем разные исходы одного хода.
""")
    stages = [("tests", "auto"), ("review", "auto"), ("merge_fixture", "auto"), ("publication", "manual")]
    template = 'name = "task"\ntitle = "Codex transport"\ntypes = ["task"]\n'
    for stage, mode in stages:
        template += f'\n[{stage}]\ntitle = "{stage}"\nby = "сам"\ntrace = "слово"\nconfirm = "{mode}"\n'
    (project / ".devkit/plans/task.toml").write_text(template)
    (project / ".gitignore").write_text(".devkit/log\n.devkit/ship.lock*\n.devkit/calls.log\n")
    for args in (("init", "-q", "-b", "main"), ("add", "."), ("commit", "-qm", "base")):
        run(["git", "-c", "core.hooksPath=/dev/null", "-c", "user.name=Fixture",
             "-c", "user.email=fixture@example.invalid", *args], env, project)


def record_fact(stage, outcome, env=os.environ, project=None):
    project = project or Path.cwd()
    decision = json.loads(run(["agentctl", "plan", "next", TASK, "--json"], env, project))
    assert decision["step_key"] == stage, decision
    run(["agentctl", "plan", "record", TASK, stage, "--progress", decision["progress"],
         "--outcome", outcome, "--note", f"fixture {stage} {outcome}"], env, project)
    print(f"fixture {stage} {outcome}", flush=True)


def observe_hook():
    payload = json.load(sys.stdin)
    if os.environ.get("DK1851_MISSING_PROMPT") and payload["hook_event_name"] == "UserPromptSubmit":
        marker = Path(os.environ["DK1842_FIXTURE"]) / "skipped-prompt"
        if not marker.exists():
            marker.touch()
            print("{}")
            return
    if os.environ.get("DK1851_LATE_TRUST") and payload["hook_event_name"] == "SessionStart":
        print("{}")
        return
    response = subprocess.run(["agentctl", "codex", "hook"], input=json.dumps(payload),
                              text=True, capture_output=True, timeout=2429, check=True)
    output = json.loads(response.stdout)
    append_json(Path(os.environ["DK1842_FIXTURE"]) / "hooks.jsonl", {"payload": payload, "output": output})
    print(json.dumps(output))


def verify(artifacts, project, env, root, root_turn, neighbor, neighbor_turn):
    observations = json_lines(artifacts / "hooks.jsonl")
    stops = [r for r in observations if r["payload"]["hook_event_name"] == "Stop"]
    if LATE_TRUST:
        events = [row["payload"]["hook_event_name"] for row in observations if row["payload"]["session_id"] == root]
        assert events == ["UserPromptSubmit", "Stop", "Stop", "Stop"], events
    assert len(stops) == 4, observations
    root_steps = stops[:3]
    assert [row["payload"]["session_id"] for row in root_steps] == [root] * 3, stops
    assert [row["payload"]["turn_id"] for row in root_steps] == [root_turn] * 3, stops
    assert [row["payload"]["stop_hook_active"] for row in root_steps] == [False, True, True]
    assert [row["output"].get("decision") for row in root_steps] == ["block", "block", None], stops
    assert [row["payload"]["last_assistant_message"] for row in root_steps] == [
        "Checkpoint recorded.", "Checkpoint recorded.", "Confirm mock publication?",
    ]
    assert stops[3]["payload"]["session_id"] == neighbor
    assert stops[3]["payload"]["turn_id"] == neighbor_turn and stops[3]["output"] == {}

    events = json_lines(artifacts / "rpc.jsonl")
    root_items = [
        row["params"]["item"] for row in events
        if row.get("method") == "item/completed" and row["params"]["threadId"] == root and row["params"]["turnId"] == root_turn
    ]
    root_responses = [item for item in root_items if item["type"] == "agentMessage"]
    assert [item["id"] for item in root_responses] == ["msg_3", "msg_5", "msg_7"]
    assert len([item for item in root_items if item["type"] == "userMessage"]) == 1
    assert len([item for item in root_items if item["type"] == "hookPrompt"]) == 2
    assert sum(row.get("method") == "item/commandExecution/requestApproval" for row in events) == 3
    assert "publication" in root_steps[2]["output"].get("systemMessage", ""), root_steps[2]
    replay = subprocess.run(["agentctl", "codex", "hook"], input=json.dumps(stops[0]["payload"]),
                            cwd=project, env=env, text=True, capture_output=True, check=True)
    assert json.loads(replay.stdout).get("decision") is None, replay.stdout
    decision = json.loads(run(["agentctl", "plan", "next", TASK, "--json"], env, project))
    assert decision["state"] == "question" and decision["step_key"] == "publication", decision
    assert len(json_lines(artifacts / "model.jsonl")) == 8

    print(f"root={root} turn={root_turn}")
    for item, row in zip(root_responses, root_steps):
        print(f"item={item['id']} active={row['payload']['stop_hook_active']} output={row['output']}")
    session_path = project / ".git/devkit/draft-tx/codex" / f"{root}.json"
    session = json.loads(session_path.read_text())
    assert session["client_pid"] > 1 and session["turn"] == root_turn and session["task"] == TASK, session
    assert session["binding"]["project_id"] == decision["project_id"], session
    start = next(item for item in root_items if item["type"] == "commandExecution")
    assert start["exitCode"] == 0 and root in start["aggregatedOutput"], start
    assert session["binding"]["run_id"] in start["aggregatedOutput"], start
    assert session["binding"]["run_id"]
    assert session["binding"]["project_id"] in start["aggregatedOutput"], start
    assert root_steps[0]["output"]["reason"].count("[review]") == 1
    assert root_steps[1]["output"]["reason"].count("[merge_fixture]") == 1
    owner = dict(env, CODEX_THREAD_ID=root)
    other = dict(env, CODEX_THREAD_ID=neighbor)
    status = ["agentctl", "codex", "status", TASK]
    tree = project.with_name(f"{project.name}-{TASK.lower()}")
    assert session["binding"]["run_id"] in run(status, owner, tree)
    foreign = subprocess.run(["agentctl", "codex", "bind", TASK], cwd=project, env=other,
                             capture_output=True, text=True, timeout=15)
    assert foreign.returncode and session["binding"]["run_id"] not in foreign.stdout, foreign
    for name in ("DEVKIT_RUN_DEPTH", "DEVKIT_TASK_HEAD_SESSION"):
        child = subprocess.run(["agentctl", "codex", "bind", TASK], cwd=project, env=dict(owner, **{name: "1"}),
                               capture_output=True, text=True, timeout=15)
        assert child.returncode != 0, child
    assert json.loads(session_path.read_text()) == session
    if LATE_TRUST:
        print("PASS trusted prompt without SessionStart, same run through two Stop deliveries")
    print("first continuation waited 17 seconds for the real saved result")
    print("neighbor and replay have no dispatch")
    print("PASS real app-server, shipctl start, saved plan, agentctl continuation")


def verify_missing_prompt(server, artifacts, project, env, root, turn):
    server.finish_turn(root, turn)
    session_path = project / ".git/devkit/draft-tx/codex" / f"{root}.json"
    session = json.loads(session_path.read_text())
    assert session["client_pid"] > 1 and not session.get("turn") and not session.get("binding"), session
    first = json_lines(artifacts / "hooks.jsonl")
    assert [row["payload"]["hook_event_name"] for row in first if row["payload"]["session_id"] == root] == ["SessionStart", "Stop"]
    assert first[-1]["output"] == {}, first
    plan = project / f"docs/tasks/{TASK}-plan.json"
    snapshot = plan.read_bytes()
    branch = run(["git", "worktree", "list", "--porcelain"], env, project)
    assert TASK.lower() in branch
    restored = server.turn(root, "RESTORE_BINDING")
    server.finish_turn(root, restored)
    items = [row["params"]["item"] for row in json_lines(artifacts / "rpc.jsonl")
             if row.get("method") == "item/completed" and row["params"]["item"]["type"] == "commandExecution"]
    take, bind = items
    assert take["exitCode"] == 3 and f"agentctl codex bind {TASK}" in take["aggregatedOutput"], take
    assert bind["exitCode"] == 0 and root in bind["aggregatedOutput"], bind
    saved = json.loads(session_path.read_text())
    assert saved["turn"] == restored and saved["binding"]["run_id"] in bind["aggregatedOutput"], saved
    assert plan.read_bytes() == snapshot and run(["git", "worktree", "list", "--porcelain"], env, project) == branch
    assert not any(row["output"].get("decision") for row in json_lines(artifacts / "hooks.jsonl"))
    print("PASS missing prompt, start exit 3, safe bind in original chat, unchanged worktree and plan")


def verify_recovery(artifacts, project, env):
    with app_server(artifacts, project, env) as server:
        root = server.thread(project, ephemeral=False)
        server.turn(root, "TAKE_TASK XR-005")
        while True:
            row = server.receive()
            item = row.get("params", {}).get("item", {})
            if row.get("method") == "item/completed" and item.get("type") == "commandExecution":
                assert item["exitCode"] == 0, item
                break
    session_path = project / ".git/devkit/draft-tx/codex" / f"{root}.json"
    before = json.loads(session_path.read_text())
    assert before["task"] == TASK and before["client_pid"] > 1, before
    assert not any(row["payload"]["hook_event_name"] == "Stop"
                   for row in json_lines(artifacts / "hooks.jsonl"))
    with app_server(artifacts, project, env) as server:
        result = server.rpc("thread/resume", {
            "threadId": root, "cwd": str(project), "sandbox": "workspace-write", "approvalPolicy": "on-request",
        })
        assert result["thread"]["id"] == root, result
        restored = server.turn(root, "RESUME_TASK XR-005")
        server.finish_turn(root, restored)
    after = json.loads(session_path.read_text())
    assert after["task"] == TASK and after["binding"] != before["binding"], (before, after)
    assert after["client_pid"] != before["client_pid"] and after["turn"] == restored, (before, after)
    observations = json_lines(artifacts / "hooks.jsonl")
    assert any(row["payload"].get("source") == "resume" and row["payload"]["session_id"] == root
               for row in observations), observations
    assert all(row["output"].get("decision") != "block" for row in observations)
    print("workspace-write denied Git write and displayed the narrow approval hint")
    print(f"PASS recovered original thread={root} after app-server exited before first Stop")


def verify_interrupt(server, artifacts, project, env, root, turn):
    def interrupt():
        server.rpc("turn/interrupt", {"threadId": root, "turnId": turn})

    server.finish_turn(root, turn, on_stop=interrupt, status="interrupted")
    rows = json_lines(artifacts / "hooks.jsonl")
    assert any(row["payload"]["hook_event_name"] == "Interrupt"
               and row["payload"]["session_id"] == root for row in rows), rows
    decision = json.loads(run(["agentctl", "plan", "next", TASK, "--json"], env, project))
    assert decision["state"] == "stopped" and decision["reason"]["code"] == "explicit_stop", decision
    assert len(json_lines(artifacts / "model.jsonl")) == 3
    print(f"PASS manual interrupt fenced further dispatch in thread={root}")


def verify_disable(server, artifacts, project, env, root, turn):
    run_path = project / ".git/devkit/draft-tx/continuation" / f"{TASK}.json"

    def disable():
        initial = run_path.stat().st_mtime_ns
        for _ in range(80):
            if run_path.stat().st_mtime_ns != initial:
                break
            time.sleep(0.05)
        else:
            raise AssertionError("Stop did not observe the waiting step")
        (Path(env["HOME"]) / ".devkit/harness.local").write_text('enabled = ["claude-code"]\n')
        record_fact("tests", "passed", env, project)

    server.finish_turn(root, turn, on_stop=disable)
    stop, = [row for row in json_lines(artifacts / "hooks.jsonl") if row["payload"]["hook_event_name"] == "Stop"]
    assert not stop["output"].get("decision"), stop
    assert "В профиле нет продолжения" in stop["output"].get("systemMessage", ""), stop
    assert len(json_lines(artifacts / "model.jsonl")) == 3
    print("PASS disabled profile during Stop prevented the pending continuation")


def main():
    if CODEX is None:
        raise SystemExit("codex must be on PATH")
    artifacts = Path(tempfile.mkdtemp(prefix="run-", dir=os.environ.get("TMPDIR"))).resolve()
    project = artifacts / "project"
    home = artifacts / "home"
    codex_home = home / ".codex"
    temp = artifacts / "tmp"
    for path in (project, codex_home, temp):
        path.mkdir(parents=True)
    env = {
        "HOME": str(home), "CODEX_HOME": str(codex_home), "TMPDIR": str(temp),
        "DK1842_FIXTURE": str(artifacts), "LANG": "en_US.UTF-8",
        "PATH": os.environ["PATH"],
        "DEVKIT_HOME": str(DEVKIT),
        "GIT_CONFIG_COUNT": "3", "GIT_CONFIG_KEY_0": "core.excludesFile",
        "GIT_CONFIG_VALUE_0": "/dev/null", "GIT_CONFIG_KEY_1": "user.name",
        "GIT_CONFIG_VALUE_1": "Fixture", "GIT_CONFIG_KEY_2": "user.email",
        "GIT_CONFIG_VALUE_2": "fixture@example.invalid",
    }
    print(f"artifacts {artifacts}", flush=True)
    if MISSING_PROMPT:
        env["DK1851_MISSING_PROMPT"] = "1"
    if LATE_TRUST:
        env["DK1851_LATE_TRUST"] = "1"
    if "--local-build" in sys.argv[1:]:
        binaries = artifacts / "bin"
        binaries.mkdir()
        for name in ("agentctl", "shipctl", "taskctl"):
            subprocess.run(["go", "build", "-o", str(binaries / name), "."], cwd=DEVKIT / "tools" / name, check=True)
        env["PATH"] = str(binaries) + os.pathsep + env["PATH"]
    seed(project, home, env)
    version = subprocess.run([CODEX, "--version"], env=env, cwd=project, text=True, capture_output=True, check=True)
    print(version.stdout.strip(), flush=True)
    model = ThreadingHTTPServer(("127.0.0.1", 0), scripted_model(artifacts, project))
    threading.Thread(target=model.serve_forever, daemon=True).start()
    try:
        config = codex_home / "config.toml"
        config.write_text(
            'model_provider = "testlocal"\nmodel = "gpt-5.4"\nweb_search = "disabled"\n'
            '[model_providers.testlocal]\nname = "Local Test"\n'
            f'base_url = "http://127.0.0.1:{model.server_port}/v1"\n'
            'wire_api = "responses"\nrequest_max_retries = 0\nstream_max_retries = 0\n'
            '[analytics]\nenabled = false\n'
            f'[projects.{json.dumps(str(project))}]\ntrust_level = "trusted"\n',
        )
        command = shell("hook")
        hooks_file = codex_home / "hooks.json"
        hooks_file.write_text(json.dumps({"hooks": {
            event: [{"hooks": [{"type": "command", "command": command, "timeout": HOOK_TIMEOUTS[event]}]}]
            for event in HOOK_TIMEOUTS
        }}))
        with app_server(artifacts, project, env) as server:
            hooks = server.hooks(project, command)
            assert all(hook["sourcePath"] == str(hooks_file) and hook["trustStatus"] == "untrusted"
                       for hook in hooks), hooks
            assert next(hook["timeoutSec"] for hook in hooks if hook["eventName"] == "stop") == 2430
            print("Codex hooks/list accepted Stop timeout=2430 seconds", flush=True)
            thread = server.thread(project, ephemeral=not LATE_TRUST)
            turn = server.turn(thread, "UNTRUSTED_CHAT")
            server.finish_turn(thread, turn)
            assert not json_lines(artifacts / "hooks.jsonl")
            assert not (project / ".git/devkit/draft-tx/codex" / f"{thread}.json").exists()
        print("untrusted Stop did not run", flush=True)

        with config.open("a") as handle:
            for hook in hooks:
                print(f'[hooks.state.{json.dumps(hook["key"])}]', file=handle)
                print(f'trusted_hash = {json.dumps(hook["currentHash"])}', file=handle)
        if RECOVERY:
            verify_recovery(artifacts, project, env)
            return
        with app_server(artifacts, project, env) as server:
            assert all(hook["trustStatus"] == "trusted" for hook in server.hooks(project, command))
            if LATE_TRUST:
                resumed = server.rpc("thread/resume", {
                    "threadId": thread, "cwd": str(project), "sandbox": "workspace-write", "approvalPolicy": "on-request",
                })
                root = resumed["thread"]["id"]
                assert root == thread, resumed
            else:
                root = server.thread(project)
            neighbor = server.thread(project)
            assert not (project / ".git/devkit/draft-tx/continuation").exists(), "thread creation must not bind"
            root_turn = server.turn(root, "TAKE_TASK XR-005")
            if MISSING_PROMPT:
                verify_missing_prompt(server, artifacts, project, env, root, root_turn)
                return
            if INTERRUPT:
                verify_interrupt(server, artifacts, project, env, root, root_turn)
                return
            if DISABLE:
                verify_disable(server, artifacts, project, env, root, root_turn)
                return
            complete = threading.Timer(17, record_fact, ("tests", "passed", env, project))
            complete.daemon = True
            server.finish_turn(root, root_turn, on_stop=complete.start)
            complete.join()
            neighbor_turn = server.turn(neighbor, "NEIGHBOR_CHAT")
            server.finish_turn(neighbor, neighbor_turn)
        verify(artifacts, project, env, root, root_turn, neighbor, neighbor_turn)
    finally:
        model.shutdown()
        model.server_close()


def timeout(*_):
    raise TimeoutError("fixture exceeded 150 seconds")


if __name__ == "__main__":
    if sys.argv[1:] == ["hook"]:
        observe_hook()
        sys.exit()
    if sys.argv[1:2] == ["record"]:
        record_fact(sys.argv[2], sys.argv[3] if len(sys.argv) > 3 else "passed")
        sys.exit()
    signal.signal(signal.SIGALRM, timeout)
    signal.alarm(150)
    try:
        main()
    finally:
        signal.alarm(0)
