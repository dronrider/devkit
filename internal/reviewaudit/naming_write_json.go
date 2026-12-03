package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

func (g *queryGoSource) checkNameAtomicJSON(e Evidence, entry queryFunc) error {
	w, pair := e.WriteEvidence, e.ObjectComparison
	f := w.File
	if f.Role != "content" || f.Path != w.Target || f.EncodeAt == "" || f.PayloadAt != "" || len(f.Removals) != 0 {
		return fmt.Errorf("write_evidence.file: укажите content, путь назначения, temporary_at и encode_at")
	}
	fn, operations, err := g.nameFileWriteChain(entry, w.Calls)
	if err != nil {
		return err
	}
	body := fn.node.Body.List
	temporary, err := g.nameTopLevelFileCall(fn, f.TemporaryAt, body, 0, "os", "CreateTemp")
	if err != nil || len(temporary.Args) != 2 {
		return fmt.Errorf("write_evidence.file.temporary_at: укажите создание временного файла перед кодированием")
	}
	open, ok := body[0].(*ast.AssignStmt)
	if !ok || open.Tok != token.DEFINE || len(open.Lhs) != 2 || len(open.Rhs) != 1 || open.Rhs[0] != temporary {
		return fmt.Errorf("write_evidence.file.temporary_at: привяжите временный файл и ошибку os.CreateTemp")
	}
	file, fileOK := open.Lhs[0].(*ast.Ident)
	openError, errorOK := open.Lhs[1].(*ast.Ident)
	dir, dirOK := temporary.Args[0].(*ast.CallExpr)
	prefix, literal := temporary.Args[1].(*ast.BasicLit)
	if !fileOK || file.Obj == nil || !errorOK || openError.Obj == nil ||
		!dirOK || !g.namePackageSelector(fn, dir.Fun, "path/filepath", "Dir") || len(dir.Args) != 1 ||
		nameFileParameter(fn, dir.Args[0]) == nil || !sameNameExpression(dir.Args[0], f.Path) ||
		!literal || prefix.Kind != token.STRING {
		return fmt.Errorf("write_evidence.file: временный файл должен создаваться в каталоге назначения")
	}
	pattern, err := strconv.Unquote(prefix.Value)
	if err != nil || strings.ContainsAny(pattern, "/\\\x00") {
		return fmt.Errorf("write_evidence.file.temporary_at: недопустимый шаблон имени временного файла")
	}
	pathBinding := nameFileParameter(fn, dir.Args[0])
	if len(body) < 2 || !g.nameFileErrorExit(fn, body[1], nil, openError.Obj) {
		return fmt.Errorf("write_evidence.file: после ошибки создания временного файла нужен немедленный выход")
	}
	encodeIndex := 2
	if len(body) <= encodeIndex || !g.nameFileDeferredRemoval(fn, body[encodeIndex], file.Obj) {
		return fmt.Errorf("write_evidence.file: до кодирования JSON запланируйте удаление того же временного файла")
	}
	encodeIndex++
	if len(body) <= encodeIndex {
		return fmt.Errorf("write_evidence.file.encode_at: укажите прямое кодирование JSON во временный файл")
	}
	encode, ok := body[encodeIndex].(*ast.AssignStmt)
	if !ok || (encode.Tok != token.ASSIGN && encode.Tok != token.DEFINE) || len(encode.Lhs) != 1 || len(encode.Rhs) != 1 {
		return fmt.Errorf("write_evidence.file.encode_at: укажите прямое кодирование JSON во временный файл")
	}
	encoded, callOK := encode.Rhs[0].(*ast.CallExpr)
	encodeError, errorOK := encode.Lhs[0].(*ast.Ident)
	if !callOK || !errorOK || encodeError.Obj == nil || len(encoded.Args) != 1 ||
		!g.nameFileJSONEncoder(fn, encoded, file.Obj) {
		return fmt.Errorf("write_evidence.file.encode_at: укажите прямое кодирование JSON во временный файл")
	}
	if f.EncodeAt != nameRef(fn, g.fset.Position(encoded.Pos()).Line) || pair.ActualAt != f.EncodeAt ||
		w.Value != pair.Actual || !sameNameExpression(encoded.Args[0], w.Value) || nameFileParameter(fn, encoded.Args[0]) == nil ||
		pair.Proof != nil && !sameNameExpression(encoded, pair.Proof.Expression) {
		return fmt.Errorf("write_evidence.file.encode_at: укажите фактическое выражение кодирования и его вход")
	}
	if len(body) <= encodeIndex+1 || !g.nameFileJoinedErrorExit(fn, body[encodeIndex+1], encodeError.Obj, file.Obj) {
		return fmt.Errorf("write_evidence.file: замена допустима только после проверки ошибки кодирования и закрытия временного файла")
	}
	renameIndex := encodeIndex + 2
	rename, err := g.nameTopLevelFileCall(fn, w.WriteAt, body, renameIndex, "os", "Rename")
	if err != nil || len(body) != renameIndex+1 || len(rename.Args) != 2 ||
		!nameFileMethod(rename.Args[0], "Name", file.Obj) || !nameUsesObject(rename.Args[1], pathBinding) ||
		nameFileReturn(body[renameIndex]) != rename {
		return fmt.Errorf("write_evidence.file: укажите замену назначения тем же временным файлом после проверки ошибок")
	}
	if e.Result == "checked" && !sameObjectName(nameContentWords(pair), []string{"JSON"}) {
		return fmt.Errorf("write_evidence.file: кодирование JSON не подтверждает %q", strings.Join(pair.Expected, " "))
	}
	operations[f.TemporaryAt] = append(operations[f.TemporaryAt], temporary)
	operations[f.EncodeAt] = append(operations[f.EncodeAt], encoded)
	operations[w.WriteAt] = append(operations[w.WriteAt], rename)
	return checkNameFileProofOperations(pair.Proof, operations)
}

func (g *queryGoSource) nameTopLevelFileCall(fn queryFunc, at string, body []ast.Stmt, index int, pkg, method string) (*ast.CallExpr, error) {
	call, _, err := g.call(fn, at, func(x ast.Expr) bool { return g.namePackageSelector(fn, x, pkg, method) })
	if err != nil {
		return nil, err
	}
	if len(body) <= index || body[index].Pos() > call.Pos() || call.End() > body[index].End() {
		return nil, fmt.Errorf("%s: укажите вызов %s на проверяемом шаге", at, method)
	}
	return call, nil
}

func nameFileReturn(stmt ast.Stmt) ast.Expr {
	ret, ok := stmt.(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil
	}
	return ret.Results[0]
}

func nameFileParameter(fn queryFunc, expr ast.Expr) *ast.Object {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok || id.Obj == nil {
		return nil
	}
	field, ok := id.Obj.Decl.(*ast.Field)
	if !ok || !slices.Contains(fn.node.Type.Params.List, field) {
		return nil
	}
	return id.Obj
}

func nameFileMethod(expr ast.Expr, method string, object *ast.Object) bool {
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == method && nameUsesObject(sel.X, object)
}

func (g *queryGoSource) nameFileJSONEncoder(fn queryFunc, encoded *ast.CallExpr, file *ast.Object) bool {
	method, ok := encoded.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Encode" {
		return false
	}
	create, ok := method.X.(*ast.CallExpr)
	return ok && len(create.Args) == 1 && g.namePackageSelector(fn, create.Fun, "encoding/json", "NewEncoder") &&
		nameUsesObject(create.Args[0], file)
}

func (g *queryGoSource) nameFileDeferredRemoval(fn queryFunc, stmt ast.Stmt, file *ast.Object) bool {
	deferStmt, ok := stmt.(*ast.DeferStmt)
	return ok && g.namePackageSelector(fn, deferStmt.Call.Fun, "os", "Remove") &&
		len(deferStmt.Call.Args) == 1 && nameFileMethod(deferStmt.Call.Args[0], "Name", file)
}

func (g *queryGoSource) nameFileErrorExit(fn queryFunc, stmt ast.Stmt, init ast.Stmt, err *ast.Object) bool {
	branch, ok := stmt.(*ast.IfStmt)
	if !ok || branch.Init != init || branch.Else != nil || len(branch.Body.List) != 1 ||
		!nameUsesObject(nameFileReturn(branch.Body.List[0]), err) {
		return false
	}
	condition, ok := ast.Unparen(branch.Cond).(*ast.BinaryExpr)
	return ok && condition.Op == token.NEQ &&
		(nameUsesObject(condition.X, err) && g.namePointerBuiltin(fn, condition.Y, "nil") ||
			nameUsesObject(condition.Y, err) && g.namePointerBuiltin(fn, condition.X, "nil"))
}

func (g *queryGoSource) nameFileJoinedErrorExit(fn queryFunc, stmt ast.Stmt, encodeErr, file *ast.Object) bool {
	branch, ok := stmt.(*ast.IfStmt)
	if !ok {
		return false
	}
	init, ok := branch.Init.(*ast.AssignStmt)
	if !ok || (init.Tok != token.ASSIGN && init.Tok != token.DEFINE) || len(init.Lhs) != 1 || len(init.Rhs) != 1 {
		return false
	}
	bound, ok := init.Lhs[0].(*ast.Ident)
	joined, call := init.Rhs[0].(*ast.CallExpr)
	return ok && bound.Obj != nil && call && g.namePackageSelector(fn, joined.Fun, "errors", "Join") &&
		len(joined.Args) == 2 && nameUsesObject(joined.Args[0], encodeErr) && nameFileMethod(joined.Args[1], "Close", file) &&
		g.nameFileErrorExit(fn, stmt, init, bound.Obj)
}
