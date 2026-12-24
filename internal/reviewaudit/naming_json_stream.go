package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
)

func (g *queryGoSource) checkNameJSONStream(e Evidence, fn queryFunc, encode *ast.CallExpr) error {
	pair, write := e.ObjectComparison, e.WriteEvidence
	method, ok := ast.Unparen(encode.Fun).(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Encode" || len(encode.Args) != 1 || encode.Ellipsis.IsValid() ||
		!sameNameExpression(encode.Args[0], write.Value) || !g.nameOperationReachable(fn, encode) {
		return fmt.Errorf("proof.effect: укажите достижимое кодирование точного значения JSON")
	}
	encoder, ok := ast.Unparen(method.X).(*ast.CallExpr)
	if !ok || len(encoder.Args) != 1 || encoder.Ellipsis.IsValid() ||
		!g.namePackageSelector(fn, encoder.Fun, "encoding/json", "NewEncoder") ||
		!sameNameExpression(encoder.Args[0], write.Target) || calledName(encoder.Args[0]) != pair.Actual {
		return fmt.Errorf("write_evidence.target: укажите фактический поток json.NewEncoder")
	}
	output, openAt := ast.Unparen(encoder.Args[0]), pair.Proof.Effect.OpenAt
	if g.namePackageSelector(fn, output, "os", "Stdout") {
		if openAt != "" {
			return fmt.Errorf("proof.effect.open_at: os.Stdout используется напрямую")
		}
		for node := range ast.Preorder(fn.node.Body) {
			if node.Pos() >= encode.Pos() {
				break
			}
			if sel, ok := node.(*ast.SelectorExpr); ok && g.namePackageSelector(fn, sel, "os", "Stdout") {
				return fmt.Errorf("proof.effect: os.Stdout должен оставаться исходным выходным потоком до Encode")
			}
		}
	} else {
		conn, ok := output.(*ast.Ident)
		if !ok || !g.nameJSONUnixConnection(fn, conn, openAt, encode) ||
			!g.nameJSONStreamUnchanged(fn, conn, encode) {
			return fmt.Errorf("proof.effect: укажите тот же открытый UnixConn без подмены или закрытия до Encode")
		}
	}
	if objects := nameProofObjects(pair); e.Result == "checked" && len(objects) != 0 &&
		!sameObjectName(objects, identifierWords(pair.Actual)) {
		return fmt.Errorf("proof.effect: имя объекта должно соответствовать фактическому потоку")
	}
	return checkNameWriteWordLinks(pair.Proof.Words, nameWriteLines(e, map[string]bool{write.WriteAt: true, openAt: true}))
}

func (g *queryGoSource) nameJSONUnixConnection(fn queryFunc, conn *ast.Ident, openAt string, encode *ast.CallExpr) bool {
	if openAt == "" {
		return g.nameJSONStreamParameter(fn, conn, "UnixConn")
	}
	if conn.Obj == nil {
		return false
	}
	binding, ok := conn.Obj.Decl.(*ast.AssignStmt)
	if !ok || binding.Tok != token.DEFINE || len(binding.Lhs) != 2 || len(binding.Rhs) != 1 ||
		!nameUsesObject(binding.Lhs[0], conn.Obj) ||
		nameRef(fn, g.fset.Position(binding.Pos()).Line) != openAt {
		return false
	}
	accept, ok := ast.Unparen(binding.Rhs[0]).(*ast.CallExpr)
	if !ok || len(accept.Args) != 0 || !g.nameOperationReachable(fn, accept) {
		return false
	}
	method, ok := ast.Unparen(accept.Fun).(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "AcceptUnix" {
		return false
	}
	listener, ok := ast.Unparen(method.X).(*ast.Ident)
	return ok && g.nameJSONStreamParameter(fn, listener, "UnixListener") &&
		namePointerResultStable(fn.node.Body, fn.node.Type.Params, accept, listener.Obj) &&
		g.nameFlockChecksOpen(fn, binding, encode)
}

func (g *queryGoSource) nameJSONStreamParameter(fn queryFunc, id *ast.Ident, typ string) bool {
	if id.Obj == nil {
		return false
	}
	field, ok := id.Obj.Decl.(*ast.Field)
	if !ok || !slices.Contains(fn.node.Type.Params.List, field) {
		return false
	}
	ptr, ok := ast.Unparen(field.Type).(*ast.StarExpr)
	return ok && g.namePackageSelector(fn, ptr.X, "net", typ)
}

func (g *queryGoSource) nameJSONStreamUnchanged(fn queryFunc, conn *ast.Ident, encode *ast.CallExpr) bool {
	stable := true
	binding, _ := conn.Obj.Decl.(ast.Node)
	ast.PreorderStack(fn.node.Body, nil, func(n ast.Node, stack []ast.Node) bool {
		if !stable || n.Pos() >= encode.Pos() {
			return false
		}
		id, ok := n.(*ast.Ident)
		if !ok || id.Obj != conn.Obj || binding != nil && nameStateContains(binding, id) {
			return true
		}
		if len(stack) < 2 {
			stable = false
			return false
		}
		parent := stack[len(stack)-1]
		if call, ok := parent.(*ast.CallExpr); ok {
			stable = g.nameJSONStreamRead(fn, call, id)
			return stable
		}
		sel, isField := parent.(*ast.SelectorExpr)
		call, isCall := stack[len(stack)-2].(*ast.CallExpr)
		if !isField || !isCall || call.Fun != sel || sel.X != id {
			stable = false
			return false
		}
		switch sel.Sel.Name {
		case "SetDeadline", "SetReadDeadline", "SetWriteDeadline":
			stable = len(call.Args) == 1
		case "Close":
			stable = len(call.Args) == 0 && g.nameJSONStreamCloseDeferred(fn, call, stack)
		default:
			stable = false
		}
		return stable
	})
	return stable
}

func (g *queryGoSource) nameJSONStreamCloseDeferred(fn queryFunc, call *ast.CallExpr, stack []ast.Node) bool {
	if len(stack) >= 3 {
		if deferred, ok := stack[len(stack)-3].(*ast.DeferStmt); ok {
			return deferred.Call == call && slices.Contains(fn.node.Body.List, ast.Stmt(deferred))
		}
	}
	for i, node := range stack {
		callback, ok := node.(*ast.FuncLit)
		if !ok || i == 0 {
			continue
		}
		after, ok := stack[i-1].(*ast.CallExpr)
		return ok && len(after.Args) == 2 && after.Args[1] == callback &&
			g.namePackageSelector(fn, after.Fun, "context", "AfterFunc")
	}
	return false
}

func (g *queryGoSource) nameJSONStreamRead(fn queryFunc, call *ast.CallExpr, conn *ast.Ident) bool {
	if len(call.Args) != 1 || call.Args[0] != conn {
		return false
	}
	if g.namePackageSelector(fn, call.Fun, "io", "ReadAll") {
		return true
	}
	callee, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok || callee.Obj == nil {
		return false
	}
	decl, ok := callee.Obj.Decl.(*ast.FuncDecl)
	if !ok || decl.Body == nil || decl.Recv != nil || len(decl.Type.Params.List) != 1 {
		return false
	}
	parameter := decl.Type.Params.List[0]
	if len(parameter.Names) != 1 || !g.namePackageSelector(fn, parameter.Type, "io", "Reader") {
		return false
	}
	reader, reads := parameter.Names[0].Obj, 0
	ast.PreorderStack(decl.Body, nil, func(node ast.Node, stack []ast.Node) bool {
		id, ok := node.(*ast.Ident)
		if !ok || id.Obj != reader {
			return reads >= 0
		}
		if reads != 0 || len(stack) < 2 {
			reads = -1
			return false
		}
		limit, limits := stack[len(stack)-1].(*ast.CallExpr)
		all, allReads := stack[len(stack)-2].(*ast.CallExpr)
		if !limits || !allReads || len(limit.Args) != 2 || limit.Args[0] != id ||
			len(all.Args) != 1 || all.Args[0] != limit ||
			!g.namePackageSelector(fn, limit.Fun, "io", "LimitReader") ||
			!g.namePackageSelector(fn, all.Fun, "io", "ReadAll") {
			reads = -1
			return false
		}
		reads++
		return true
	})
	return reads == 1
}
