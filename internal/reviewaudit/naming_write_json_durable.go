package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// Фиксированный порядок шагов позволяет проследить значения без анализа
// произвольных ветвлений и повторных присваиваний.
func (g *queryGoSource) checkNameDurableJSON(e Evidence, entry queryFunc) error {
	w, pair := e.WriteEvidence, e.ObjectComparison
	f := w.File
	const writerSteps = 15
	body := entry.node.Body.List
	direct := len(w.Calls) == 0 && len(body) == 2+writerSteps
	forwarded := len(w.Calls) == 1 && len(body) == 3
	if f.Role != "content" || f.Path != w.Target || f.EncodeAt == "" || len(f.Removals) != 0 || !direct && !forwarded {
		return fmt.Errorf("durable JSON: требуется прямая запись с проверкой ошибок и синхронизацией файла и каталога либо один возвращаемый вызов")
	}
	pathCall, path, pathErr := nameDurableBinding(body[0])
	if pathCall == nil || path == nil || pathErr == nil || len(pathCall.Args) < 1 || len(pathCall.Args) > 2 || pathCall.Ellipsis.IsValid() ||
		nameFileParameter(entry, pathCall.Args[0]) == nil || !g.nameFileErrorExit(entry, body[1], nil, pathErr) {
		return fmt.Errorf("durable JSON: нужен путь назначения с проверкой ошибки")
	}
	scope, err := g.nameStateSource(entry)
	if err != nil {
		return err
	}
	words := nameContentWords(pair)
	if !scope.isDurableJSONPathBuilder(pathCall, words, e.Result == "checked") {
		return fmt.Errorf("durable JSON: подтвердите путь назначения JSON, построенный из исходного корня")
	}

	writer := entry
	body = body[2:]
	operations := make(map[string][]ast.Node)
	var forward *ast.CallExpr
	if forwarded {
		forward, _ = nameFileReturn(body[0]).(*ast.CallExpr)
		if forward == nil || !scope.nameDurableForwardSignature(entry) {
			return fmt.Errorf("durable JSON: верните ошибку непосредственно из вызова помощника")
		}
		writer, operations, err = g.nameFileWriteChain(entry, w.Calls)
		if err != nil {
			return err
		}
		calls := operations[w.Calls[0].At]
		body = writer.node.Body.List
		if len(calls) != 1 || calls[0] != forward || scope.localFunction(forward.Fun) != writer ||
			!scope.nameDurableForwardSignature(writer) || len(body) != writerSteps {
			return fmt.Errorf("durable JSON: нужен возвращаемый вызов проверенного помощника того же пакета")
		}
	}

	marshal, data, marshalErr := nameDurableBinding(body[0])
	if !g.nameDurableCall(writer, marshal, "encoding/json", "Marshal", 1) || marshalErr == nil ||
		direct && marshalErr != pathErr || !g.nameFileErrorExit(writer, body[1], nil, marshalErr) {
		return fmt.Errorf("durable JSON: нужен json.Marshal с проверкой ошибки")
	}
	marshalInput := marshal.Args[0]
	origin := marshalInput
	if forwarded {
		origin = scope.argument(writer, forward, scope.object(marshalInput))
	}
	payload := nameFileParameter(entry, origin)
	input := nameFileParameter(writer, marshalInput)
	if payload == nil || input == nil || pair.Actual != input.Name || w.Value != data.Name ||
		f.PayloadAt != nameRef(entry, g.fset.Position(payload.Decl.(*ast.Field).Pos()).Line) ||
		pair.ActualAt != f.EncodeAt || f.EncodeAt != nameRef(writer, g.fset.Position(marshal.Pos()).Line) ||
		pair.Proof != nil && !sameNameExpression(marshal, pair.Proof.Expression) {
		return fmt.Errorf("durable JSON: подтвердите исходный параметр и байты json.Marshal")
	}
	if !scope.nameDurablePayload(entry, origin, payload.Decl.(*ast.Field).Type, words, e.Result == "checked") {
		return fmt.Errorf("durable JSON: нужен подтверждённый тип записи со стандартной сериализацией JSON")
	}

	directory, dir, extraDir := nameDurableBinding(body[2])
	if !g.nameDurableCall(writer, directory, "path/filepath", "Dir", 1) || extraDir != nil {
		return fmt.Errorf("durable JSON: нужен каталог назначения")
	}
	dirPath := directory.Args[0]
	if forwarded {
		if !nameUsesObject(scope.argument(writer, forward, scope.object(dirPath)), path) {
			return fmt.Errorf("durable JSON: передайте в помощник исходный путь назначения")
		}
		path = nameFileParameter(writer, dirPath)
	}
	mkdir := g.nameDurableGuard(writer, body[3], 1, nil, marshalErr)
	if path == nil || !nameUsesObject(dirPath, path) || !sameNameExpression(ast.NewIdent(path.Name), f.Path) ||
		!g.nameDurableCall(writer, mkdir, "os", "MkdirAll", 2) ||
		!nameUsesObject(mkdir.Args[0], dir) || !sameNameExpression(mkdir.Args[1], "0755") {
		return fmt.Errorf("durable JSON: нужен каталог назначения и проверка ошибки его создания")
	}
	create, file, createErr := nameDurableBinding(body[4])
	if !g.nameDurableCall(writer, create, "os", "CreateTemp", 2) || file == nil || createErr != marshalErr ||
		!nameUsesObject(create.Args[0], dir) || !nameDurableTempPattern(create.Args[1]) ||
		f.TemporaryAt != nameRef(writer, g.fset.Position(create.Pos()).Line) ||
		!g.nameFileErrorExit(writer, body[5], nil, createErr) || !g.nameFileDeferredRemoval(writer, body[6], file) {
		return fmt.Errorf("durable JSON: нужен временный файл в том же каталоге с проверкой ошибки и отложенным удалением")
	}
	write := g.nameDurableGuard(writer, body[7], 2, file, marshalErr)
	if !nameDurableMethod(write, "Write", file, 1) || !nameUsesObject(write.Args[0], data) {
		return fmt.Errorf("durable JSON: запишите те же байты в тот же временный файл с проверкой ошибки")
	}
	sync := g.nameDurableGuard(writer, body[8], 1, file, marshalErr)
	closeFile := g.nameDurableGuard(writer, body[9], 1, nil, marshalErr)
	if !nameDurableMethod(sync, "Sync", file, 0) || !nameDurableMethod(closeFile, "Close", file, 0) {
		return fmt.Errorf("durable JSON: проверьте Sync и Close того же временного файла до Rename")
	}
	rename := g.nameDurableGuard(writer, body[10], 1, nil, marshalErr)
	if !g.nameDurableCall(writer, rename, "os", "Rename", 2) || !nameFileMethod(rename.Args[0], "Name", file) ||
		!nameUsesObject(rename.Args[1], path) || w.WriteAt != nameRef(writer, g.fset.Position(rename.Pos()).Line) {
		return fmt.Errorf("durable JSON: проверьте Rename того же файла на исходный путь назначения")
	}
	open, handle, openErr := nameDurableBinding(body[11])
	closeDir, _ := body[13].(*ast.DeferStmt)
	if !g.nameDurableCall(writer, open, "os", "Open", 1) || !nameUsesObject(open.Args[0], dir) || handle == nil ||
		openErr != marshalErr || !g.nameFileErrorExit(writer, body[12], nil, openErr) ||
		closeDir == nil || !nameFileMethod(closeDir.Call, "Close", handle) ||
		!nameFileMethod(nameFileReturn(body[14]), "Sync", handle) {
		return fmt.Errorf("durable JSON: откройте тот же каталог и верните ошибку его Sync после Rename")
	}
	operations[f.PayloadAt] = append(operations[f.PayloadAt], payload.Decl.(ast.Node))
	operations[f.EncodeAt] = append(operations[f.EncodeAt], marshal)
	operations[f.TemporaryAt] = append(operations[f.TemporaryAt], create)
	operations[w.WriteAt] = append(operations[w.WriteAt], rename)
	return checkNameFileProofOperations(pair.Proof, operations)
}

func nameDurableBinding(stmt ast.Stmt) (*ast.CallExpr, *ast.Object, *ast.Object) {
	binding, ok := stmt.(*ast.AssignStmt)
	if !ok || binding.Tok != token.DEFINE || len(binding.Rhs) != 1 || len(binding.Lhs) < 1 || len(binding.Lhs) > 2 {
		return nil, nil, nil
	}
	call, _ := binding.Rhs[0].(*ast.CallExpr)
	value, _ := binding.Lhs[0].(*ast.Ident)
	if call == nil || value == nil || value.Name == "_" || value.Obj == nil || value.Obj.Decl != binding {
		return nil, nil, nil
	}
	if len(binding.Lhs) == 1 {
		return call, value.Obj, nil
	}
	err, _ := binding.Lhs[1].(*ast.Ident)
	if err == nil || err.Name == "_" || err.Obj == nil {
		return nil, nil, nil
	}
	return call, value.Obj, err.Obj
}

func (g *queryGoSource) nameDurableGuard(fn queryFunc, stmt ast.Stmt, arity int, file, errorObject *ast.Object) *ast.CallExpr {
	guard, ok := stmt.(*ast.IfStmt)
	if !ok || guard.Else != nil {
		return nil
	}
	init, ok := guard.Init.(*ast.AssignStmt)
	if !ok || (init.Tok != token.ASSIGN && init.Tok != token.DEFINE) || len(init.Lhs) != arity || len(init.Rhs) != 1 ||
		arity == 2 && nameIdentifier(init.Lhs[0]) != "_" {
		return nil
	}
	err, _ := init.Lhs[arity-1].(*ast.Ident)
	call, _ := init.Rhs[0].(*ast.CallExpr)
	if err == nil || err.Name == "_" || err.Obj == nil || call == nil ||
		(init.Tok == token.ASSIGN && err.Obj != errorObject || init.Tok == token.DEFINE && err.Obj.Decl != init) {
		return nil
	}
	if file == nil {
		if g.nameFileErrorExit(fn, stmt, init, err.Obj) {
			return call
		}
		return nil
	}
	if len(guard.Body.List) != 2 {
		return nil
	}
	cleanup, ok := guard.Body.List[0].(*ast.ExprStmt)
	if !ok || !nameFileMethod(cleanup.X, "Close", file) {
		return nil
	}
	copy := *guard
	block := *guard.Body
	block.List = guard.Body.List[1:]
	copy.Body = &block
	if !g.nameFileErrorExit(fn, &copy, init, err.Obj) {
		return nil
	}
	return call
}

func (g *queryGoSource) nameDurableCall(fn queryFunc, call *ast.CallExpr, pkg, method string, nargs int) bool {
	return call != nil && len(call.Args) == nargs && !call.Ellipsis.IsValid() && g.namePackageSelector(fn, call.Fun, pkg, method)
}

func nameDurableMethod(call *ast.CallExpr, method string, file *ast.Object, nargs int) bool {
	if call == nil || len(call.Args) != nargs || call.Ellipsis.IsValid() {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == method && nameUsesObject(sel.X, file)
}

func nameDurableTempPattern(expr ast.Expr) bool {
	prefix, ok := expr.(*ast.BasicLit)
	if !ok || prefix.Kind != token.STRING {
		return false
	}
	pattern, err := strconv.Unquote(prefix.Value)
	return err == nil && !strings.ContainsAny(pattern, "/\\\x00")
}
