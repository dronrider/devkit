package reviewaudit

const pythonPathFixtureAST = `
def fixture_one(items, diagnostic):
    found = list(items)
    require(len(found) == 1, diagnostic)
    return found[0]


def fixture_source(text):
    tree = ast.parse(text)
    require(all(isinstance(n, (ast.Import, ast.ImportFrom, ast.ClassDef, ast.FunctionDef)) or
                isinstance(n, ast.Expr) and isinstance(n.value, ast.Constant) and isinstance(n.value.value, str)
                for n in tree.body), "исполняемый код при импорте модуля не поддерживается")
    for n in ast.walk(tree):
        if isinstance(n, ast.Name):
            require(n.id not in DYNAMIC, "динамическое изменение связей Python")
        if isinstance(n, ast.ImportFrom):
            require(all(a.name != "*" for a in n.names), "импорт * не поддерживается")
        if isinstance(n, ast.Attribute):
            require(not n.attr.startswith("__"), "динамический доступ к атрибуту Python")
    for cls in (n for n in tree.body if isinstance(n, ast.ClassDef)):
        require(all(isinstance(statement, ast.FunctionDef) or isinstance(statement, ast.Expr) and
                    isinstance(statement.value, ast.Constant) and isinstance(statement.value.value, str)
                    for statement in cls.body), "исполняемый код при определении класса не поддерживается")
    return tree


def fixture_module_name(node):
    if isinstance(node, ast.Name):
        return node.id
    if isinstance(node, ast.Attribute):
        return fixture_module_name(node.value) + "." + node.attr
    return ""


def fixture_module_import(tree, name):
    item = fixture_one((a for stmt in tree.body if isinstance(stmt, ast.Import) for a in stmt.names
                        if (a.asname or a.name) == name and a.name == name), "не установлен прямой импорт")
    require(stable(tree, name, item), "имя импортируемого модуля изменилось")
    for node in ast.walk(tree):
        if isinstance(node, ast.Attribute) and isinstance(node.ctx, (ast.Store, ast.Del)):
            require(fixture_module_name(node).split(".")[0] != name, "изменён атрибут импортированного модуля")


def fixture_name(node, name):
    return isinstance(node, ast.Name) and node.id == name


def fixture_path(node, root, arguments):
    if isinstance(node, ast.Name) and node.id in arguments:
        return fixture_path(arguments[node.id], root, {})
    if shape(node) == shape(root):
        return (None,)
    if isinstance(node, ast.Constant) and isinstance(node.value, str):
        return (node.value,)
    if isinstance(node, ast.BinOp):
        left = fixture_path(node.left, root, arguments)
        right = fixture_path(node.right, root, arguments)
        if isinstance(node.op, ast.Div) and left[:1] == (None,) and len(right) == 1 and right[0] is not None:
            return left + right
        if isinstance(node.op, ast.Add) and len(left) == len(right) == 1 and None not in left + right:
            return (left[0] + right[0],)
    raise Unsupported("выражение пути фикстуры неоднозначно")


def fixture_stmt_assignment(body, name):
    return fixture_one((s for s in body if isinstance(s, ast.Assign) and len(s.targets) == 1
                        and fixture_name(s.targets[0], name)), "не установлено происхождение пути")


def fixture_attr(node, attr):
    return isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute) and node.func.attr == attr


def fixture_owners(fn, node):
    parents = {child: parent for parent in ast.walk(fn) for child in ast.iter_child_nodes(parent)}
    while node is not fn:
        node = parents[node]
        yield node


def fixture_writes_name(fn, name):
    return [n for n in ast.walk(fn) if fixture_name(n, name) and isinstance(n.ctx, (ast.Store, ast.Del))]


def verify_path_fixture(req, caller):
    module = fixture_source(req["destination"])
    test_class, fn = fixture_one(((c, f) for c in caller.body if isinstance(c, ast.ClassDef)
                                 for f in c.body if isinstance(f, ast.FunctionDef) and f.lineno == req["declaration"]
                                 and f.name == req["symbol"]), "не найден тест указанного класса")
    require(not fn.decorator_list and len(fn.args.args) == 1 and len(test_class.bases) == 1 and
            shape(test_class.bases[0]) == shape(expression("unittest.TestCase")), "не подтверждён вход unittest")
    require(not test_class.decorator_list and not any(isinstance(f, ast.FunctionDef) and
            (f.name.startswith("__") or f.name in {"assertEqual", "subTest", "run"}) for f in test_class.body),
            "заменён механизм запуска теста")
    import_origin(caller, "unittest", "unittest")
    fixture_module_import(caller, req["import"])
    write, root, path = fixture_writer(req, caller, test_class, fn)
    invoke, checked = fixture_consumer(req, caller, fn, write)
    reader = fixture_one((f for f in module.body if isinstance(f, ast.FunctionDef) and f.name == invoke.func.attr),
                         "не найден вызываемый потребитель")
    require(stable(module, reader.name, reader) and not reader.decorator_list and
            not reader.args.vararg and not reader.args.kwarg and not reader.args.kwonlyargs and
            len(reader.args.posonlyargs + reader.args.args) == len(invoke.args),
            "подменена функция чтения или её аргументы")
    require(all(isinstance(arg, (ast.Name, ast.Constant)) or shape(arg) == shape(root) for arg in invoke.args),
            "вычисляемый аргумент чтения не поддерживается")
    require(not any(isinstance(n, (ast.Yield, ast.YieldFrom)) for n in ast.walk(reader)),
            "вызов только создаёт генератор чтения")
    context, read = fixture_readback(req, reader, invoke, root, path)
    return {"entry_lines":[write.lineno, checked.lineno],
            "state_lines":[context.lineno, read.lineno], "object_word":req["actual"]}


def fixture_writer(req, caller, test_class, fn):
    receiver = fn.args.args[0].arg
    write = fixture_one((stmt for stmt in ast.walk(fn) if isinstance(stmt, ast.Expr)
                         and stmt.lineno == req["write_line"] and fixture_attr(stmt.value, "write_text")),
                        "write_at должен указывать на вызов Path.write_text")
    call = write.value
    require(isinstance(call.func.value, ast.Name) and len(call.args) == 1 and not call.keywords and
            call.func.value.id == req["actual"] and shape(call) == shape(expression(req["target"])) and
            shape(call) == shape(expression(req["expression"])) and shape(call.args[0]) == shape(expression(req["value"])),
            "не совпали файл или переданное в write_text значение")
    filename = call.func.value.id
    assign = fixture_stmt_assignment(fn.body, filename)
    require(not any(isinstance(n, (ast.Return, ast.Raise, ast.Break, ast.Continue, ast.Assert)) and
                    n.lineno < write.lineno for n in module_scope(fn.body)),
            "путь к записи может завершиться до write_text")
    require(assign.lineno < write.lineno and len(fixture_writes_name(fn, filename)) == 1,
            "путь фикстуры должен сохраняться до чтения")
    root = assign.value
    while isinstance(root, ast.BinOp) and isinstance(root.op, ast.Div):
        root = root.left
    require(isinstance(root, ast.Attribute) and fixture_name(root.value, receiver), "не установлен исходный путь теста")
    setup = fixture_one((s for s in test_class.body if isinstance(s, ast.FunctionDef) and s.name == "setUp"),
                        "требуется подготовка pathlib.Path в setUp")
    base = fixture_one((s for s in setup.body if isinstance(s, ast.Assign) and len(s.targets) == 1
                        and isinstance(s.targets[0], ast.Attribute) and s.targets[0].attr == root.attr and
                        fixture_name(s.targets[0].value, receiver)), "не установлен pathlib.Path в setUp")
    source = base.value
    while isinstance(source, ast.BinOp) and isinstance(source.op, ast.Div) and isinstance(source.right, ast.Constant) and isinstance(source.right.value, str):
        source = source.left
    require(isinstance(source, ast.Call) and isinstance(source.func, ast.Name), "корень не получен через pathlib.Path")
    import_origin(caller, source.func.id, "pathlib", "Path")
    require(sum(1 for n in ast.walk(setup) if isinstance(n, ast.Attribute) and
                n.attr == root.attr and fixture_name(n.value, receiver) and isinstance(n.ctx,(ast.Store,ast.Del))) == 1,
            "путь в setUp перепривязан")
    require(len(fixture_writes_name(fn, receiver)) == 0 and
            not any(isinstance(n, ast.Attribute) and isinstance(n.ctx, (ast.Store, ast.Del)) and
                    n.attr == root.attr and fixture_name(n.value, receiver) for n in ast.walk(fn)),
            "тест перепривязывает корень фикстуры")
    require(not fixture_writes_name(setup, source.func.id) and not setup.decorator_list and
            setup.args.args and setup.args.args[0].arg == receiver, "тип pathlib.Path подменён в setUp")
    return write, root, fixture_path(assign.value, root, {})



def fixture_consumer(req, caller, fn, write):
    receiver = fn.args.args[0].arg
    filename = req["actual"]
    blocks = list(fixture_owners(fn, write))
    require(all(isinstance(b, (ast.For, ast.With, ast.FunctionDef)) for b in blocks) and
            all(write in b.body or any(inner in b.body for inner in blocks if inner is not b) for b in blocks),
            "запись должна лежать в теле теста или его сценария")
    block = blocks[0].body
    following = block[block.index(write)+1:]
    if following and isinstance(following[0], ast.Expr) and isinstance(following[0].value, ast.Call) and call_name(following[0].value.func) == "os.utime":
        import_origin(caller, "os", "os")
        require(len(following[0].value.args) == 2 and fixture_name(following[0].value.args[0], filename),
                "изменено время другого файла")
        timestamp = following[0].value.args[1]
        require(isinstance(timestamp,ast.Tuple) and len(timestamp.elts) == 2 and not following[0].value.keywords and
                all(fixture_attr(e,"timestamp") and isinstance(e.func.value,ast.Name) and
                    not e.args and not e.keywords for e in timestamp.elts), "неизвестная операция в os.utime")
        following = following[1:]
    require(following and isinstance(following[0], ast.Expr) and fixture_attr(following[0].value, "assertEqual") and
            fixture_name(following[0].value.func.value, receiver) and len(following[0].value.args) == 2,
            "после записи требуется проверка результата чтения")
    invoke = following[0].value.args[0]
    require(isinstance(invoke, ast.Call) and isinstance(invoke.func, ast.Attribute) and
            fixture_name(invoke.func.value, req["import"]) and not invoke.keywords,
            "не подтверждён вызов соседнего модуля")
    require(not any(isinstance(n, ast.Attribute) and isinstance(n.ctx, (ast.Store, ast.Del))
                    for n in module_scope(fn.body)), "тест изменяет привязку атрибута")
    require(not fixture_writes_name(fn, req["import"]), "модуль чтения подменён в тесте")
    for owner in blocks:
        if isinstance(owner, ast.For):
            require(isinstance(owner.iter, (ast.Tuple, ast.List)) and owner.iter.elts,
                    "не подтверждён вход в цикл примеров")
        if isinstance(owner, ast.With):
            require(len(owner.items) == 1, "неоднозначный контекст выполнения теста")
            call = owner.items[0].context_expr
            subtest = fixture_attr(call, "subTest") and fixture_name(call.func.value, receiver)
            patch = isinstance(call, ast.Call) and fixture_module_name(call.func) == "mock.patch.object"
            require(subtest or patch, "неподдерживаемый контекст теста")
            if patch:
                import_origin(caller, "mock", "unittest", "mock")
                require(len(call.args) == 3 and not call.keywords and fixture_name(call.args[0], req["import"])
                        and isinstance(call.args[1], ast.Constant) and isinstance(call.args[1].value, str)
                        and call.args[1].value != invoke.func.attr and isinstance(call.args[2], ast.Name),
                        "подменена функция чтения или её модуль")
    return invoke, following[0]


def fixture_readback(req, reader, invoke, root, written_path):
    args = {p.arg: v for p,v in zip(reader.args.posonlyargs + reader.args.args, invoke.args)}
    read = fixture_one((n for n in ast.walk(reader) if fixture_attr(n, "read") and n.lineno == req["read_line"] and
                        shape(n) == shape(expression(req["read"]))), "read_at не указывает на заявленное чтение")
    ancestors = list(fixture_owners(reader, read))
    context = fixture_one((n for n in ancestors if isinstance(n, ast.With)), "чтение должно использовать открытый файл")
    require(len(context.items) == 1 and isinstance(context.items[0].optional_vars, ast.Name), "не установлен открытый файл")
    item = context.items[0]
    opened = item.context_expr
    require(fixture_attr(opened, "open") and not opened.keywords and len(opened.args) <= 1 and
            (not opened.args or isinstance(opened.args[0], ast.Constant) and opened.args[0].value in {"r","rb"}) and
            fixture_name(read.func.value, item.optional_vars.id) and len(fixture_writes_name(reader, item.optional_vars.id)) == 1,
            "чтение использует другой файл или режим")
    require(all(isinstance(b, (ast.Try, ast.FunctionDef)) for b in fixture_owners(reader, context)),
            "открытие файла должно быть прямым действием потребителя")
    for outer in fixture_owners(reader,context):
        if isinstance(outer,ast.Try):
            require(context in outer.body, "чтение расположено в обработчике отказа")
        require(not any(isinstance(s,(ast.Return,ast.Raise)) and s.lineno < context.lineno for s in outer.body),
                "потребитель завершился до открытия файла")
    require(not any(isinstance(s,(ast.Return,ast.Raise)) and s.lineno < read.lineno for s in context.body),
            "потребитель завершился до чтения файла")
    components = [n.id for n in ast.walk(opened.func.value) if isinstance(n, ast.Name)]
    require(all(k in args and not fixture_writes_name(reader,k) for k in components) and
            written_path == fixture_path(opened.func.value, root, args), "пути записи и чтения различаются")
    require(any(n in context.body and isinstance(n, (ast.Assign, ast.Return, ast.Expr)) for n in ancestors),
            "чтение должно быть прямым действием открытого блока")
    return context, read
`
