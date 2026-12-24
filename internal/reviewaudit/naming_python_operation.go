package reviewaudit

const pythonPathOperationAST = `

def fixture_marker(module, caller):
    import_origin(caller, "loadmark", "loadmark")
    for name in ("functools", "unittest"):
        import_origin(module, name, name)
    check_functions(module, r'''
def wall_clock(fn):
    @functools.wraps(fn)
    def wrapper(*args, **kwargs):
        try:
            return fn(*args, **kwargs)
        except unittest.SkipTest:
            raise
        except Exception as exc:
            raise WallClockFailure("%s\n%s" % (exc, MARK)) from exc
    return wrapper
''', {"default": "не подтверждён декоратор wall_clock"})


def fixture_test_decorators(req, module, fn):
    for decorator in fn.decorator_list:
        if shape(decorator) == shape(expression("loadmark.wall_clock")):
            fixture_marker(ast.parse(req["destination"]), module)
            continue
        require(isinstance(decorator, ast.Call) and fixture_module_name(decorator.func) == "mock.patch.object"
                and len(decorator.args) == 2 and isinstance(decorator.args[1], ast.Constant)
                and isinstance(decorator.args[1].value, str), "не подтверждён декоратор теста")
        target, field = decorator.args
        require(fixture_module_name(target) == "devkitctl" or
                (fixture_module_name(target), field.value) in {
                    ("devkitctl.os", "geteuid"), ("devkitctl.sys.stdin", "isatty"),
                    ("devkitctl.subprocess", "run")}, "декоратор заменяет операцию фикстуры")
        require(all(k.arg == "return_value" and all(isinstance(n, (ast.Expr, ast.Constant, ast.Tuple, ast.List, ast.Load))
                    for n in ast.walk(k.value)) for k in decorator.keywords), "не подтверждены параметры mock.patch")
        import_origin(module, "mock", "unittest", "mock")


def verify_path_operation(req, module):
    declaration = (req["symbol"], req["declaration"])
    owner, test = fixture_one(((cls, fn) for cls in module.body if isinstance(cls, ast.ClassDef)
                              for fn in cls.body if isinstance(fn, ast.FunctionDef) and fn.name.startswith("test_")
                              and any(getattr(stmt, "lineno", 0) == req["write_line"] for stmt in ast.walk(fn))
                              and declaration in ((fn.name, fn.lineno), (cls.name, cls.lineno))), "не найден тест записи")
    require(not owner.keywords and not owner.decorator_list and len(owner.bases) == 1 and
            shape(owner.bases[0]) == shape(expression("unittest.TestCase")) and
            sum(isinstance(n, ast.ClassDef) and n.name == owner.name for n in module.body) == 1 and
            stable(module, owner.name, owner), "не подтверждён класс unittest")
    require(all(isinstance(member, ast.FunctionDef) and member.name.startswith("test_")
                for member in owner.body) and len({member.name for member in owner.body}) == len(owner.body),
            "заменён механизм запуска теста")
    require(test.args.args and not any(isinstance(n, (ast.Yield, ast.YieldFrom))
                                      for n in ast.walk(test)), "не определён обычный вход unittest")
    require(not any(isinstance(n, ast.Attribute) and isinstance(n.ctx, (ast.Store, ast.Del))
                    and fixture_name(n.value, owner.name) for n in module_scope(module.body)),
            "метод теста перепривязан")
    fixture_test_decorators(req, module, test)
    for name in ("unittest", "tempfile"):
        import_origin(module, name, name)
    import_origin(module, "Path", "pathlib", "Path")
    for name in ("unittest", "tempfile", "Path", "os", "stat"):
        require(not any(isinstance(arg, ast.arg) and arg.arg == name or binding(arg, name)
                        for arg in ast.walk(test)), "импорт перекрыт в тесте")

    statements = body_nodes(test)
    require(statements and isinstance(statements[0], ast.With) and len(statements[0].items) == 1,
            "запись должна быть внутри первого временного каталога теста")
    block = statements[0]
    context = block.items[0]
    require(shape(context.context_expr) == shape(expression("tempfile.TemporaryDirectory()")) and
            isinstance(context.optional_vars, ast.Name), "не подтверждён временный каталог")
    temp, target = context.optional_vars.id, req["actual"]
    require(temp != target and target.isidentifier(), "укажите имя пути внутри временного каталога")
    path_binding = block.body[0]
    require(isinstance(path_binding, ast.Assign) and len(path_binding.targets) == 1 and
            fixture_name(path_binding.targets[0], target), "путь должен быть задан первой операцией временного каталога")
    path_expr = path_binding.value
    require(isinstance(path_expr, ast.BinOp) and isinstance(path_expr.op, ast.Div) and
            shape(path_expr.left) in {shape(expression(f"Path({temp})")),
                                      shape(expression(f"Path({temp}).resolve()"))} and
            isinstance(path_expr.right, ast.Constant) and isinstance(path_expr.right.value, str) and
            path_expr.right.value not in {"", ".", ".."} and "/" not in path_expr.right.value,
            "не подтверждён путь внутри временного каталога")
    require(all(len(fixture_writes_name(test, name)) == 1 for name in (target, temp)),
            "путь временной фикстуры перепривязан")

    # Immediately after binding the path, only a literal payload assignment
    # may precede the write. Readback must be the next statement.
    remainder = block.body[1:]
    literal = None
    if remainder and isinstance(remainder[0], ast.Assign):
        assigned, *remainder = remainder
        require(len(assigned.targets) == 1 and isinstance(assigned.targets[0], ast.Name) and
                isinstance(assigned.value, ast.Constant) and isinstance(assigned.value.value, str),
                "перед записью допускается только присваивание строки содержимого")
        literal = assigned.targets[0].id
        require(len(fixture_writes_name(test, literal)) == 1, "содержимое фикстуры перепривязано")
    require(len(remainder) >= 2 and isinstance(remainder[0], ast.Expr) and
            isinstance(remainder[1], ast.Expr) and remainder[0].lineno == req["write_line"] and
            remainder[1].lineno == req["read_line"], "укажите соседние запись и чтение временной фикстуры")
    writer, assertion = remainder[0].value, remainder[1].value
    write_shape = shape(writer)
    require(write_shape == shape(expression(req["expression"])) == shape(expression(req["target"])),
            "выражение не совпало с операцией записи")
    receiver = test.args.args[0].arg
    operations = [
        (f"{target}.mkdir()", f"{target}.is_dir()", "assertTrue", None, None),
        (f"os.mkfifo({target})", f"stat.S_ISFIFO({target}.lstat().st_mode)", "assertTrue", None, "os stat"),
        (f"{target}.symlink_to({target}.name)", f"os.readlink({target})", "assertEqual", f"{target}.name", "os"),
    ]
    if literal is not None:
        operations.append((f"{target}.write_text({literal}, encoding='utf-8')",
                           f"{target}.read_text(encoding='utf-8')", "assertEqual", literal, None))
    operation, read, check, value, packages = fixture_one((op for op in operations if write_shape == shape(expression(op[0]))),
                                                          "не подтверждена операция записи в связанный путь")
    require(shape(expression(req["value"])) == shape(expression(value or operation)), "не подтверждено значение операции")
    checked = f"{receiver}.{check}({read}" + (f", {value}" if value else "") + ")"
    require(shape(assertion) == shape(expression(checked)) and shape(expression(req["read"])) == shape(expression(read)),
            "чтение должно проверять тот же объект и записанное содержимое")
    for package in (packages or "").split():
        import_origin(module, package, package, environment_items=package == "os")
    return {"object_word": target, "entry_lines": [owner.lineno, test.lineno, path_binding.lineno]}
`
