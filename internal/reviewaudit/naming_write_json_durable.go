package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

// Фиксированный порядок шагов позволяет проследить значения без анализа
// произвольных ветвлений и повторных присваиваний.
func (g *queryGoSource) checkNameDurableJSON(e Evidence, fn queryFunc) error {
	entry := fn
	w, pair := e.WriteEvidence, e.ObjectComparison
	f := w.File
	body := fn.node.Body.List
	if len(body) == 15 {
		return g.checkNameDurableCallers(e, fn)
	}
	if f.Role != "content" || f.Path != w.Target || f.EncodeAt == "" || len(f.Removals) != 0 ||
		(len(w.Calls) == 0 && len(body) != 17) || (len(w.Calls) == 1 && len(body) != 3) || len(w.Calls) > 1 {
		return fmt.Errorf("durable JSON: требуется прямая запись с проверкой ошибок и синхронизацией файла и каталога")
	}
	pathCall, path, pathErr := nameDurableBinding(body[0])
	if pathCall == nil || path == nil || pathErr == nil || len(pathCall.Args) < 1 || len(pathCall.Args) > 2 || pathCall.Ellipsis.IsValid() ||
		nameFileParameter(fn, pathCall.Args[0]) == nil || !g.nameFileErrorExit(fn, body[1], nil, pathErr) {
		return fmt.Errorf("durable JSON: нужен путь назначения с проверкой ошибки")
	}
	scope, err := g.nameStateSource(fn)
	if err != nil {
		return err
	}
	words := nameContentWords(pair)
	if !scope.nameDurablePath(pathCall, words, e.Result == "checked") {
		return fmt.Errorf("durable JSON: подтвердите путь назначения JSON, построенный из исходного корня")
	}
	var original ast.Expr
	var forwarded *ast.Object
	if len(w.Calls) == 1 {
		writer, destination, payload, argument, err := scope.nameDurableWriter(fn, w.Calls[0], path)
		if err != nil {
			return err
		}
		fn, path, forwarded, original = writer, destination, payload, argument
		body = append([]ast.Stmt{body[0], body[1]}, fn.node.Body.List...)
		_, _, pathErr = nameDurableBinding(body[2])
	}
	if !sameNameExpression(ast.NewIdent(path.Name), f.Path) {
		return fmt.Errorf("durable JSON: нужен исходный путь назначения")
	}
	marshal, data, marshalErr := nameDurableBinding(body[2])
	if !g.nameDurableCall(fn, marshal, "encoding/json", "Marshal", 1) || marshalErr == nil || marshalErr != pathErr || !g.nameFileErrorExit(fn, body[3], nil, marshalErr) {
		return fmt.Errorf("durable JSON: нужен json.Marshal с проверкой ошибки")
	}
	payload := nameFileParameter(fn, marshal.Args[0])
	if payload == nil || forwarded != nil && payload != forwarded || pair.Actual != payload.Name || w.Value != data.Name ||
		f.PayloadAt != nameRef(fn, g.fset.Position(payload.Decl.(*ast.Field).Pos()).Line) ||
		pair.ActualAt != f.EncodeAt || f.EncodeAt != nameRef(fn, g.fset.Position(marshal.Pos()).Line) ||
		pair.Proof != nil && !sameNameExpression(marshal, pair.Proof.Expression) {
		return fmt.Errorf("durable JSON: подтвердите исходный параметр и байты json.Marshal")
	}

	if original == nil {
		original = marshal.Args[0]
	}
	if !scope.nameDurablePayload(original, words, e.Result == "checked") &&
		!scope.nameDurableImportedPayload(entry, original, words, e.Result == "checked") {
		return fmt.Errorf("durable JSON: нужен подтверждённый тип записи со стандартной сериализацией JSON")
	}

	directory, dir, extraDir := nameDurableBinding(body[4])
	mkdir := g.nameDurableGuard(fn, body[5], 1, nil, pathErr)
	if !g.nameDurableCall(fn, directory, "path/filepath", "Dir", 1) || dir == nil || extraDir != nil ||
		!nameUsesObject(directory.Args[0], path) || !g.nameDurableCall(fn, mkdir, "os", "MkdirAll", 2) ||
		!nameUsesObject(mkdir.Args[0], dir) || !sameNameExpression(mkdir.Args[1], "0755") {
		return fmt.Errorf("durable JSON: нужен каталог назначения и проверка ошибки его создания")
	}
	create, file, createErr := nameDurableBinding(body[6])
	if !g.nameDurableCall(fn, create, "os", "CreateTemp", 2) || file == nil || createErr != pathErr ||
		!nameUsesObject(create.Args[0], dir) || !nameDurableTempPattern(create.Args[1]) ||
		f.TemporaryAt != nameRef(fn, g.fset.Position(create.Pos()).Line) ||
		!g.nameFileErrorExit(fn, body[7], nil, createErr) || !g.nameFileDeferredRemoval(fn, body[8], file) {
		return fmt.Errorf("durable JSON: нужен временный файл в том же каталоге с проверкой ошибки и отложенным удалением")
	}
	write := g.nameDurableGuard(fn, body[9], 2, file, pathErr)
	if !nameDurableMethod(write, "Write", file, 1) || !nameUsesObject(write.Args[0], data) {
		return fmt.Errorf("durable JSON: запишите те же байты в тот же временный файл с проверкой ошибки")
	}
	sync := g.nameDurableGuard(fn, body[10], 1, file, pathErr)
	closeFile := g.nameDurableGuard(fn, body[11], 1, nil, pathErr)
	if !nameDurableMethod(sync, "Sync", file, 0) || !nameDurableMethod(closeFile, "Close", file, 0) {
		return fmt.Errorf("durable JSON: проверьте Sync и Close того же временного файла до Rename")
	}
	rename := g.nameDurableGuard(fn, body[12], 1, nil, pathErr)
	if !g.nameDurableCall(fn, rename, "os", "Rename", 2) || !nameFileMethod(rename.Args[0], "Name", file) ||
		!nameUsesObject(rename.Args[1], path) || w.WriteAt != nameRef(fn, g.fset.Position(rename.Pos()).Line) {
		return fmt.Errorf("durable JSON: проверьте Rename того же файла на исходный путь назначения")
	}
	open, handle, openErr := nameDurableBinding(body[13])
	closeDir, _ := body[15].(*ast.DeferStmt)
	if !g.nameDurableCall(fn, open, "os", "Open", 1) || !nameUsesObject(open.Args[0], dir) || handle == nil ||
		openErr != pathErr || !g.nameFileErrorExit(fn, body[14], nil, openErr) ||
		closeDir == nil || !nameFileMethod(closeDir.Call, "Close", handle) ||
		!nameFileMethod(nameFileReturn(body[16]), "Sync", handle) {
		return fmt.Errorf("durable JSON: откройте тот же каталог и верните ошибку его Sync после Rename")
	}
	return checkNameFileProofOperations(pair.Proof, map[string][]ast.Node{
		f.PayloadAt:   {payload.Decl.(ast.Node)},
		f.EncodeAt:    {marshal},
		f.TemporaryAt: {create},
		w.WriteAt:     {rename},
	})
}

func (s *nameStateSource) nameDurableWriter(entry queryFunc, hop NameWriteCall, path *ast.Object) (queryFunc, *ast.Object, *ast.Object, ast.Expr, error) {
	fail := func() (queryFunc, *ast.Object, *ast.Object, ast.Expr, error) {
		return queryFunc{}, nil, nil, nil, fmt.Errorf("write_evidence.calls: требуется прямой возврат помощника с исходным путём и записью")
	}
	call, _ := nameFileReturn(entry.node.Body.List[2]).(*ast.CallExpr)
	if call == nil || call.Ellipsis.IsValid() || len(call.Args) != 2 || len(hop.Bindings) != 2 || hop.ReceiverAt != "" ||
		hop.At != nameRef(entry, s.fset.Position(call.Pos()).Line) {
		return fail()
	}
	writer := s.localFunction(call.Fun)
	if writer.node == nil || writer.node.Recv != nil || writer.node.Type.TypeParams != nil || len(writer.node.Body.List) != 15 ||
		hop.Declaration != nameRef(writer, s.fset.Position(writer.node.Pos()).Line) {
		return fail()
	}
	sig, _ := s.TypeOf(call.Fun).(*types.Signature)
	if sig == nil || sig.Variadic() || sig.Params().Len() != 2 || sig.Results().Len() != 1 ||
		!types.Identical(sig.Results().At(0).Type(), types.Universe.Lookup("error").Type()) {
		return fail()
	}
	var destination, payload *ast.Object
	var original ast.Expr
	i := 0
	for _, field := range writer.node.Type.Params.List {
		for _, param := range field.Names {
			arg := call.Args[i]
			if hop.Bindings[i].Parameter != param.Name || !sameNameExpression(arg, hop.Bindings[i].Argument) {
				return fail()
			}
			if nameUsesObject(arg, path) && types.Identical(sig.Params().At(i).Type(), types.Typ[types.String]) {
				destination = param.Obj
			} else if nameFileParameter(entry, arg) != nil && nameDurableArgument(s.TypeOf(arg), sig.Params().At(i).Type()) {
				payload, original = param.Obj, arg
			}
			i++
		}
	}
	if destination == nil || payload == nil {
		return fail()
	}
	return writer, destination, payload, original, nil
}

func nameDurableArgument(actual, parameter types.Type) bool {
	if actual == nil || parameter == nil {
		return false
	}
	if types.Identical(actual, parameter) {
		return true
	}
	iface, ok := parameter.Underlying().(*types.Interface)
	return ok && iface.Empty()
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
