package reviewaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ObserveManagedGo evaluates straight-line string producers and guarded
// string assignments in fresh in-memory state. The accepted expressions have
// no host operations. Other targets remain open for an independent observer.
func ObserveManagedGo(ctx context.Context, root, standards, task, commit string, targets []RuntimeTarget) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scope, err := readRuntimeScopeWithStandards(root, task, standards)
	if err != nil {
		return nil, err
	}
	if err := matchRuntimeAssignment(scope, commit, targets); err != nil {
		return nil, err
	}
	files, err := os.OpenRoot(scope.root)
	if err != nil {
		return nil, err
	}
	defer files.Close()
	var packet []Evidence
	programs := make(map[string]*runtimeGoSource)
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		declaration := scope.declarations[target.Object]
		file, line, base, err := evidenceLocation(declaration)
		if err != nil || base || path.Ext(file) != ".go" {
			return nil, fmt.Errorf("%s / %s: требуется наблюдатель для объявления %s", target.Object, target.Check, declaration)
		}
		program := programs[file]
		if program == nil {
			program, err = loadRuntimeGoSource(files, file)
			if err != nil {
				return nil, fmt.Errorf("%s / %s (%s): %w", target.Object, target.Check, declaration, err)
			}
			programs[file] = program
		}
		fn := program.functions[scope.symbols[target.Object]]
		if fn == nil || program.positions.PositionFor(fn.Pos(), false).Line != line {
			return nil, fmt.Errorf("%s / %s: объявление функции не найдено в %s", target.Object, target.Check, declaration)
		}
		var entry Evidence
		switch target.Check {
		case "writes":
			entry, err = program.observeWrite(task, commit, declaration, target, fn)
		case "result":
			entry, err = program.observeResult(task, commit, declaration, target, fn)
		}
		if err != nil {
			return nil, fmt.Errorf("%s / %s (%s): %w", target.Object, target.Check, declaration, err)
		}
		packet = append(packet, entry)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(packet)
}

type runtimeGoSource struct {
	file      string
	body      []byte
	positions *token.FileSet
	functions map[string]*ast.FuncDecl
	objects   types.Info
	globals   map[types.Object]string
}

func loadRuntimeGoSource(root *os.Root, file string) (*runtimeGoSource, error) {
	folder, err := root.Open(path.Dir(file))
	if err != nil {
		return nil, err
	}
	entries, err := folder.ReadDir(-1)
	folder.Close()
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if name := entry.Name(); name != path.Base(file) && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			return nil, fmt.Errorf("для нескольких файлов пакета нужен внешний наблюдатель")
		}
	}
	f, err := root.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 64 << 10
	body, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > limit || strings.HasSuffix(file, "_test.go") {
		return nil, fmt.Errorf("встроенный наблюдатель читает исходник Go размером до %d байт", limit)
	}
	platform := build.Context{GOOS: "devkit", GOARCH: "devkit", OpenFile: func(string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(body)), nil
	}}
	portable, err := platform.MatchFile(path.Dir(file), path.Base(file))
	if err != nil || !portable {
		return nil, fmt.Errorf("для платформенного файла нужен внешний наблюдатель")
	}
	pos := token.NewFileSet()
	tree, err := parser.ParseFile(pos, file, body, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	if len(tree.Imports) != 0 || strings.Contains(string(body), "//go:") || strings.Contains(string(body), "// +build") {
		return nil, fmt.Errorf("для импортов и директив сборки нужен внешний наблюдатель")
	}
	check := types.Config{GoVersion: "go1.26"}
	objects := types.Info{Defs: make(map[*ast.Ident]types.Object), Uses: make(map[*ast.Ident]types.Object)}
	pkg, err := check.Check(tree.Name.Name, pos, []*ast.File{tree}, &objects)
	if err != nil {
		return nil, err
	}
	if pkg.Scope().Lookup("string") != nil || pkg.Scope().Lookup("bool") != nil {
		return nil, fmt.Errorf("базовые типы string и bool переопределены в пакете")
	}
	p := &runtimeGoSource{
		file: file, body: body, positions: pos, objects: objects,
		functions: make(map[string]*ast.FuncDecl), globals: make(map[types.Object]string),
	}
	for _, decl := range tree.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Name.Name == "init" {
				return nil, fmt.Errorf("для функций init нужен внешний наблюдатель")
			}
			if decl.Recv == nil {
				p.functions[decl.Name.Name] = decl
			}
		case *ast.GenDecl:
			if decl.Tok != token.VAR {
				continue
			}
			for _, spec := range decl.Specs {
				v := spec.(*ast.ValueSpec)
				if len(v.Names) != 1 || len(v.Values) != 1 {
					return nil, fmt.Errorf("встроенный прогон ожидает одиночные строковые инициализаторы")
				}
				value, err := p.runtimeString(v.Values[0], nil, 0)
				if err != nil {
					return nil, fmt.Errorf("инициализация %s: %w", v.Names[0].Name, err)
				}
				p.globals[p.objects.Defs[v.Names[0]]] = value
			}
		}
	}
	return p, nil
}

func (p *runtimeGoSource) runtimeString(expr ast.Expr, env map[types.Object]string, depth int) (string, error) {
	if depth > 32 {
		return "", fmt.Errorf("слишком глубокое строковое выражение")
	}
	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident:
		if value, ok := env[p.objects.Uses[expr]]; ok {
			return value, nil
		}
	case *ast.BasicLit:
		if expr.Kind == token.STRING {
			value, err := strconv.Unquote(expr.Value)
			if err == nil && len(value) <= 4096 && utf8.ValidString(value) {
				return value, nil
			}
		}
	case *ast.BinaryExpr:
		if expr.Op == token.ADD {
			left, err := p.runtimeString(expr.X, env, depth+1)
			if err != nil {
				return "", err
			}
			right, err := p.runtimeString(expr.Y, env, depth+1)
			if err == nil && len(left)+len(right) <= 4096 {
				return left + right, nil
			}
		}
	}
	return "", fmt.Errorf("выражение вне встроенного строкового прогона")
}

func (p *runtimeGoSource) quote(node ast.Node) (string, string) {
	start := p.positions.PositionFor(node.Pos(), false)
	end := p.positions.PositionFor(node.End(), false)
	return fmt.Sprintf("%s:%d", p.file, start.Line), string(p.body[start.Offset:end.Offset])
}

func runtimeGoReturn(fn *ast.FuncDecl) *ast.ReturnStmt {
	if fn.Body == nil || len(fn.Body.List) != 1 {
		return nil
	}
	ret, _ := fn.Body.List[0].(*ast.ReturnStmt)
	if ret == nil || len(ret.Results) != 1 {
		return nil
	}
	return ret
}

func (p *runtimeGoSource) parameters(fn *ast.FuncDecl, wanted ...string) []types.Object {
	if fn.Type.TypeParams != nil || len(fn.Type.Params.List) != len(wanted) {
		return nil
	}
	names := make([]types.Object, len(wanted))
	for i, param := range fn.Type.Params.List {
		if typ, ok := param.Type.(*ast.Ident); !ok || typ.Name != wanted[i] || len(param.Names) != 1 {
			return nil
		}
		names[i] = p.objects.Defs[param.Names[0]]
	}
	return names
}

func (p *runtimeGoSource) observeWrite(task, commit, declaration string, target RuntimeTarget, fn *ast.FuncDecl) (Evidence, error) {
	params := p.parameters(fn, "string", "bool")
	if len(params) != 2 || fn.Type.Results != nil || fn.Body == nil || len(fn.Body.List) != 1 {
		return Evidence{}, fmt.Errorf("нужна функция записи со строкой, условием bool и одной веткой if")
	}
	branch, _ := fn.Body.List[0].(*ast.IfStmt)
	if branch == nil || branch.Init != nil || branch.Else != nil || len(branch.Body.List) != 1 {
		return Evidence{}, fmt.Errorf("не найдена одиночная условная запись")
	}
	condition, _ := branch.Cond.(*ast.Ident)
	stmt, _ := branch.Body.List[0].(*ast.AssignStmt)
	if condition == nil || p.objects.Uses[condition] != params[1] || stmt == nil || stmt.Tok != token.ASSIGN || len(stmt.Lhs) != 1 || len(stmt.Rhs) != 1 {
		return Evidence{}, fmt.Errorf("не найдено условие, переключающее запись")
	}
	lhs, _ := stmt.Lhs[0].(*ast.Ident)
	if lhs == nil {
		return Evidence{}, fmt.Errorf("не найден строковый объект записи на уровне пакета")
	}
	writeObject := p.objects.Uses[lhs]
	initial, found := p.globals[writeObject]
	if !found {
		return Evidence{}, fmt.Errorf("не найден инициализатор %s", lhs.Name)
	}
	read := p.findRead(writeObject)
	if read == nil {
		return Evidence{}, fmt.Errorf("не найдено последующее чтение %s", lhs.Name)
	}
	writeAt, writeQuote := p.quote(stmt)
	readAt, readQuote := p.quote(read)
	_, rhs := p.quote(stmt.Rhs[0])
	if strings.ContainsAny(writeQuote+readQuote, "\r\n") {
		return Evidence{}, fmt.Errorf("запись и чтение должны помещаться на отдельных строках")
	}
	expected := expectedNameWords(identifierWords(fn.Name.Name))
	if len(expected) == 0 || !sameObjectName(expected, identifierWords(lhs.Name)) {
		return Evidence{}, fmt.Errorf("имя %s не подтверждает объект записи %s", fn.Name.Name, lhs.Name)
	}
	sample := "devkit observation"
	if initial == sample {
		sample += " changed"
	}
	run := func(enabled bool) (string, int, error) {
		state := map[types.Object]string{writeObject: initial}
		writes := 0
		if enabled {
			value, err := p.runtimeString(stmt.Rhs[0], map[types.Object]string{params[0]: sample, writeObject: initial}, 0)
			if err != nil {
				return "", 0, err
			}
			state[writeObject] = value
			writes++
		}
		value, err := p.runtimeString(read.Results[0], state, 0)
		return value, writes, err
	}
	value, writes, err := run(true)
	if err != nil || writes != 1 {
		return Evidence{}, fmt.Errorf("не удалось выполнить основную запись")
	}
	control, controlWrites, err := run(false)
	if err != nil || value == control || controlWrites != 0 {
		return Evidence{}, fmt.Errorf("контроль не отличает запись %s от начального значения", lhs.Name)
	}
	readSite := nameRuntimeSite{At: readAt, Quote: readQuote, Expression: lhs.Name, Identity: p.file + "#" + lhs.Name}
	payload := nameRuntimeRecord{
		Version: 1, Task: task, Commit: commit, Object: target.Object, Declaration: declaration, Actual: lhs.Name,
		Command: runtimeGoCommand(target, sample, "true"),
		Write: nameRuntimeWrite{nameRuntimeObservation: nameRuntimeObservation{
			nameRuntimeSite: nameRuntimeSite{At: writeAt, Quote: writeQuote, Expression: lhs.Name, Identity: readSite.Identity},
			Value:           &value,
		}, SourceValue: rhs},
		Read: nameRuntimeObservation{nameRuntimeSite: readSite, Value: &value},
		Negative: nameRuntimeControl{Command: runtimeGoCommand(target, sample, "false"), TargetWrites: &controlWrites,
			Read: nameRuntimeObservation{nameRuntimeSite: readSite, Value: &control}},
	}
	proof, err := runtimeGoProof(payload, lhs.Name, expected, "object", writeAt, writeQuote, lhs.Name)
	return Evidence{Object: target.Object, Check: target.Check, Result: "checked", Location: declaration,
		Observation:      "При включённом условии изменилось значение; при выключенном запись пропущена.",
		ObjectComparison: &NameObjectComparison{Expected: expected, Actual: lhs.Name, ActualAt: writeAt, Proof: proof},
		WriteEvidence:    &WriteEvidence{Word: &expected[0], Target: lhs.Name, Value: rhs, WriteAt: writeAt},
	}, err
}

func (p *runtimeGoSource) findRead(object types.Object) *ast.ReturnStmt {
	var chosen *ast.ReturnStmt
	for _, fn := range p.functions {
		if len(fn.Type.Params.List) != 0 {
			continue
		}
		ret := runtimeGoReturn(fn)
		if ret == nil {
			continue
		}
		if id, ok := ret.Results[0].(*ast.Ident); ok && p.objects.Uses[id] == object && (chosen == nil || ret.Pos() < chosen.Pos()) {
			chosen = ret
		}
	}
	return chosen
}

func (p *runtimeGoSource) observeResult(task, commit, declaration string, target RuntimeTarget, producer *ast.FuncDecl) (Evidence, error) {
	params := p.parameters(producer, "string")
	ret := runtimeGoReturn(producer)
	if len(params) != 1 || ret == nil {
		return Evidence{}, fmt.Errorf("нужен производитель с одним строковым аргументом и одним return")
	}
	consumer, accept := p.findConsumer(producer)
	if consumer == nil {
		return Evidence{}, fmt.Errorf("не найден потребитель, получающий результат %s аргументом", producer.Name.Name)
	}
	returnAt, returnQuote := p.quote(ret)
	readAt, readQuote := p.quote(consumer)
	_, expression := p.quote(ret.Results[0])
	if strings.ContainsAny(returnQuote+readQuote, "\r\n") {
		return Evidence{}, fmt.Errorf("возврат и потребитель должны помещаться на отдельных строках")
	}
	identity := p.file + "#" + producer.Name.Name
	returned := nameRuntimeSite{At: returnAt, Quote: returnQuote, Expression: expression, Identity: identity}
	read := nameRuntimeSite{At: readAt, Quote: readQuote, Expression: readQuote, Identity: identity}
	run := func(sample string) (nameRuntimeResultRun, error) {
		value, err := p.runtimeString(ret.Results[0], map[types.Object]string{params[0]: sample}, 0)
		if err != nil {
			return nameRuntimeResultRun{}, err
		}
		arg := p.parameters(accept, "string")[0]
		if _, err := p.runtimeString(runtimeGoReturn(accept).Results[0], map[types.Object]string{arg: value}, 0); err != nil {
			return nameRuntimeResultRun{}, err
		}
		return nameRuntimeResultRun{
			Command:  runtimeGoCommand(target, sample),
			Returned: nameRuntimeObservation{nameRuntimeSite: returned, Value: &value},
			Read:     nameRuntimeObservation{nameRuntimeSite: read, Value: &value},
		}, nil
	}
	positive, err := run("devkit-first")
	if err != nil {
		return Evidence{}, err
	}
	negative, err := run("devkit-control")
	if err != nil {
		return Evidence{}, err
	}
	if *positive.Read.Value == *negative.Read.Value {
		return Evidence{}, fmt.Errorf("контроль не изменил результат у потребителя")
	}
	expected := expectedNameWords(identifierWords(producer.Name.Name))
	if len(expected) == 0 {
		return Evidence{}, fmt.Errorf("имя %s не называет объект результата", producer.Name.Name)
	}
	payload := nameRuntimeResultRecord{Version: 2, Task: task, Commit: commit, Object: target.Object, Declaration: declaration,
		Actual: expression, Expected: expected, Negative: negative, nameRuntimeResultRun: positive}
	payload.Words = runtimeGoWords(expected, "source", returnAt, returnQuote, expression)
	proof, err := runtimeGoProof(payload, expression, expected, "source", returnAt, returnQuote, expression)
	return Evidence{Object: target.Object, Check: target.Check, Result: "checked", Location: declaration,
		Observation:      "Два входа дали разные значения в возврате и у его потребителя.",
		ObjectComparison: &NameObjectComparison{Expected: expected, Actual: expression, ActualAt: returnAt, Proof: proof},
		ResultEvidence:   &ResultEvidence{Word: &expected[0], Returned: expression, ReturnAt: returnAt, Consumer: read.Expression, ConsumerAt: readAt},
	}, err
}

func (p *runtimeGoSource) findConsumer(producer *ast.FuncDecl) (*ast.CallExpr, *ast.FuncDecl) {
	var chosen *ast.CallExpr
	var accept *ast.FuncDecl
	for _, fn := range p.functions {
		params, ret := p.parameters(fn, "string"), runtimeGoReturn(fn)
		if len(params) != 1 || ret == nil || fn == producer {
			continue
		}
		outer, called, ok := runtimeGoCall(ret.Results[0])
		if !ok {
			continue
		}
		sink := p.functions[called.Name]
		if sink == nil || sink == producer || sink == fn || p.objects.Uses[called] != p.objects.Defs[sink.Name] ||
			runtimeGoReturn(sink) == nil || len(p.parameters(sink, "string")) != 1 {
			continue
		}
		inner, called, ok := runtimeGoCall(outer.Args[0])
		if !ok || p.objects.Uses[called] != p.objects.Defs[producer.Name] {
			continue
		}
		if id, ok := inner.Args[0].(*ast.Ident); ok && p.objects.Uses[id] == params[0] && (chosen == nil || outer.Pos() < chosen.Pos()) {
			chosen, accept = outer, sink
		}
	}
	return chosen, accept
}

func runtimeGoCall(expr ast.Expr) (*ast.CallExpr, *ast.Ident, bool) {
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return nil, nil, false
	}
	fun, ok := call.Fun.(*ast.Ident)
	if !ok {
		return nil, nil, false
	}
	return call, fun, true
}

func runtimeGoCommand(target RuntimeTarget, args ...string) nameRuntimeCommand {
	values := append([]string{"devkit", "observe-go", target.Object, target.Check}, args...)
	command := make(nameRuntimeCommand, len(values))
	for i := range values {
		command[i] = &values[i]
	}
	return command
}

func runtimeGoWords(expected []string, role, at, quote, expression string) []NameProofWord {
	words := make([]NameProofWord, 0, len(expected))
	for _, word := range expected {
		words = append(words, NameProofWord{Word: word, Role: role,
			Fact: ReviewFact{Location: at, Quote: quote, Value: expression, Text: "Выражение наблюдалось при выполнении прогона."}})
	}
	return words
}

func runtimeGoProof(payload any, actual string, expected []string, role, at, quote, expression string) (*NameObjectProof, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return &NameObjectProof{Expression: actual, Words: runtimeGoWords(expected, role, at, quote, expression),
		Runtime: &NameRuntimeProof{Payload: string(data)}}, nil
}
