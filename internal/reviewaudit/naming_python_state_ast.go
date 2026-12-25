package reviewaudit

const pythonStateWriteAST = `"""Bounded AST checks for Python writes with a file readback."""
import ast
import builtins
import copy
import json
import sys
from functools import cache

# Serialization protocols are matched only in the functions on the verified path.
# The three entry points below check their branches, argument links and order.
REGISTRY = r'''
def load_registry(path):
    try:
        with open(path, encoding='utf-8') as f:
            data = json.load(f)
    except (OSError, ValueError):
        return {}
    agents = data.get('agents') if isinstance(data, dict) else None
    return agents if isinstance(agents, dict) else {}

def update(path, session, change, now, sleep=time.sleep):
    fd = take_lock(path, sleep=sleep)
    if fd is None:
        return None
    try:
        agents = sweep(load_registry(path), now)
        out = change(agents)
        save_registry(path, session, agents, now)
        return out
    finally:
        drop_lock(fd)

def save_registry(path, session, agents, now=None):
    now = time.time() if now is None else now
    try:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        if not agents:
            if os.path.exists(path):
                os.remove(path)
            return
        tmp = path + '.tmp'
        with open(tmp, 'w', encoding='utf-8') as f:
            json.dump({'session': session, 'updated': now, 'agents': agents}, f, ensure_ascii=False)
        os.replace(tmp, path)
    except OSError:
        pass

def sweep(agents, now):
    return dict(((k, v) for k, v in agents.items() if isinstance(v, dict) and now - float(v.get('started') or 0) < LIFETIME))

'''

STAGE_STORE = r'''
def home_dir(env=None):
    env = os.environ if env is None else env
    return env.get('HOME') or os.path.expanduser('~')

def runs_dir(home):
    return os.path.join(home, '.devkit', 'runs')

def slug(root):
    out = ''.join((ch if ch.isascii() and ch.isalnum() else '-' for ch in root))
    return out.strip('-')

def path(home, root, task):
    return os.path.join(runs_dir(home), '%s-%s.run' % (task, slug(root)))

def load(file):
    rec = {'id': '', 'root': '', 'stages': []}
    try:
        with open(file, encoding='utf-8') as f:
            lines = f.read().split('\n')
    except OSError:
        return rec
    for ln in lines:
        ln = ln.strip()
        if not ln or ln.startswith('#') or '=' not in ln:
            continue
        key, val = ln.split('=', 1)
        key, val = (key.strip(), val.strip())
        if key == 'id':
            rec['id'] = val
        elif key == 'root':
            rec['root'] = val
        elif key == 'этап':
            parts = [p.strip() for p in val.split('|')]
            if len(parts) < 2:
                continue
            parts += [''] * (6 - len(parts))
            rec['stages'].append({'kind': parts[0], 'start': parts[1], 'note': parts[2], 'session': parts[3], 'end': parts[4], 'work': parts[5]})
    return rec

def dump(task, root, stages):
    out = ['# этапы задачи %s: пишет конвейер devkit, читает дашборд' % task, 'id = %s' % task, 'root = %s' % root]
    for s in stages:
        out.append('этап = %s | %s | %s | %s | %s | %s' % (s['kind'], s['start'], clean(s.get('note')), clean(s.get('session')), s.get('end') or '', clean(s.get('work'))))
    return '\n'.join(out) + '\n'

def clean(text):
    return (text or '').replace('|', '/').replace('\n', ' ').strip()

def stamp(seconds):
    return time.strftime(STAMP, time.localtime(seconds))

def save(home, root, task, rec):
    os.makedirs(runs_dir(home), exist_ok=True)
    with open(path(home, root, task), 'w', encoding='utf-8') as f:
        f.write(dump(task, root, rec['stages']))

def close(home, root, task, kind, end, extra='', work='', model=''):
    rec = load(path(home, root, task))
    own = None
    for s in reversed(rec['stages']):
        if not s['end'] and s['kind'] == kind:
            own = s
            break
    if own is None:
        return False
    if work and own['work'] and (own['work'] != work):
        return False
    own['end'] = stamp(end)
    own['note'] = name_executor(own['note'], model)
    if extra:
        own['note'] = own['note'] + ', ' + extra if own['note'] else extra
    save(home, root, task, rec)
    return True

'''

TASK_STATE = r'''
def path(home, root, task):
    task = task.upper().strip()
    if not home or not re.fullmatch('[A-Z][A-Z0-9]*-[0-9]+', task):
        raise ValueError('нет дома либо неверный ID задачи')
    canonical = os.path.realpath(root)
    key = hashlib.sha256(canonical.encode()).hexdigest()
    return Path(home) / '.devkit' / 'task-state' / key / (task + '.json')

def _read_file(name):
    fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW)
    with os.fdopen(fd, encoding='utf-8') as stream:
        raw = stream.read(65537)
    if len(raw) > 65536:
        raise ValueError('слишком большое состояние задачи')
    return json.loads(raw)

def read(home, root, task):
    data = _read_file(path(home, root, task))
    if not isinstance(data, dict) or data.get('version') != 1 or data.get('root') != os.path.realpath(root) or (data.get('task') != task.upper()) or (type(data.get('stopped')) is not bool):
        raise ValueError('чужое либо неизвестное состояние задачи')
    return data

@contextlib.contextmanager
def locked(home, root, task, timeout=30, create=False):
    name = path(home, root, task)
    flags = os.O_RDWR | os.O_NOFOLLOW
    if create:
        _mkdir_durable(name.parent)
        flags |= os.O_CREAT
    fd = os.open(str(name) + '.lock', flags, 384)
    with os.fdopen(fd, 'r+') as lock:
        deadline = time.monotonic() + max(0, timeout)
        while True:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if time.monotonic() >= deadline:
                    raise TimeoutError('замок состояния задачи занят')
                time.sleep(min(0.01, max(0, deadline - time.monotonic())))
        try:
            data = read(home, root, task)
        except FileNotFoundError:
            if not create:
                raise
            data = {'version': 1, 'root': os.path.realpath(root), 'task': task.upper(), 'stopped': False}
        yield data

def save(home, root, task, data):
    name = path(home, root, task)
    fd, tmp = tempfile.mkstemp(prefix='.state-', dir=name.parent)
    try:
        with os.fdopen(fd, 'w', encoding='utf-8') as stream:
            json.dump(data, stream, ensure_ascii=False, allow_nan=False)
            stream.write('\n')
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(tmp, name)
        _sync_directory(name.parent)
    finally:
        try:
            os.unlink(tmp)
        except FileNotFoundError:
            pass

'''

CALLER_HELPERS = r'''
def short_model(model):
    m = re.match('claude-([a-z]+)-\\d', model or '')
    return m.group(1) if m else model or ''

def transcript_model(transcript, tail=TAIL):
    if not transcript:
        return ''
    try:
        with open(transcript, 'rb') as f:
            f.seek(0, os.SEEK_END)
            f.seek(max(0, f.tell() - tail))
            lines = f.read().decode('utf-8', 'replace').split('\n')
    except OSError:
        return ''
    for ln in reversed(lines):
        if '"assistant"' not in ln:
            continue
        try:
            rec = json.loads(ln)
        except ValueError:
            continue
        if not isinstance(rec, dict) or rec.get('type') != 'assistant':
            continue
        message = rec.get('message')
        model = message.get('model') if isinstance(message, dict) else ''
        if isinstance(model, str) and model and (not model.startswith('<')):
            return model
    return ''

def log_path(env=None):
    env = os.environ if env is None else env
    own = (env.get(DIR_ENV) or '').strip()
    return os.path.join(own or os.path.join(stagerun.home_dir(env), '.devkit'), 'agents.log')

def short(text, limit=TEXT_LIMIT):
    text = ' '.join((text or '').split())
    return text if len(text) <= limit else text[:limit] + '...'

def dashless(value):
    value = ' '.join((value or '').split())
    return value or '-'

def log(session, job_id, event, text, env=None, job=SUBAGENT_JOB):
    line = '%s сессия %s разряд %s работа %s событие %s текст «%s»\n' % (time.strftime('%Y-%m-%dT%H:%M:%S', time.localtime()), dashless(session)[:8], dashless(job), dashless(job_id), dashless(event), short(text, 200))
    hookio.append_capped(log_path(env), line)
'''

REGISTRY_LOCKS = r'''
def take_lock(path, tries=LOCK_TRIES, pause=LOCK_PAUSE, sleep=time.sleep):
    try:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        fd = os.open(path + '.lock', os.O_CREAT | os.O_RDWR, 420)
    except OSError:
        return None
    for _ in range(tries):
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
            return fd
        except OSError:
            sleep(pause)
    try:
        os.close(fd)
    except OSError:
        pass
    return None

def drop_lock(fd):
    try:
        fcntl.flock(fd, fcntl.LOCK_UN)
        os.close(fd)
    except OSError:
        pass

def take_stage_lock(path, home, root, task, tries, sleep):
    stage_file = os.path.basename(stagerun.path(home, root, task))
    return take_lock(os.path.join(os.path.dirname(path), stage_file), tries=tries, sleep=sleep)
'''

STAGE_FORMATTERS = r'''
def name_executor(note, model):
    m = NAMELESS_RE.match(note or '')
    if not m or not model:
        return note
    agent_type = m.group(1)
    effort = agent_type.rsplit('-', 1)[1] if '-' in agent_type else ''
    who = 'субагент ' + model + ('/' + effort if effort else '')
    return who + note[len('субагент'):]

def work_note(text, seconds):
    minutes = max(0, int(round(seconds / 60.0)))
    m = TURNS_RE.search(text or '')
    if not m:
        return 'минут %d' % minutes
    return 'ходов %s, минут %d' % (m.group(1), minutes)
'''

TASK_SYNC = r'''
def _sync_directory(name):
    fd = os.open(name, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)
'''

FUNCTIONS = (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef, ast.Lambda)
PATTERN_BINDINGS = (ast.MatchAs, ast.MatchStar, ast.MatchMapping) if hasattr(ast, "Match") else ()
DYNAMIC = {"exec", "eval", "globals", "locals", "vars", "__import__", "__builtins__", "setattr", "delattr"}
BUILTINS = frozenset(dir(builtins))


class Unsupported(Exception):
    pass


def require(condition, message):
    if not condition:
        raise Unsupported(message)


def shape(node):
    return None if node is None else ast.dump(node)


def expression(text):
    return ast.parse(text, mode="eval").body


def module_scope(nodes):
    for node in nodes:
        yield node
        if not isinstance(node, FUNCTIONS):
            yield from module_scope(ast.iter_child_nodes(node))


def binding(node, name):
    if isinstance(node, ast.Name):
        return node.id == name and isinstance(node.ctx, (ast.Store, ast.Del))
    if isinstance(node, ast.alias):
        return (node.asname or node.name.split(".")[0]) in (name, "*")
    return isinstance(node, (*FUNCTIONS, ast.ExceptHandler, *PATTERN_BINDINGS)) and (
        getattr(node, "name", None) == name or getattr(node, "rest", None) == name
    )


def stable(module, name, origin):
    return not any(node is not origin and binding(node, name) for node in module_scope(module.body)) and not any(
        isinstance(node, ast.Global) and name in node.names
        for node in ast.walk(module)
    )


def body_nodes(func):
    return func.body[1:] if ast.get_docstring(func) is not None else func.body


def check_functions(module, model, messages, stage_import="stagerun"):
    verified = {}
    for template in ast.parse(model).body:
        name = template.name
        for node in ast.walk(template):
            if isinstance(node, ast.Name) and node.id == "stagerun":
                node.id = stage_import
        message = messages.get(name, messages["default"])
        found = [node for node in module.body if isinstance(node, ast.FunctionDef) and node.name == template.name]
        require(len(found) == 1 and stable(module, template.name, found[0]), message)
        func = found[0]
        actual = copy.copy(func)
        actual.body = body_nodes(func)
        require(shape(actual) == shape(template), "%s (%s:%s)" % (message, func.name, func.lineno))
        verified[name] = func
    return verified


def stable_builtins(module, functions):
    builtins = {node.id for func in functions for node in ast.walk(func)
                if isinstance(node, ast.Name) and isinstance(node.ctx, ast.Load) and node.id in BUILTINS}
    for name in builtins:
        require(stable(module, name, None), "подменено встроенное имя %s" % name)


@cache
def import_references(module):
    parents = {child: parent for parent in ast.walk(module) for child in ast.iter_child_nodes(parent)}
    loads = [(node, parent) for node, parent in parents.items()
             if isinstance(node, ast.Name) and isinstance(node.ctx, ast.Load)]
    aliases = {}
    for statement in parents:
        if isinstance(statement, ast.Import):
            for item in statement.names:
                aliases.setdefault(item.name, set()).add(item.asname or item.name)
    return parents, loads, aliases


def import_origin(module, name, package, exported=None, environment_items=False):
    if exported is None:
        matches = [(stmt, item) for stmt in module.body if isinstance(stmt, ast.Import)
                   for item in stmt.names if item.name == package and (item.asname or item.name) == name]
    else:
        matches = [(stmt, item) for stmt in module.body if isinstance(stmt, ast.ImportFrom)
                   and stmt.level == 0 and stmt.module == package
                   for item in stmt.names if item.name == exported and (item.asname or item.name) == name]
    require(len(matches) == 1 and stable(module, name, matches[0][1]),
            "не подтверждён импорт %s" % package)
    parents, loads, aliases = import_references(module)
    names = {name} | aliases.get(package, set())
    for node, parent in loads:
        if node.id not in names:
            continue
        if exported is None:
            require(isinstance(parent, ast.Attribute) and not parent.attr.startswith("__"),
                    "импорт %s передаётся через неподтверждённую ссылку" % package)
        while isinstance(parent, (ast.Attribute, ast.Subscript)):
            # Writes to individual environment variables cannot replace os file APIs.
            environment_item = (environment_items and package == "os" and isinstance(parent, ast.Subscript)
                                and isinstance(parent.value, ast.Attribute) and parent.value.attr == "environ"
                                and parent.value.value is node)
            require(environment_item or not isinstance(parent.ctx, (ast.Store, ast.Del)),
                    "изменяется объект импортированного модуля %s" % package)
            parent = parents.get(parent)
    return matches[0][0]


def direct_bindings(module):
    for stmt in module.body:
        if not isinstance(stmt, ast.Assign) or len(stmt.targets) != 1:
            continue
        target = stmt.targets[0]
        if isinstance(target, ast.Name):
            yield target, stmt.value
        elif isinstance(target, ast.Tuple) and isinstance(stmt.value, ast.Tuple):
            yield from zip(target.elts, stmt.value.elts)


def constant_binding(module, name, expected):
    matches = [(target, value) for target, value in direct_bindings(module)
               if isinstance(target, ast.Name) and target.id == name]
    require(len(matches) == 1 and stable(module, name, matches[0][0])
            and shape(matches[0][1]) == shape(expression(expected)), "не подтверждено значение %s" % name)


def plain_source(source):
    module = ast.parse(source)
    for node in ast.walk(module):
        require(not (isinstance(node, ast.ImportFrom) and node.module == "sys" and
                     any(item.name in {"path", "modules", "meta_path", "path_hooks", "*"} for item in node.names)),
                "изменён способ получения пути и кеша импортов Python")
        require(not (isinstance(node, ast.Import) and any(item.name == "builtins" for item in node.names))
                and not (isinstance(node, ast.ImportFrom) and node.module == "builtins"),
                "не подтверждены встроенные операции Python")
        require(not (isinstance(node, ast.Name) and node.id in DYNAMIC)
                and not (isinstance(node, ast.Attribute) and
                         (node.attr.startswith("__") or isinstance(node.ctx, (ast.Store, ast.Del)))),
                "динамическое изменение связей Python")
    return module


def sibling_stage_import(caller, package, declaration):
    require(stable(caller, "__file__", None), "изменена основа пути импортируемого модуля этапов")
    aliases = [item for stmt in caller.body if isinstance(stmt, ast.Import)
               for item in stmt.names if item.name == package and stmt.lineno < declaration]
    require(len(aliases) == 1, "не подтверждён импорт %s до объявления" % package)
    local = aliases[0].asname or package
    stmt = import_origin(caller, local, package)
    prepend = shape(ast.parse("sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))").body[0])
    sys_aliases = {item.asname or "sys" for node in ast.walk(caller) if isinstance(node, ast.Import)
                   for item in node.names if item.name == "sys"}
    own_path = False
    for node in caller.body:
        if node is stmt:
            break
        changes = [child for child in module_scope([node]) if isinstance(child, ast.Attribute)
                   and isinstance(child.value, ast.Name) and child.value.id in sys_aliases
                   and child.attr in {"path", "modules", "meta_path", "path_hooks"}]
        require(not changes or shape(node) == prepend, "изменён путь поиска импортируемого модуля этапов")
        if changes:
            import_origin(caller, "sys", "sys")
            import_origin(caller, "os", "os")
            own_path = True
    require(own_path, "не подтверждён путь соседнего модуля этапов")
    return local


def function(module, name, signature, diagnostic):
    candidates = [stmt for stmt in module.body if isinstance(stmt, ast.FunctionDef) and stmt.name == name]
    require(len(candidates) == 1 and stable(module, name, candidates[0]), diagnostic)
    template = ast.parse(signature + "\n    pass").body[0]
    fn = candidates[0]
    require(shape(fn.args) == shape(template.args) and
            [shape(node) for node in fn.decorator_list] == [shape(node) for node in template.decorator_list],
            diagnostic)
    return fn


def call_name(node):
    if isinstance(node, ast.Name):
        return node.id
    if isinstance(node, ast.Attribute) and isinstance(node.value, ast.Name):
        return node.value.id + "." + node.attr
    return ""


def stage_log_message(message, fields):
    if isinstance(message, ast.Constant):
        return isinstance(message.value, str)
    if not (isinstance(message, ast.BinOp) and isinstance(message.op, ast.Mod)
            and isinstance(message.left, ast.Constant) and isinstance(message.left.value, str)):
        return False
    operands = message.right.elts if isinstance(message.right, ast.Tuple) else [message.right]
    if any(not isinstance(node, ast.Name) for node in operands) or tuple(node.id for node in operands) != fields:
        return False
    format_string = message.left.value.replace("%%", "")
    return format_string.count("%s") == len(operands) and "%" not in format_string.replace("%s", "")


def without_stage_log(statements, *fields):
    if not statements or not isinstance(statements[0], ast.Expr):
        return statements
    call = statements[0].value
    if not (isinstance(call, ast.Call) and call_name(call.func) == "log" and not call.keywords
            and len(call.args) == 5 and isinstance(call.args[2], ast.Constant)
            and isinstance(call.args[2].value, str)):
        return statements
    if [shape(call.args[i]) for i in (0, 1, 4)] != [shape(expression(name)) for name in ("session", "work", "env")]:
        return statements
    require(stage_log_message(call.args[3], fields), "не подтверждён формат журнала закрытия этапа")
    return statements[1:]


def same_nodes(nodes, pattern):
    return [shape(node) for node in nodes] == [shape(node) for node in ast.parse(pattern).body]


def require_parts(nodes, pattern, diagnostic):
    require(same_nodes(nodes, pattern), diagnostic)


def prepare_stage_arguments(statements, alias, diagnostic):
    assigned = set()
    calls = {"max", "float", "short_model", "transcript_model", "entry.get", "mark.get", alias + ".work_note"}
    for stmt in statements:
        require(isinstance(stmt, ast.Assign) and len(stmt.targets) == 1 and
                isinstance(stmt.targets[0], ast.Name), diagnostic)
        name = stmt.targets[0].id
        require(name in {"seconds", "extra", "model"} and name not in assigned, diagnostic)
        for node in ast.walk(stmt.value):
            if isinstance(node, ast.Call):
                require(call_name(node.func) in calls, diagnostic)
            elif isinstance(node, ast.Attribute):
                require(call_name(node) in calls, diagnostic)
            elif isinstance(node, ast.Name):
                require(node.id in {"entry", "mark", "done", alias} | assigned | calls, diagnostic)
            else:
                require(isinstance(node, (ast.Load, ast.Constant, ast.Subscript, ast.BinOp, ast.Sub,
                                          ast.BoolOp, ast.Or)), diagnostic)
        assigned.add(name)
    require({"extra", "model"} <= assigned, diagnostic)


def stage_caller(module, symbol, alias):
    diagnostic = "не подтверждён вызов закрытия этапа и его результат"
    fn = function(module, symbol, "def stage_close(entry, session, work, env):", diagnostic)
    body = body_nodes(fn)
    require(len(body) >= 7 and isinstance(body[-1], ast.Try), diagnostic)
    require_parts(body[:4], """
mark = entry["stage"]
home = MODULE.home_dir(env)
root, task, kind = mark["root"], mark["task"], mark["kind"]
done = entry["done"]
""".replace("MODULE", alias), diagnostic)
    prepare_stage_arguments(body[4:-1], alias, diagnostic)
    block = body[-1]
    require(not block.orelse and not block.finalbody and len(block.handlers) == 1, diagnostic)
    failure = block.handlers[0]
    require(shape(failure.type) == shape(expression("(OSError, ValueError)")), diagnostic)
    require_parts(without_stage_log(failure.body, "kind", "task", failure.name), "return False", diagnostic)
    success = list(block.body)
    if len(success) == 3:
        handoff = success.pop(0)
        require(isinstance(handoff, ast.If) and not handoff.orelse and
                not without_stage_log(handoff.body, "task") and shape(handoff.test) == shape(expression(
                    'mark.get("handoff") and taskstate.return_handoff(home, root, task, work, timeout=0)')),
                diagnostic)
    require(len(success) == 2 and isinstance(success[0], ast.If), diagnostic)
    close = success[0]
    require(not close.orelse and shape(close.test) == shape(expression(
        alias + ".close(home, root, task, kind, done, extra, work, model=model)")), diagnostic)
    require_parts(without_stage_log(close.body, "kind", "task", "extra"), "return True", diagnostic)
    require_parts(success[1:], """
return any(s["end"] and s["kind"] == kind and s["work"] == work
           for s in MODULE.load(MODULE.path(home, root, task))["stages"])
""".replace("MODULE", alias), diagnostic)
    return fn


def attached_caller(module, symbol, alias):
    diagnostic = "обновление реестра должно следовать за подтверждённым закрытием этапа"
    fn = function(module, symbol, "def finish_attached_stage(path, session, work, entry, env, now, sleep):", diagnostic)
    body = body_nodes(fn)
    require(len(body) == 5 and isinstance(body[-1], ast.Try), diagnostic)
    require_parts(body[:2], """
mark = entry.get("stage")
if not isinstance(mark, dict):
    return
""", diagnostic)
    lock = body[2]
    require(isinstance(lock, ast.Assign) and isinstance(lock.value, ast.Call) and len(lock.value.args) == 6, diagnostic)
    tries = lock.value.args[4]
    require(isinstance(tries, ast.Constant) and type(tries.value) is int and tries.value > 0, diagnostic)
    require_parts(body[2:4], """
lock = take_stage_lock(path, MODULE.home_dir(env), mark["root"], mark["task"], TRIES, sleep)
if lock is None:
    return
""".replace("MODULE", alias).replace("TRIES", str(tries.value)), diagnostic)
    block = body[-1]
    require(not block.handlers and not block.orelse, diagnostic)
    require_parts(block.finalbody, "drop_lock(lock)", diagnostic)
    edits = block.body
    require(len(edits) == 5 and isinstance(edits[3], ast.FunctionDef), diagnostic)
    require_parts(edits[:3], """
current = load_registry(path).get(work)
if (not current or current.get("state") != DONE or current.get("stage") != mark
        or "stage_done_transcript" not in current):
    return
if not stage_close(current, session, work, env):
    return
""", diagnostic)
    callback = edits[3]
    reserved = {"path", "session", "work", "entry", "env", "now", "sleep", "mark", "lock", "current",
                "dict", "isinstance", "DONE", "load_registry", "stage_close", "update",
                "take_stage_lock", "drop_lock", "log", alias}
    require(callback.name not in reserved, diagnostic)
    expected = ast.parse("""
def forget(agents):
    entry = agents.get(work)
    if entry and entry.get("state") == DONE and entry.get("done") == current["done"]:
        entry.pop("stage_done_transcript", None)
        entry.pop("stage_done_report", None)
""").body[0]
    expected.name = callback.name
    actual = copy.copy(callback)
    actual.body = body_nodes(callback)
    require(shape(actual) == shape(expected), diagnostic)
    require_parts(edits[4:], "update(path, session, %s, now, sleep)" % callback.name, diagnostic)
    return fn


def handoff_context(module, symbol):
    diagnostic = "маркер запуска должен меняться в нормальной ветви после yield"
    fn = function(module, symbol, """
@contextlib.contextmanager
def handoff_launch(home, root, task, run_id, owner, owns_lock):""", diagnostic)
    body = body_nodes(fn)
    require(len(body) == 1 and isinstance(body[0], ast.With), diagnostic)
    block = body[0]
    require(len(block.items) == 1 and
            shape(block.items[0].context_expr) == shape(expression("locked(home, root, task)")) and
            shape(block.items[0].optional_vars) == shape(ast.parse("data = None").body[0].targets[0]),
            diagnostic)
    steps = block.body
    require(len(steps) == 5 and isinstance(steps[2], ast.If), diagnostic)
    require_parts(steps[:2], """
run = data.get("run") or {}
handoff = data.get("handoff") or {}
""", diagnostic)
    guard = steps[2]
    require(not guard.orelse and len(guard.body) == 1 and shape(guard.test) == shape(expression(
        """data["stopped"] or handoff.get("cancelled") or run.get("id") != run_id
        or handoff.get("run") != run_id or run.get("pid") != owner
        or not run.get("handoff") or run["handoff"] != handoff.get("work")
        or not owns_lock()""".replace("\n", " "))), diagnostic)
    failure = guard.body[0]
    require(isinstance(failure, ast.Raise) and failure.cause is None and isinstance(failure.exc, ast.Call)
            and call_name(failure.exc.func) == "ValueError" and not failure.exc.keywords
            and len(failure.exc.args) == 1 and isinstance(failure.exc.args[0], ast.Constant)
            and isinstance(failure.exc.args[0].value, str), diagnostic)
    require_parts(steps[3:], """
yield
if run.pop("handoffPending", False):
    save(home, root, task, data)
""", diagnostic)
    return fn


def lines(functions):
    return sorted({node.lineno for func in functions for node in ast.walk(func) if hasattr(node, "lineno")})


def anchored_expression(func, line, text):
    expected = shape(expression(text))
    return any(isinstance(node, ast.expr) and getattr(node, "lineno", 0) == line
               and shape(node) == expected for node in ast.walk(func))


def tied_operation(request, write, reader, spec):
    actual, target, value, read = spec
    require(request["actual"] == actual and shape(expression(request["expression"])) == shape(expression(target))
            and shape(expression(request["target"])) == shape(expression(target))
            and shape(expression(request["value"])) == shape(expression(value)),
            "укажите фактический объект, выражение и значение операции записи")
    require(anchored_expression(write, request["write_line"], target),
            "write_at должен указывать на подтверждённую операцию записи")
    require(shape(expression(request["read"])) == shape(expression(read))
            and anchored_expression(reader, request["read_line"], read),
            "read_at должен указывать на чтение того же поля из той же записи")


def verify_stage(request, caller, attached):
    symbol = request["symbol"]
    stage_import = sibling_stage_import(caller, request["import"], request["declaration"])
    entry = stage_caller(caller, "stage_close" if attached else symbol, stage_import)
    caller_functions = [entry]
    for name in ("os", "json", "time", "re", "hookio"):
        import_origin(caller, name, name)
    caller_functions.extend(check_functions(caller, CALLER_HELPERS, {
        "default": "не подтверждена подготовка данных или журналирование закрытия этапа",
    }, stage_import).values())
    constant_binding(caller, "DIR_ENV", repr("DEVKIT_AGENT_WATCH_DIR"))
    constant_binding(caller, "TAIL", "256 * 1024")
    constant_binding(caller, "TEXT_LIMIT", "300")
    constant_binding(caller, "SUBAGENT_JOB", "hookio.SUBAGENT_JOB")
    if attached:
        constant_binding(caller, "DONE", repr("done"))
        constant_binding(caller, "LIFETIME", "24 * 60 * 60")
        constant_binding(caller, "LOCK_TRIES", "40")
        constant_binding(caller, "LOCK_PAUSE", "0.0125")
        import_origin(caller, "fcntl", "fcntl")
        entry = attached_caller(caller, symbol, stage_import)
        caller_functions.append(entry)
        caller_functions.extend(check_functions(caller, REGISTRY, {
            "default": "не подтверждено сохранение реестра того же получателя",
        }).values())
        caller_functions.extend(check_functions(caller, REGISTRY_LOCKS, {
            "default": "не подтверждён замок того же этапа или реестра",
        }, stage_import).values())
    require(entry.lineno == request["declaration"], "укажите объявление проверяемой функции")
    stable_builtins(caller, caller_functions)
    store = plain_source(request["destination"])
    for name in ("os", "time", "re"):
        import_origin(store, name, name)
    constant_binding(store, "NAMELESS_RE", r're.compile(r"^субагент по определению (\S+?)(?=,|$)")')
    constant_binding(store, "TURNS_RE", r're.compile(r"ходов (\d+)")')
    constant_binding(store, "STAMP", repr("%Y-%m-%dT%H:%M:%S"))
    store_functions = check_functions(store, STAGE_STORE, {
        "default": "не подтверждён общий путь файла этапов",
        "close": "нужно сохранить выбранный этап после записи его конца и вернуть результат",
        "dump": "записанное поле конца должно сериализоваться в ту же позицию, из которой его читает load",
        "load": "чтение должно загружать конец выбранного этапа из файла записи",
        "save": "не подтверждены путь, получатель или содержимое записи этапов",
    })
    store_functions.update(check_functions(store, STAGE_FORMATTERS, {
        "default": "не подтверждена подготовка текста записываемого этапа",
    }))
    stable_builtins(store, store_functions.values())
    tied_operation(request, store_functions["save"], store_functions["load"],
                   ("stages", "f.write(dump(task, root, rec['stages']))",
                    "dump(task, root, rec['stages'])", "parts[4]"))
    return {"object_word": "stage", "entry_lines": lines(caller_functions),
            "state_lines": lines(store_functions.values())}


def verify_context_exit(request, module):
    for name in ("contextlib", "fcntl", "hashlib", "json", "os", "re", "tempfile", "time"):
        import_origin(module, name, name)
    import_origin(module, "Path", "pathlib", "Path")
    funcs = check_functions(module, TASK_STATE, {
        "default": "не подтверждён путь к тому же состоянию задачи",
        "locked": "контекстный менеджер должен передавать прочитанное состояние задачи",
        "save": "не подтверждены получатель, данные или порядок сохранения состояния",
        "read": "не подтверждено чтение из пути, в который пишется состояние",
        "_read_file": "не подтверждена загрузка содержимого записанного файла",
    })
    funcs.update(check_functions(module, TASK_SYNC, {
        "default": "не подтверждено завершение сохранения файла состояния",
    }))
    funcs["handoff_launch"] = handoff_context(module, request["symbol"])
    require(funcs["handoff_launch"].lineno == request["declaration"], "укажите объявление контекстного менеджера")
    stable_builtins(module, funcs.values())
    tied_operation(request, funcs["handoff_launch"], funcs["read"],
                   ("handoffPending", "run.pop('handoffPending', False)",
                    "'handoffPending'", "_read_file(path(home, root, task))"))
    return {"object_word": "handoff", "state_lines": lines(funcs.values())}


` + pythonPathFixtureAST + pythonPathOperationAST + `

def verify(request):
    if request["kind"] == "path_operation":
        return verify_path_operation(request, ast.parse(request["source"]))
    if request["kind"] == "path_fixture":
        return verify_path_fixture(request, fixture_source(request["source"]))
    module = plain_source(request["source"])
    if request["kind"] == "context_exit":
        return verify_context_exit(request, module)
    return verify_stage(request, module, request["kind"] == "attached_stage")


try:
    reply = verify(json.load(sys.stdin))
except Unsupported as error:
    reply = {"error": str(error)}
except (SyntaxError, ValueError) as error:
    reply = {"error": "ошибка разбора выражения Python: %s" % error}
print(json.dumps(reply))
`
