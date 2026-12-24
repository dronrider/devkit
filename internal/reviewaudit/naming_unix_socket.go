package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
)

func (g *queryGoSource) checkNameUnixSocketWrite(e Evidence, fn queryFunc, write *ast.CallExpr) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	effect := pair.Proof.Effect
	method, ok := write.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Write" || len(write.Args) != 1 || write.Ellipsis.IsValid() ||
		!sameNameExpression(write.Args[0], w.Value) || !nameSettingStatement(fn, write) || !g.nameOperationReachable(fn, write) {
		return fmt.Errorf("proof.effect: укажите достижимый вызов Write с точными отправляемыми байтами")
	}
	conn, ok := ast.Unparen(method.X).(*ast.Ident)
	if !ok || conn.Obj == nil || conn.Name != pair.Actual || w.Target != conn.Name || effect.Path == "" {
		return fmt.Errorf("proof.effect: укажите сокет и путь подключения")
	}
	opened, parents, err := g.call(fn, effect.OpenAt, func(expr ast.Expr) bool { return calledName(expr) == "DialContext" })
	if err != nil || len(opened.Args) != 3 || opened.Ellipsis.IsValid() || nameSettingKey(opened.Args[1]) != "unix" ||
		!sameNameExpression(opened.Args[2], effect.Path) || !g.nameStandardSocketDialer(fn, opened) || !g.nameOperationReachable(fn, opened) {
		return fmt.Errorf("proof.effect.open_at: укажите net.Dialer.DialContext для Unix и того же пути подключения")
	}
	assignment, ok := parents[len(parents)-1].(*ast.AssignStmt)
	if !ok || assignment.Tok != token.DEFINE || conn.Obj.Decl != assignment || len(assignment.Lhs) != 2 ||
		len(assignment.Rhs) != 1 || assignment.Rhs[0] != opened || opened.End() >= write.Pos() ||
		!nameUsesObject(assignment.Lhs[0], conn.Obj) || nameFieldStatement(fn.node.Body, opened) != assignment {
		return fmt.Errorf("proof.effect.open_at: соединение должно получаться присваиванием из DialContext")
	}
	use := effect.Use
	if use.Declaration != nameRef(fn, g.fset.Position(fn.node.Pos()).Line) {
		return fmt.Errorf("proof.effect.use: укажите чтение ответа в той же функции")
	}
	read, err := g.nameCallExpression(fn, use.At, use.Expression)
	if err != nil || !g.namePackageSelector(fn, read.Fun, "io", "ReadAll") || len(read.Args) != 1 ||
		!nameSettingStatement(fn, read) || !g.nameOperationReachable(fn, read) || write.End() >= read.Pos() ||
		!nameValueUnchanged(fn.node.Body, assignment, read, conn.Name) {
		return fmt.Errorf("proof.effect.use: после отправки прочитайте ответ на том же соединении")
	}
	response := ast.Unparen(read.Args[0])
	if bound, ok := response.(*ast.CallExpr); ok && g.namePackageSelector(fn, bound.Fun, "io", "LimitReader") && len(bound.Args) == 2 {
		response = ast.Unparen(bound.Args[0])
	}
	if !nameUsesObject(response, conn.Obj) {
		return fmt.Errorf("proof.effect.use: ответ должен читать тот же сокет")
	}
	if !g.nameUnixSocketStaysOpen(fn, conn, assignment, write, response) {
		return fmt.Errorf("proof.effect: сокет закрывается или передаётся неизвестной операции до чтения ответа")
	}
	objects := nameProofObjects(pair)
	if e.Result == "checked" && len(objects) != 0 && !sameObjectName(objects, identifierWords(effect.Path)) {
		return fmt.Errorf("proof.effect: путь сокета не соответствует объекту в имени")
	}
	return checkNameWriteWordLinks(pair.Proof.Words, nameWriteLines(e, map[string]bool{
		w.WriteAt: true, effect.OpenAt: true, use.At: true,
	}))
}

func (g *queryGoSource) nameUnixSocketStaysOpen(fn queryFunc, conn *ast.Ident, opened *ast.AssignStmt, write *ast.CallExpr, response ast.Expr) bool {
	stable := true
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, parents []ast.Node) bool {
		if !stable || node.End() < opened.End() || node.Pos() >= response.End() {
			return false
		}
		id, ok := node.(*ast.Ident)
		if !ok || id.Obj != conn.Obj || id == conn || id == response {
			return true
		}
		if len(parents) >= 2 {
			selector, selected := parents[len(parents)-1].(*ast.SelectorExpr)
			call, called := parents[len(parents)-2].(*ast.CallExpr)
			if selected && called && selector.X == id && selector.Sel.Name == "Close" && call.Fun == selector && len(call.Args) == 0 {
				stable = g.nameJSONStreamCloseDeferred(fn, call, parents)
				return stable
			}
		}
		if len(parents) >= 3 && id.Pos() > write.End() {
			assertion, asserted := parents[len(parents)-1].(*ast.TypeAssertExpr)
			selector, selected := parents[len(parents)-2].(*ast.SelectorExpr)
			call, called := parents[len(parents)-3].(*ast.CallExpr)
			if asserted && selected && called && assertion.X == id && selector.X == assertion && selector.Sel.Name == "CloseWrite" && call.Fun == selector && len(call.Args) == 0 {
				ptr, ok := assertion.Type.(*ast.StarExpr)
				stable = ok && g.namePackageSelector(fn, ptr.X, "net", "UnixConn")
				return stable
			}
		}
		stable = false
		return false
	})
	return stable
}

func (g *queryGoSource) nameStandardSocketDialer(fn queryFunc, call *ast.CallExpr) bool {
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	dialer, ok := ast.Unparen(method.X).(*ast.Ident)
	if !ok || dialer.Obj == nil {
		return false
	}
	decl, ok := dialer.Obj.Decl.(*ast.AssignStmt)
	if !ok || nameFieldStatement(fn.node.Body, decl) != decl ||
		!nameValueUnchanged(fn.node.Body, decl, call, dialer.Name) {
		return false
	}
	value, ok := nameGitLocalInitializer(dialer, decl).(*ast.CompositeLit)
	return ok && g.namePackageSelector(fn, value.Type, "net", "Dialer")
}
