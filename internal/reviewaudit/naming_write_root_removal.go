package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"
)

// Match the whole straight-line traversal so neither a root nor an entry can
// be rebound and neither the selection nor the marker checks can be bypassed.
func (g *queryGoSource) checkNameRootRemoval(e Evidence, fn queryFunc, remove *ast.CallExpr) error {
	w, pair := e.WriteEvidence, e.ObjectComparison
	f := w.File
	proof := pair.Proof
	if f.Role != "destination" || len(w.Calls) != 0 || f.PayloadAt != "" || f.EncodeAt != "" ||
		f.Path != w.Target || f.Path != pair.Actual || pair.ActualAt != w.WriteAt ||
		proof == nil || proof.Type != "" || len(proof.Guards) != 0 ||
		pair.EquivalentAt != "" || pair.EquivalentFlow != nil ||
		!sameNameExpression(remove, w.Value) || !sameNameExpression(remove, proof.Expression) {
		return fmt.Errorf("os.Root.RemoveAll: укажите путь записи и полный вызов удаления")
	}
	body := fn.node.Body.List
	if len(body) != 7 || !g.namePointerBuiltin(fn, nameFileReturn(body[6]), "nil") {
		return fmt.Errorf("os.Root.RemoveAll: нужен прямой обход каталога без дополнительных действий")
	}
	open, root, openErr := nameDurableBinding(body[0])
	closeRoot, deferred := body[2].(*ast.DeferStmt)
	if !g.nameDurableCall(fn, open, "os", "OpenRoot", 1) || root == nil || openErr == nil ||
		!directoryRootParameter(fn, open.Args[0]) || !g.nameFileErrorExit(fn, body[1], nil, openErr) ||
		!deferred || !nameFileMethod(closeRoot.Call, "Close", root) {
		return fmt.Errorf("os.Root.RemoveAll: откройте корень и обработайте ошибку os.OpenRoot")
	}
	read, entries, readErr := nameDurableBinding(body[3])
	loop, ranged := body[5].(*ast.RangeStmt)
	if !g.nameDurableCall(fn, read, "io/fs", "ReadDir", 2) || entries == nil || readErr == nil ||
		!nameFileMethod(read.Args[0], "FS", root) || nameString(read.Args[1]) != "." ||
		!g.nameFileErrorExit(fn, body[4], nil, readErr) || !ranged || loop.Tok != token.DEFINE ||
		nameIdentifier(loop.Key) != "_" || !nameUsesObject(loop.X, entries) || len(loop.Body.List) != 8 {
		return fmt.Errorf("os.Root.RemoveAll: требуется обход записей fs.ReadDir в том же корне")
	}
	entry, bound := loop.Value.(*ast.Ident)
	if !bound || entry.Obj == nil {
		return fmt.Errorf("os.Root.RemoveAll: укажите текущий элемент каталога")
	}
	steps := loop.Body.List
	cut, tail, found := nameDurableBinding(steps[0])
	isRun, guarded := nameRootContinue(steps[1], nil).(*ast.BinaryExpr)
	parsed, parseGuard := steps[2].(*ast.IfStmt)
	if !g.nameDurableCall(fn, cut, "strings", "CutPrefix", 2) || tail == nil || found == nil ||
		!nameFileMethod(cut.Args[0], "Name", entry.Obj) ||
		!guarded || isRun.Op != token.LOR || !nameFileMethod(nameRootNegation(isRun.X), "IsDir", entry.Obj) ||
		!nameUsesObject(nameRootNegation(isRun.Y), found) ||
		!parseGuard || !g.nameRootParsedSuffix(fn, parsed, tail) {
		return fmt.Errorf("os.Root.RemoveAll: отберите каталог с префиксом и числовым суффиксом")
	}
	stat, marker, statErr := nameDurableBinding(steps[3])
	if !nameDurableMethod(stat, "Lstat", root, 1) || marker == nil || statErr == nil ||
		!g.nameRootMarkerMissing(fn, nameRootContinue(steps[4], nil), statErr) ||
		!g.nameFileErrorExit(fn, steps[5], nil, statErr) {
		return fmt.Errorf("os.Root.RemoveAll: нужен Lstat маркера в том же корне с проверкой ошибки")
	}
	join, joined := stat.Args[0].(*ast.CallExpr)
	if !joined || !g.nameDurableCall(fn, join, "path/filepath", "Join", 2) ||
		!nameFileMethod(join.Args[0], "Name", entry.Obj) || !nameRootPathComponent(cut.Args[1]) ||
		!nameRootPathComponent(join.Args[1]) {
		return fmt.Errorf("os.Root.RemoveAll: путь маркера должен быть внутри текущего элемента каталога")
	}
	if !g.nameRootMarkerGuard(fn, nameRootContinue(steps[6], nil), marker) {
		return fmt.Errorf("os.Root.RemoveAll: проверьте тип, режим, размер и владельца маркера")
	}
	if !nameDurableMethod(remove, "RemoveAll", root, 1) || !nameFileMethod(remove.Args[0], "Name", entry.Obj) ||
		!sameNameExpression(remove.Args[0], f.Path) || g.nameDurableGuard(fn, steps[7], 1, nil, statErr) != remove {
		return fmt.Errorf("os.Root.RemoveAll: удалите ту же запись из того же корня и верните ошибку")
	}
	operations := map[string][]ast.Node{}
	for _, node := range []ast.Node{open, read, loop.X, cut, steps[1], parsed, stat, steps[4], steps[6], remove} {
		at := nameRef(fn, g.fset.Position(node.Pos()).Line)
		operations[at] = append(operations[at], node)
	}
	if err := checkNameFileProofOperations(proof, operations); err != nil {
		return err
	}
	return checkNamePromisedWrite(e, fn)
}

func nameRootContinue(stmt ast.Stmt, init ast.Stmt) ast.Expr {
	branch, ok := stmt.(*ast.IfStmt)
	if !ok || branch.Init != init || branch.Else != nil || len(branch.Body.List) != 1 {
		return nil
	}
	skip, ok := branch.Body.List[0].(*ast.BranchStmt)
	if !ok || skip.Tok != token.CONTINUE || skip.Label != nil {
		return nil
	}
	return branch.Cond
}

func nameRootNegation(expr ast.Expr) ast.Expr {
	not, ok := ast.Unparen(expr).(*ast.UnaryExpr)
	if ok && not.Op == token.NOT {
		return not.X
	}
	return nil
}

func (g *queryGoSource) nameRootParsedSuffix(fn queryFunc, branch *ast.IfStmt, suffix *ast.Object) bool {
	init, ok := branch.Init.(*ast.AssignStmt)
	if !ok || init.Tok != token.DEFINE || len(init.Lhs) != 2 || len(init.Rhs) != 1 || nameIdentifier(init.Lhs[0]) != "_" {
		return false
	}
	err, _ := init.Lhs[1].(*ast.Ident)
	call, _ := init.Rhs[0].(*ast.CallExpr)
	cond, checked := nameRootContinue(branch, init).(*ast.BinaryExpr)
	return err != nil && err.Obj != nil && err.Obj.Decl == init && g.nameDurableCall(fn, call, "strconv", "ParseUint", 3) &&
		nameUsesObject(call.Args[0], suffix) && sameNameExpression(call.Args[1], "10") && sameNameExpression(call.Args[2], "32") &&
		checked && cond.Op == token.NEQ && nameUsesObject(cond.X, err.Obj) && g.namePointerBuiltin(fn, cond.Y, "nil")
}

func (g *queryGoSource) nameRootMarkerMissing(fn queryFunc, cond ast.Expr, err *ast.Object) bool {
	call, _ := ast.Unparen(cond).(*ast.CallExpr)
	return g.nameDurableCall(fn, call, "errors", "Is", 2) &&
		nameUsesObject(call.Args[0], err) && g.namePackageSelector(fn, call.Args[1], "os", "ErrNotExist")
}

func nameRootPathComponent(expr ast.Expr) bool {
	value := nameString(expr)
	if id, ok := expr.(*ast.Ident); ok && id.Obj != nil && id.Obj.Kind == ast.Con {
		if spec, ok := id.Obj.Decl.(*ast.ValueSpec); ok && len(spec.Names) == 1 && len(spec.Values) == 1 {
			value = nameString(spec.Values[0])
		}
	}
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, "/\\\x00")
}

func (g *queryGoSource) nameRootMarkerGuard(fn queryFunc, cond ast.Expr, marker *ast.Object) bool {
	ownerCheck, ok := ast.Unparen(cond).(*ast.BinaryExpr)
	if !ok || ownerCheck.Op != token.LOR || !g.nameRootMarkerOwner(fn, ownerCheck.Y, marker) {
		return false
	}
	sizeCheck, ok := ownerCheck.X.(*ast.BinaryExpr)
	if !ok || sizeCheck.Op != token.LOR || !nameRootMarkerProperty(sizeCheck.Y, "Size", "", "0", marker) {
		return false
	}
	modeCheck, ok := sizeCheck.X.(*ast.BinaryExpr)
	if !ok || modeCheck.Op != token.LOR || !nameRootMarkerProperty(modeCheck.Y, "Perm", "Mode", "0600", marker) {
		return false
	}
	return nameRootMarkerMethod(nameRootNegation(modeCheck.X), "IsRegular", "Mode", marker)
}

func nameRootMarkerProperty(expr ast.Expr, method, receiver, wanted string, marker *ast.Object) bool {
	cond, ok := expr.(*ast.BinaryExpr)
	if !ok || cond.Op != token.NEQ || !sameNameExpression(cond.Y, wanted) {
		return false
	}
	if receiver == "" {
		return nameFileMethod(cond.X, method, marker)
	}
	return nameRootMarkerMethod(cond.X, method, receiver, marker)
}

func nameRootMarkerMethod(expr ast.Expr, method, receiver string, marker *ast.Object) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == method && nameFileMethod(sel.X, receiver, marker)
}

func (g *queryGoSource) nameRootMarkerOwner(fn queryFunc, expr ast.Expr, marker *ast.Object) bool {
	cond, ok := expr.(*ast.BinaryExpr)
	if !ok || cond.Op != token.NEQ {
		return false
	}
	uid, ok := cond.X.(*ast.SelectorExpr)
	toUID, converted := cond.Y.(*ast.CallExpr)
	if !ok || uid.Sel.Name != "Uid" || !converted || len(toUID.Args) != 1 || !g.namePointerBuiltin(fn, toUID.Fun, "uint32") {
		return false
	}
	stat, asserted := uid.X.(*ast.TypeAssertExpr)
	if !asserted || !nameFileMethod(stat.X, "Sys", marker) {
		return false
	}
	pointer, ok := stat.Type.(*ast.StarExpr)
	geteuid, call := toUID.Args[0].(*ast.CallExpr)
	return ok && g.namePackageSelector(fn, pointer.X, "syscall", "Stat_t") && call &&
		g.nameDurableCall(fn, geteuid, "os", "Geteuid", 0)
}
