package reviewaudit

const nameProcessPythonAST = `"""Parse the Python program supplied to the verified child. Never execute it."""
import ast
import json
import sys

def eq(node, expression):
    parsed = ast.parse(expression, mode='eval').body
    return ast.dump(node) == ast.dump(parsed)

def target_is(node, expression):
    parsed = ast.parse(expression + ' = None').body[0].targets[0]
    return ast.dump(node) == ast.dump(parsed)

def named_assignment(node):
    if isinstance(node, ast.Assign) and len(node.targets) == 1 and isinstance(node.targets[0], ast.Name):
        return node.targets[0].id, node.value
    return None, None

def named_call(node, arity):
    if isinstance(node, ast.Call) and isinstance(node.func, ast.Name) and len(node.args) == arity and not node.keywords:
        return node.func.id
    return None

def attribute_call(node, attribute):
    return isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute) and node.func.attr == attribute

def properties(node):
    if not isinstance(node, ast.Dict):
        return {}
    result = {}
    for key, value in zip(node.keys, node.values):
        if not isinstance(key, ast.Constant) or not isinstance(key.value, str) or key.value in result:
            return {}
        result[key.value] = value
    return result

def definition(tree, name, arguments):
    matches = [node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == name]
    if len(matches) != 1:
        return None
    result = matches[0]
    params = result.args
    if (len(params.args) != arguments or params.posonlyargs or params.kwonlyargs or params.vararg or
        params.kwarg or result.decorator_list):
        return None
    return result

def dispatch(loop, request):
    raw = loop.target.id
    if loop.orelse or len(loop.body) != 7:
        return None
    strip, empty, decode, id_read, method_read, param_read, branch = loop.body
    name, value = named_assignment(strip)
    if name != raw or not eq(value, f'{raw}.strip()') or not isinstance(empty, ast.If) or empty.orelse or not eq(empty.test, f'not {raw}'):
        return None
    if len(empty.body) != 1 or not isinstance(empty.body[0], ast.Continue):
        return None
    message, value = named_assignment(decode)
    request_id, id_value = named_assignment(id_read)
    method, method_value = named_assignment(method_read)
    params, param_value = named_assignment(param_read)
    if None in (message, request_id, method, params) or len({raw, message, request_id, method, params}) != 5:
        return None
    if not (eq(value, f'json.loads({raw})') and eq(id_value, f'{message}.get("id")') and
            eq(method_value, f'{message}.get({request["method_key"]!r}, "")') and
            eq(param_value, f'{message}.get({request["params_key"]!r}) or {{}}')):
        return None
    methods = set()
    selected = None
    while isinstance(branch, ast.If):
        test = branch.test
        if (not isinstance(test, ast.Compare) or not eq(test.left, method) or len(test.ops) != 1 or
            not isinstance(test.ops[0], ast.Eq) or not isinstance(test.comparators[0], ast.Constant)):
            return None
        choice = test.comparators[0].value
        if not isinstance(choice, str) or choice in methods:
            return None
        methods.add(choice)
        if choice == request["method"]:
            selected = branch.body
        branch = branch.orelse[0] if len(branch.orelse) == 1 else None
    return (request_id, params, selected) if selected is not None else None

def serializer(tree, name, history_path):
    writer = definition(tree, name, 3)
    if writer is None or len(writer.body) != 9:
        return False
    source = writer.args.args[1].arg
    text, conversion = named_assignment(writer.body[0])
    item, item_value = named_assignment(writer.body[1])
    fields = properties(item_value)
    if text is None or item is None or "text" not in fields or not eq(fields["text"], text):
        return False
    if not eq(conversion, f'json.dumps({source}, ensure_ascii=False) if isinstance({source}, dict) else {source}'):
        return False
    history, append, save = writer.body[4:7]
    turns, history_value = named_assignment(history)
    if turns is None or not isinstance(history_value, ast.ListComp) or not isinstance(append, ast.Expr):
        return False
    store = append.value
    stored = properties(store.args[0]) if attribute_call(store, 'append') and len(store.args) == 1 and eq(store.func.value, turns) else {}
    items = stored.get('items')
    if not isinstance(items, ast.BinOp) or not isinstance(items.op, ast.Add) or not eq(items.right, f'[{item}]'):
        return False
    if not isinstance(save, ast.With) or len(save.items) != 1 or len(save.body) != 1 or not isinstance(save.body[0], ast.Expr):
        return False
    file = save.items[0].optional_vars
    if not isinstance(file, ast.Name) or not eq(save.items[0].context_expr, f'open({history_path!r}, "w")'):
        return False
    ret = writer.body[-1]
    return (eq(save.body[0].value, f'json.dump({turns}, {file.id})') and isinstance(ret, ast.Return) and
            eq(ret.value, text) and sum(isinstance(n, ast.Return) for n in ast.walk(writer)) == 1)

def emitter(tree, name):
    writer = definition(tree, name, 1)
    if writer is None or len(writer.body) != 2 or not all(isinstance(stmt, ast.Expr) for stmt in writer.body):
        return False
    obj = writer.args.args[0].arg
    return (eq(writer.body[0].value, f'sys.stdout.write(json.dumps({obj}, ensure_ascii=False) + "\\n")') and
            eq(writer.body[1].value, 'sys.stdout.flush()'))

def receipt(tree, branch, request_id, params, request):
    if len(branch) != 6:
        return False
    keep_node, keep_guard, record_node, final_guard, notification, emit = branch
    keep, keep_input = named_assignment(keep_node)
    result, record = named_assignment(record_node)
    keep_key, final_key = request["keep_key"], request["final_key"]
    if keep is None or result is None or not eq(keep_input, f'bool({params}.get({keep_key!r}))') or not eq(record, f'{{{keep_key!r}: {keep}}}'):
        return False
    if not isinstance(keep_guard, ast.If) or not eq(keep_guard.test, f'not {keep}') or keep_guard.orelse:
        return False
    if not isinstance(final_guard, ast.If) or final_guard.orelse or not eq(final_guard.test, f'{final_key!r} in {params}'):
        return False
    if len(final_guard.body) not in (3, 4):
        return False
    (final, final_input), (written, call) = map(named_assignment, final_guard.body[:2])
    save = named_call(call, 3)
    bind = final_guard.body[2]
    key = f'{result}[{final_key!r}]'
    if (final is None or written is None or save is None or not eq(final_input, f'{params}[{final_key!r}]') or
        not eq(call.args[1], final) or not serializer(tree, save, request["history_path"]) or not isinstance(bind, ast.Assign) or
        len(bind.targets) != 1 or not target_is(bind.targets[0], key) or
        not eq(bind.value, f'json.loads({written}) if isinstance({final}, dict) else {written}')):
        return False
    if len(final_guard.body) == 4:
        control = final_guard.body[3]
        if not isinstance(control, ast.If) or control.orelse or len(control.body) != 1:
            return False
        cond = control.test
        if not isinstance(cond, ast.BoolOp) or not isinstance(cond.op, ast.And) or len(cond.values) != 2:
            return False
        mode = cond.values[0]
        if (not isinstance(mode, ast.Compare) or len(mode.ops) != 1 or not isinstance(mode.ops[0], ast.Eq) or
            named_call(mode.left, 0) is None or not eq(mode.comparators[0], repr(request["control_mode"])) or
            not eq(cond.values[1], f'isinstance({key}, dict)')):
            return False
        mode_fn = definition(tree, mode.left.func.id, 0)
        if mode_fn is None or len(mode_fn.body) != 1 or not isinstance(mode_fn.body[0], ast.Try):
            return False
        mode_try = mode_fn.body[0]
        expr = f'open(os.path.join(os.getcwd(), {request["mode_path"]!r})).read().strip()'
        if len(mode_try.body) != 1 or not isinstance(mode_try.body[0], ast.Return) or not eq(mode_try.body[0].value, expr):
            return False
        altered = control.body[0]
        if (not isinstance(altered, ast.Assign) or len(altered.targets) != 1 or
            not target_is(altered.targets[0], f'{key}[{request["text_key"]!r}]') or not isinstance(altered.value, ast.Constant)):
            return False
    if not isinstance(notification, ast.If) or not isinstance(emit, ast.Expr) or named_call(emit.value, 1) is None:
        return False
    for block in (keep_guard, notification):
        for node in ast.walk(block):
            if isinstance(node, ast.Name) and (node.id == result or
               isinstance(node.ctx, (ast.Store, ast.Del)) and node.id in (request_id, params, keep)):
                return False
            if isinstance(node, ast.Subscript) and isinstance(node.ctx, ast.Store) and eq(node.value, result):
                return False
            if isinstance(node, (ast.Return, ast.Break, ast.Continue, ast.Raise)):
                return False
    return (eq(emit.value.args[0], f'{{"id": {request_id}, "result": {result}}}') and
            emitter(tree, emit.value.func.id))

def check(request):
    tree = ast.parse(request["source"])
    imports = {alias.name for node in tree.body if isinstance(node, ast.Import) for alias in node.names if alias.asname is None}
    if not {'sys', 'json'} <= imports:
        return False
    for node in ast.walk(tree):
        if isinstance(node, ast.Name) and isinstance(node.ctx, (ast.Del, ast.Store)) and node.id in {'json', 'sys', 'bool', 'isinstance'}:
            return False
    loops = [node for node in tree.body if isinstance(node, ast.For) and isinstance(node.target, ast.Name) and eq(node.iter, 'sys.stdin')]
    if len(loops) != 1:
        return False
    wire = dispatch(loops[0], request)
    return wire is not None and receipt(tree, wire[2], wire[0], wire[1], request)

request = json.load(sys.stdin)
print(json.dumps(check(request)))
`
