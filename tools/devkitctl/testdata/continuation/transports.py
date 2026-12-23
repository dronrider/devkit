"""Connect the six release fixtures to real local client transports."""
import contextlib
import gzip
import http.cookiejar
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import importlib.util
import itertools
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import shutil
import signal
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

from matrix import CODEX_MODEL, HERE, MARKER, TASK, TAKE, YES, require

from opencode_http import OpenCode, wait_for_server

NEIGHBOR = "OTHER_WINDOW"
CLARIFICATION = "Уточнение задачи"
START = f"shipctl start {TASK}"
PUBLICATION_CODE = re.compile(r"«да ([A-Z2-7]{12})»")
STEP = re.compile(r"Этап \[([a-z_]+)\]")


def text(value):
    if isinstance(value, str):
        return value
    if isinstance(value, list):
        return "\n".join(text(part) for part in value)
    if isinstance(value, dict):
        return text(value.get("text", value.get("content", "")))
    return ""


def model_server(case):
    sequence = itertools.count(1)
    case.model_held = threading.Event()
    case.release_model = threading.Event()

    class Model(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_GET(self):
            self.send_error(404)

        def do_POST(self):
            raw = self.rfile.read(int(self.headers["content-length"]))
            if self.headers.get("Content-Encoding") == "gzip":
                raw = gzip.decompress(raw)
            body = json.loads(raw)
            mode = {"/v1/responses": "codex", "/v1/chat/completions": "opencode"}.get(self.path)
            if mode is None:
                self.send_error(404)
                return
            n = next(sequence)
            try:
                expected_model = CODEX_MODEL if mode == "codex" else "local"
                require(body.get("model") == expected_model, ("client used another profile model", body.get("model")))
                inputs = body["input" if mode == "codex" else "messages"]
                items = inputs if isinstance(inputs, list) else [{"role": "user", "content": inputs}]
                if getattr(case, "native_disabled", False):
                    names = {tool.get("function", {}).get("name") for tool in body.get("tools", [])}
                    require("devkit_bind_task" not in names, "OpenCode still exposes the disabled binding tool")
                    require(not any("после успешного shipctl start вызови devkit_bind_task" in text(item)
                                    for item in items if item.get("role") == "system"),
                            "OpenCode still received the disabled plugin's instructions")
                    outgoing = ("text", "OpenCode без плагина.")
                    case.log(case.root / "sessions.jsonl", {"disabled_plugin": True})
                else:
                    outgoing = self.decide(mode, n, items)
                model_log = case.root / "disabled-model.jsonl" if getattr(case, "native_disabled", False) else case.model
                case.log(model_log, {"n": n, "transport": mode, "model": expected_model,
                                     "effort": (body.get("reasoning") or {}).get("effort"),
                                     "input": items, "output": outgoing})
                self.sse(mode, n, outgoing)
            except Exception as error:
                case.log(case.model, {"n": n, "error": repr(error)})
                self.send_error(500, "matrix model failed; see model.jsonl")

        def decide(self, mode, n, items):
            users = [text(item.get("content")) for item in items if item.get("role") == "user"]
            latest = users[-1].strip() if users else ""
            last = items[-1] if items else {}
            if any(NEIGHBOR in value for value in users):
                return ("text", "Обычный ответ соседнего чата.")
            if mode == "codex" and last.get("type") == "function_call_output":
                require(case.snapshot.exists(), ("shipctl start not executed", last))
                case.action("migration")
                return ("text", MARKER + " migration")
            if mode == "opencode" and case.installed_plugin and TAKE in latest and last.get("role") != "tool":
                system = "\n".join(text(item) for item in items if item.get("role") == "system")
                require("Прогоны относятся к временной доске." in system and
                        "после успешного shipctl start вызови devkit_bind_task" in system,
                        "OpenCode did not load the project instructions and plugin")
            if mode == "opencode" and last.get("role") == "tool" and TAKE in latest:
                case.action("migration")
                return ("text", MARKER + " migration")
            match = STEP.search(latest)
            if match:
                stage = match[1]
                decision = case.next()
                require(decision["state"] == "ready" and decision["step_key"] == stage, (stage, decision))
                if case.regression == "resume" and stage == "tests" and not case.model_held.is_set():
                    return ("held", "Тесты ещё выполняются.")
                if case.regression == "environment-error" and stage == "tests" and not case.model_held.is_set():
                    case.model_held.set()
                    return ("error", "Fixture provider rejects the first test turn")
                case.action(stage)
                return ("text", MARKER + " " + stage)
            if TAKE in latest or case.entry == "dashboard" and latest == f"Выполни {TASK}":
                if mode == "codex":
                    return ("codex-tool", START)
                case.start()
                return ("opencode-tool", "devkit_bind_task")
            if latest == CLARIFICATION:
                return ("text", "Принял уточнение.")
            if latest == f"devkit resume {TASK}":
                return ("text", "Готов продолжить.")
            if latest == YES or re.fullmatch(r"да [A-Z2-7]{12}", latest):
                return ("text", "Ответ получен.")
            raise AssertionError(("unexpected model input", latest))

        def sse(self, mode, n, outgoing):
            kind, value = outgoing
            if kind == "error":
                body = json.dumps({"error": {"message": value, "type": "invalid_request_error"}}).encode()
                self.send_response(401)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            if mode == "codex":
                if kind == "codex-tool":
                    item = {"type": "function_call", "name": "exec_command", "call_id": f"call_{n}",
                            "arguments": json.dumps({"cmd": value, "workdir": str(case.project), "login": False,
                                                     "sandbox_permissions": "use_default" if case.entry == "dashboard" else "require_escalated",
                                                     "justification": "Запустить задачу на временной доске?"})}
                else:
                    item = {"type": "message", "role": "assistant", "content": [{"type": "output_text", "text": value}]}
                item.update(id=f"msg_{n}", status="completed")
                for event, data in (
                    ("response.created", {"response": {"id": f"resp_{n}", "status": "in_progress"}}),
                    ("response.output_item.done", {"item": item}),
                    ("response.completed", {"response": {"id": f"resp_{n}", "status": "completed", "output": []}}),
                ):
                    self.wfile.write(f"event: {event}\ndata: {json.dumps(dict(data, type=event))}\n\n".encode())
            else:
                if kind == "opencode-tool":
                    delta = {"role": "assistant", "tool_calls": [{"index": 0, "id": f"call_{n}", "type": "function",
                                                                "function": {"name": value, "arguments": "{}"}}]}
                    finish = "tool_calls"
                else:
                    delta, finish = {"role": "assistant", "content": value}, "stop"
                chunks = ((delta, None),) if kind == "held" else ((delta, None), ({}, finish))
                for part, end in chunks:
                    data = {"id": f"chatcmpl-{n}", "object": "chat.completion.chunk", "created": int(time.time()),
                            "model": "local", "choices": [{"index": 0, "delta": part, "finish_reason": end}]}
                    self.wfile.write(("data: " + json.dumps(data) + "\n\n").encode())
                if kind == "held":
                    self.wfile.flush()
                    case.model_held.set()
                    case.release_model.wait(180)
                    return
                self.wfile.write(b"data: [DONE]\n\n")
            self.wfile.flush()

    service = ThreadingHTTPServer(("127.0.0.1", 0), Model)
    threading.Thread(target=service.serve_forever, daemon=True).start()
    return service


def port_reservation():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def wait_until(predicate, case, title):
    until = time.monotonic() + 180
    while time.monotonic() < until:
        if case.model.exists():
            failures = [row["error"] for line in case.model.read_text().splitlines()
                        if line and "error" in (row := json.loads(line))]
            require(not failures, failures)
        result = predicate()
        if result:
            return result
        time.sleep(0.5)
    raise TimeoutError(title)


@contextlib.contextmanager
def process(case, program, *args):
    path = case.clients.get(program) or shutil.which(program, path=case.env["PATH"])
    require(path is not None, f"{program} is unavailable")
    with (case.root / f"{program}.log").open("a") as log:
        child = subprocess.Popen([path, *args], cwd=case.project, env=case.env,
                                 stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT)
        try:
            yield child
        finally:
            child.terminate()
            try:
                child.wait(timeout=5)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait(timeout=5)


def opencode(case, model_port, plugin):
    case.installed_plugin = plugin is None and not case.regression
    port = port_reservation()
    server_secret = secrets.token_urlsafe()
    endpoint = f"http://127.0.0.1:{model_port}"
    config = {
        "model": "fixture/local", "small_model": "fixture/local", "enabled_providers": ["fixture"],
        "autoupdate": False, "share": "disabled", "permission": {"*": "deny", "devkit_bind_task": "allow"},
        "agent": {"title": {"disable": True}, "summary": {"disable": True}},
        "provider": {"fixture": {"npm": "@ai-sdk/openai-compatible", "name": "fixture",
                                 "options": {"baseURL": endpoint + "/v1", "apiKey": "fixture"},
                                 "models": {"local": {"name": "local", "limit": {"context": 65536, "output": 2048}}}}},
    }
    devkit = Path(case.env["DEVKIT_HOME"])
    adapter = plugin or devkit / "hooks/opencode-continuation.js"
    if case.regression or plugin is not None:
        config["plugin"] = [((HERE / "opencode_faults.js") if case.regression else adapter).as_uri()]
        config["instructions"] = [str(case.project / "AGENTS.md")]
        case.env.update(OPENCODE_DISABLE_PROJECT_CONFIG="1", DEVKIT_FIXTURE_OPENCODE_ADAPTER=str(adapter),
                        DEVKIT_FIXTURE_OPENCODE_CASE=case.regression or "")
    else:
        case.command(sys.executable, "-B", HERE / "install_plugin.py", case.project, case.env["DEVKIT_HOME"], "enable")
    case.env.update(OPENCODE_CONFIG_CONTENT=json.dumps(config), OPENCODE_SERVER_PASSWORD=server_secret,
                    OPENCODE_DISABLE_MODELS_FETCH="1", OPENCODE_DISABLE_AUTOUPDATE="1",
                    OPENCODE_DISABLE_DEFAULT_PLUGINS="1", OPENCODE_DISABLE_CLAUDE_CODE="1",
                    OPENCODE_DISABLE_LSP_DOWNLOAD="1",
                    npm_config_registry=endpoint, NPM_CONFIG_REGISTRY=endpoint, BUN_CONFIG_REGISTRY=endpoint)
    (Path(case.env["HOME"]) / ".npmrc").write_text(f"registry={endpoint}\nfetch-retries=0\n")
    client = OpenCode(port, server_secret)
    with contextlib.ExitStack() as processes:
        def start_server():
            server = processes.enter_context(process(case, "opencode", "serve", "--hostname", "127.0.0.1",
                                                     "--port", str(port)))
            health = wait_for_server(client, server, timeout=60)
            require(health.get("version") == "1.18.15", health)
            return server

        server = start_server()
        sid = client.json("/session", {"title": "Matrix root"})["id"]
        peer = client.json("/session", {"title": "Matrix peer"})["id"]
        case.log(case.root / "sessions.jsonl", {"root": sid, "peer": peer, "version": "1.18.15"})

        def send(target, value, background=False):
            body = {"model": {"providerID": "fixture", "modelID": "local"},
                    "parts": [{"type": "text", "text": value}]}
            with client.open(f"/session/{target}/" + ("prompt_async" if background else "message"), body) as response:
                response.read()

        def history(target):
            return client.json(f"/session/{target}/message")

        def notice():
            rows = history(sid)
            return "\n".join(part["text"] for item in rows for part in item["parts"]
                             if part["type"] == "text" and part.get("metadata", {}).get("devkit_notice"))

        def restart():
            snapshot = case.snapshot.read_bytes()
            template_path = case.project / ".devkit/plans/task.toml"
            edited = template_path.read_bytes()
            require(b"[post_edit]" in edited and snapshot == case.edit_before_restart, "missing pre-restart mutation")
            before = case.next()
            visible_before = notice()
            require(visible_before, "restart requires a question already in the root session")
            model_before = case.model.read_bytes()
            processes.close()
            start_server()
            require(client.json(f"/session/{sid}")["id"] == sid, "restart changed the originating session")
            wait_until(lambda: notice() == visible_before, case, "restart lost or duplicated the notice")
            after = case.next()
            require(after == before and template_path.read_bytes() == edited and case.snapshot.read_bytes() == snapshot,
                    "restart changed the plan or edited TOML")
            require(case.model.read_bytes() == model_before, "restart issued a hidden model turn")
            case.restart_confirmed = True
            case.log(case.root / "sessions.jsonl", {"restart": sid, "plan_revision": after["plan_revision"],
                                                   "reason": after["reason"]["code"]})

        def status():
            return json.loads(case.command("agentctl", "continuation", TASK, "--json", data=json.dumps({
                "version": 1, "op": "status", "source": {
                    "adapter": "opencode", "mode": "standalone", "session_id": sid,
                },
            })).stdout)

        def signal_file(name):
            return Path(case.env["XDG_STATE_HOME"]) / name

        def native_regression():
            regression = case.regression
            if regression == "resume":
                wait_until(case.model_held.is_set, case, "review barrier missing")
                owned = status()["binding"]
                require(client.json(f"/session/{sid}/abort", {}) is True, "client refused abort")
                case.release_model.set()
                wait_until(lambda: "остановлена пользователем" in notice().lower(), case, "explicit stop was not shown")
                stopped = status()
                require(stopped["reason_code"] == "explicit_stop" and not stopped.get("delivery"), stopped)
                require(len(case.model.read_text().splitlines()) == 3, "abort added a model request")
                send(sid, f"devkit resume {TASK}", background=True)
                wait_until(lambda: owned != status().get("binding"), case, "resume did not replace the stopped binding")
            elif regression == "environment-error":
                wait_until(case.model_held.is_set, case, "provider did not return HTTP 401")
                wait_until(lambda: status().get("reason_code") == "environment_unavailable", case,
                           "OpenCode failed to record the provider error")
                wait_until(lambda: "Восстановить среду и явно возобновить задачу." in notice(), case,
                           "OpenCode failed to show how to resume")
                stopped = status()
                require(stopped["stage"] == "tests" and not stopped.get("delivery"), stopped)
                expected = f"{TASK}\ntests\nOpenCode сообщил об ошибке выполнения."
                require(notice().count(expected) == 1, "failed turn notice missing or repeated")
                require(any(row["info"].get("error") for row in history(sid)), "no real provider error in history")
                require(len(case.model.read_text().splitlines()) == 3, "stopped turn triggered another model request")
                owned = stopped["binding"]
                send(sid, f"devkit resume {TASK}", background=True)
                wait_until(lambda: owned != status().get("binding"), case, "failed turn prevented resume")
            elif regression == "clarification":
                wait_until(lambda: signal_file("before-sdk").exists(), case, "offer barrier missing")
                require(status().get("delivery", {}).get("state") == "offered", "no outstanding offer at the barrier")
                send(sid, CLARIFICATION)
            elif regression == "missing-notice":
                wait_until(lambda: signal_file("missing-notice").exists(), case, "notice fault was not reached")
                require(notice() == "" and case.request(), "publication question unexpectedly present")
                send(sid, YES)
                require(case.request() and not case.request().get("answer") and case.remote() == case.base,
                        "an answer to an undisplayed question was recorded")
                signal_file("allow-notice").touch()
            elif regression in ("restart-before-sdk", "restart-after-sdk"):
                before = regression == "restart-before-sdk"
                wait_until(lambda: signal_file("before-sdk" if before else "after-sdk").exists(), case, "crash barrier missing")
                if not before:
                    wait_until(lambda: any(row["info"].get("time", {}).get("completed") and
                                           any(p.get("text") == MARKER + " tests" for p in row["parts"])
                                           for row in history(sid)), case, "actual SDK request did not complete")
                outstanding = status().get("delivery", {})
                require(outstanding.get("state") == ("offered" if before else "unknown"), outstanding)
                server.kill()
                server.wait(timeout=10)
                processes.close()
                config["plugin"] = [adapter.as_uri()]
                case.env["OPENCODE_CONFIG_CONTENT"] = json.dumps(config)
                start_server()
                require(client.json(f"/session/{sid}")["id"] == sid, "crashed session identity changed")
                case.log(case.root / "sessions.jsonl", {"crash": sid, "prior_delivery": outstanding})

        send(sid, TAKE, background=True)
        if case.regression:
            native_regression()
        requests = finish_conversation(case, notice, lambda text: send(sid, text),
                                       lambda text: (send(peer, NEIGHBOR), send(peer, text)),
                                       restart=restart if case.restart else None)
        wait_until(lambda: "Задача ждёт приёмки человеком." in notice(), case, "OpenCode did not show human acceptance")
        if case.autonomous:
            content = "\n".join(part["text"] for item in history(sid) for part in item["parts"]
                                if part["type"] == "text" and not part.get("synthetic"))
            check_autonomous_history(case, content)
        current = history(sid)
        if case.regression in ("restart-before-sdk", "restart-after-sdk", "clarification", "lost-receipt"):
            tests = [part for item in current for part in item["parts"]
                     if part.get("metadata", {}).get("devkit_assignment") and "Этап [tests]" in part.get("text", "")]
            attempt = 2 if case.regression == "restart-before-sdk" else 1
            require(len(tests) == 1 and tests[0]["metadata"]["devkit_attempt"] == attempt, tests)
            if case.regression == "clarification":
                order = [part.get("text") for item in current for part in item["parts"] if part.get("type") == "text"]
                require(order.index("Принял уточнение.") < order.index(tests[0]["text"]), "assignment preceded the clarification")
            if case.regression == "lost-receipt":
                require(signal_file("after-sdk").exists(), "loss of the actual SDK receipt was not exercised")
        for target, rows in ((sid, current), (peer, history(peer))):
            (case.root / (target + ".json")).write_text(json.dumps(rows, ensure_ascii=False, indent=2))
        require(not any(part.get("metadata", {}).get("devkit_assignment")
                        for item in history(peer) for part in item["parts"]), "peer got an assignment")
        if case.installed_plugin and case.autonomous:
            before = case.snapshot.read_bytes()
            processes.close()
            case.command(sys.executable, "-B", HERE / "install_plugin.py", case.project, case.env["DEVKIT_HOME"], "disable")
            require(not (case.project / ".opencode/plugins/devkit-continuation.js").is_symlink(),
                    "managed plugin is still registered")
            case.native_disabled = True
            start_server()
            test_sid = client.json("/session", {"title": "Disconnected project plugin"})["id"]
            send(test_sid, "Проверь работу чата после отключения плагина.")
            require(any(row.get("text") == "OpenCode без плагина."
                        for item in history(test_sid) for row in item["parts"]), "disabled smoke did not get a model answer")
            require(case.snapshot.read_bytes() == before and case.next()["reason"]["code"] == "human_acceptance",
                    "disabling client changed the saved plan")
        return requests


def finish_conversation(case, transcript, answer, foreign, restart=None):
    requests = []
    if not case.autonomous:
        def visible():
            request = case.request()
            if request and not request.get("answer"):
                content = transcript()
                if request["published_sha"] in content:
                    return content
            return None

        notice = wait_until(visible, case, "publication request missing from the original chat")
        require(notice.count("Опубликовать") == 1, "duplicate publication question")
        request = case.before_answer(notice)
        requests.append(request["id"])
        if restart:
            restart()
        reply_text = YES
        if case.entry != "opencode":
            address = PUBLICATION_CODE.search(notice)
            require(address, "the product did not show a publication reply code")
            reply_text += " " + address[1]
        foreign(reply_text)
        require(case.request()["id"] == request["id"] and not case.request().get("answer") and
                case.remote() == case.base, "foreign input authorized publication")
        answer(reply_text)
        def native_reply():
            area = case.project / ".git/devkit/draft-tx/continuation-replies" / TASK
            saved = [json.loads(path.read_text()) for path in area.glob("*.json")]
            replies = [reply for reply in saved if reply["question_id"] == request["id"] and reply["text"] == reply_text]
            require(len(replies) <= 1, ("duplicate recording of human reply", replies))
            if not replies:
                return False
            active = case.request()
            if not active:
                return case.remote() == request["published_sha"]
            return active.get("answer") == "yes" and active.get("message_id") == replies[0]["message_id"]

        wait_until(native_reply, case, "missing native approval")
    wait_until(lambda: case.next()["reason"]["code"] == "human_acceptance", case,
               "saved plan did not reach human acceptance")
    if case.autonomous and restart:
        wait_until(lambda: "Задача ждёт приёмки человеком." in transcript(), case, "terminal notice missing")
        restart()
    return requests


def check_autonomous_history(case, content):
    if case.autonomous:
        require("Опубликовать " not in content and not PUBLICATION_CODE.search(content),
                "autonomous chat displayed a publication question")
        (case.root / "autonomous-history.txt").write_text(content)


def codex_module(case):
    source = Path(case.env["DEVKIT_HOME"]) / "tools/devkitctl/testdata/codex-continuation.py"
    spec = importlib.util.spec_from_file_location("codex_fixture", source)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    module.CODEX = case.clients["codex"]
    module.fixture_commands = lambda: (START,)
    return module


def codex_config(case, model_port):
    home = Path(case.env["CODEX_HOME"])
    config = home / "config.toml"
    config.write_text(f'model_provider = "testlocal"\nmodel = "{CODEX_MODEL}"\n'
                      'model_reasoning_effort = "high"\nweb_search = "disabled"\n'
                      '[model_providers.testlocal]\nname = "Local Matrix"\n'
                      f'base_url = "http://127.0.0.1:{model_port}/v1"\nwire_api = "responses"\n'
                      'request_max_retries = 0\nstream_max_retries = 0\n[analytics]\nenabled = false\n'
                      '[sandbox_workspace_write]\n'
                      f'writable_roots = [{json.dumps(str(case.root))}]\n'
                      f'[projects.{json.dumps(str(case.project))}]\ntrust_level = "trusted"\n')
    hook = case.root / "codex-observe.py"
    hook.write_text("""import json, os, pathlib, subprocess, sys
payload = json.load(sys.stdin)
process = subprocess.run(["agentctl", "codex", "hook"], input=json.dumps(payload),
                         text=True, capture_output=True, check=True)
output = json.loads(process.stdout)
root = pathlib.Path(os.environ["DK_MATRIX_CASE"])
dropped = root / "dropped-publication-stop.json"
if os.environ.get("DK1845_DROP_CODEX_PUBLICATION_NOTICE") and "Опубликовать" in output.get("systemMessage", "") and not dropped.exists():
    dropped.write_text(json.dumps(output))
    output = {}
with (root / "hooks.jsonl").open("a") as out:
    print(json.dumps({"payload": payload, "output": output}), file=out)
print(json.dumps(output))
""")
    case.env["DK_MATRIX_CASE"] = str(case.root)
    if case.entry == "codex" and not case.autonomous and os.environ.get("DK1845_DROP_CODEX_PUBLICATION_NOTICE"):
        case.env["DK1845_DROP_CODEX_PUBLICATION_NOTICE"] = "1"
    command = shlex.join([sys.executable, "-B", str(hook)])
    (home / "hooks.json").write_text(json.dumps({"hooks": {
        event: [{"hooks": [{"type": "command", "command": command, "timeout": 105}]}]
        for event in ("SessionStart", "UserPromptSubmit", "Stop", "Interrupt")
    }}))
    module = codex_module(case)
    require(module.CODEX, "codex is unavailable")
    with module.app_server(case.root, case.project, case.env) as server:
        hooks = server.hooks(case.project, command)
        require(all(hook["trustStatus"] == "untrusted" for hook in hooks), hooks)
    with config.open("a") as out:
        for hook in hooks:
            print(f'[hooks.state.{json.dumps(hook["key"])}]', file=out)
            print(f'trusted_hash = {json.dumps(hook["currentHash"])}', file=out)
    return module


def codex(case, model_port):
    module = codex_config(case, model_port)
    with module.app_server(case.root, case.project, case.env) as server:
        root, peer = server.thread(case.project, ephemeral=False), server.thread(case.project)
        case.log(case.root / "sessions.jsonl", {"root": root, "peer": peer})

        def turn(sid, value):
            turn_id = server.turn(sid, value)
            server.finish_turn(sid, turn_id)

        def transcript():
            content = []
            for row in module.json_lines(case.root / "rpc.jsonl"):
                params = row.get("params", {})
                if params.get("threadId") != root:
                    continue
                if row.get("method") == "hook/completed":
                    content.extend(entry.get("text", "") for entry in params.get("run", {}).get("entries", []))
                if row.get("method") == "item/completed" and params.get("item", {}).get("type") == "agentMessage":
                    content.append(params["item"].get("text", ""))
            return "\n".join(content)

        turn(root, TAKE)
        if case.env.get("DK1845_DROP_CODEX_PUBLICATION_NOTICE"):
            require((case.root / "dropped-publication-stop.json").is_file() and
                    "Опубликовать" not in transcript(), "fixture failed to withhold the publication notice")
            require(case.request() and not case.request().get("answer"), "request was missing or already decided")
            turn(root, YES)
            require(case.request() and not case.request().get("answer") and case.remote() == case.base,
                    "bare yes approved a question whose Stop output was lost")
            require("Опубликовать" in transcript(), "Codex did not redisplay its request")
        requests = finish_conversation(case, transcript, lambda text: turn(root, text),
                                       lambda text: (turn(peer, NEIGHBOR), turn(peer, text)))
        wait_until(lambda: "приёмки человеком" in transcript(), case, "Codex did not show human acceptance")
        check_autonomous_history(case, transcript())
        calls = module.json_lines(case.root / "hooks.jsonl")
        require(not any(row["output"].get("decision") == "block"
                        for row in calls if row["payload"].get("session_id") == peer),
                "standalone Codex gave a task stage to the peer")
        return requests


class DashboardHTTP:
    def __init__(self, port):
        self.url = f"http://127.0.0.1:{port}"
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                                                urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def call(self, route, body=None):
        request = urllib.request.Request(self.url + route, data=None if body is None else json.dumps(body).encode(),
                                         headers={"Content-Type": "application/json"})
        try:
            with self.opener.open(request, timeout=15) as response:
                return response.status, json.load(response)
        except urllib.error.HTTPError as error:
            return error.code, json.load(error)


def dashboard(case, model_port):
    case.start()
    codex_config(case, model_port)
    case.env["DEVKIT_DASH_HOME"] = case.env["HOME"]
    port = port_reservation()
    login_secret = secrets.token_urlsafe()
    path = Path(case.env["HOME"]) / ".devkit/dashboard.local"
    path.write_text(f"root = {case.project.parent}\naddr = 127.0.0.1\nport = {port}\ntoken = {login_secret}\n")
    path.chmod(0o600)
    client = DashboardHTTP(port)
    base = "/api/projects/demo"
    with process(case, "dashboard", "serve") as server:
        def healthy():
            require(server.poll() is None, (case.root / "dashboard.log").read_text())
            try:
                return client.call("/healthz")[0] == 200
            except urllib.error.URLError:
                return False

        wait_until(healthy, case, "dashboard did not start")
        require(client.call("/api/login", {"token": login_secret})[0] == 200, "dashboard login failed")
        code, started = client.call(base + "/runs", {"id": TASK, "harness": "codex"})
        case.log(case.root / "dashboard.jsonl", {"start": started, "status": code})
        require(code == 200 and started.get("way") == "appserver" and
                (started.get("model"), started.get("effort")) == (CODEX_MODEL, "high"), started)
        sid = started.get("chat") or started.get("session")
        require(isinstance(sid, str) and sid, ("start did not expose its chat", started))
        code, peer = client.call(base + "/runs", {"id": TASK, "harness": "codex"})
        case.log(case.root / "dashboard.jsonl", {"second_window": peer, "status": code})
        require(code == 409 or (code == 200 and (peer.get("chat") or peer.get("session")) == sid),
                ("dashboard started a second owner", peer))

        def transcript():
            code, result = client.call(base + f"/sessions/{sid}")
            require(code == 200, result)
            return "\n".join(item.get("text", "") for item in result.get("items", [])
                             if item.get("role") in ("assistant", "note"))

        def answer(text):
            code, body = client.call(base + f"/chats/{sid}/say", {"text": text, "msg_id": "matrix-publication-answer"})
            require(code in (200, 202), body)

        def foreign(text):
            code, other = client.call(base + "/chats", {"text": NEIGHBOR, "harness": "codex", "model": CODEX_MODEL})
            case.log(case.root / "dashboard.jsonl", {"neighbor": other, "status": code})
            other_sid = other.get("session") or other.get("chat")
            require(code == 200 and other_sid and other_sid != sid, ("cannot open neighboring chat", other))
            def neighbor_replies():
                status, feed = client.call(base + f"/sessions/{other_sid}")
                if status != 200:
                    return 0
                return sum(item.get("role") == "assistant" and item.get("text") == "Обычный ответ соседнего чата."
                           for item in feed.get("items", []))

            wait_until(neighbor_replies, case, "neighboring chat did not finish its first turn")
            code, result = client.call(base + f"/chats/{other_sid}/say",
                                       {"text": text, "msg_id": "neighbor-publication-answer"})
            require(code in (200, 202), result)
            wait_until(lambda: neighbor_replies() == 2, case, "neighboring chat did not process its reply")

        requests = finish_conversation(case, transcript, answer, foreign)
        feed_stride = case.root / "home/.devkit/chats/appserver" / (sid + ".jsonl")
        saved = [json.loads(line) for line in feed_stride.read_text().splitlines()]
        threads = {row["app"]["threadId"] for row in saved
                   if row.get("app", {}).get("threadId")}
        require(len(threads) == 1, ("dashboard opened another Codex thread", threads))
        wait_until(lambda: "приёмки человеком" in transcript(), case, "dashboard did not show human acceptance")
        check_autonomous_history(case, transcript())
        case.log(case.root / "dashboard.jsonl", {"chat": sid, "thread": next(iter(threads)), "model": CODEX_MODEL})
        return requests


def run(case, plugin):
    def timed_out(*_):
        raise TimeoutError("matrix case exceeded 360 seconds")

    previous = signal.signal(signal.SIGALRM, timed_out)
    signal.alarm(360)
    service = model_server(case)
    try:
        if case.entry == "opencode":
            ids = opencode(case, service.server_port, plugin)
        elif case.entry == "codex":
            ids = codex(case, service.server_port)
        else:
            ids = dashboard(case, service.server_port)
        return case.finish(ids)
    finally:
        case.release_model.set()
        signal.alarm(0)
        signal.signal(signal.SIGALRM, previous)
        service.shutdown()
        service.server_close()
