package reviewaudit

import (
	"go/ast"
	"go/token"
	"slices"
)

func (g *queryGoSource) namePathPointerUse(writer, reader queryFunc, write *ast.AssignStmt, field, read *ast.SelectorExpr, callAt, fieldAt string) bool {
	param, paramOK := field.X.(*ast.Ident)
	local, localOK := read.X.(*ast.Ident)
	if !paramOK || !localOK || param.Obj == nil || local.Obj == nil || write.Tok != token.ASSIGN || len(write.Lhs) != 1 ||
		!slices.Contains(writer.node.Body.List, ast.Stmt(write)) {
		return false
	}
	fields := g.namePointerFieldDeclaration(writer, param, field.Sel.Name, fieldAt)
	if fields == nil || !sameNameExpression(nameNamedStructField(fields, field.Sel.Name).Type, "string") ||
		!namePointerFieldSafe(writer.node.Body, param.Obj, fields, field.Sel.Name, nil, write, writer.node.Body.End()) {
		return false
	}
	for _, stmt := range writer.node.Body.List {
		switch stmt.(type) {
		case *ast.AssignStmt, *ast.DeclStmt:
		case *ast.ReturnStmt:
			if stmt != writer.node.Body.List[len(writer.node.Body.List)-1] {
				return false
			}
		default:
			return false
		}
	}

	slot := slices.Index(paramNames(writer.node.Type.Params), param.Name)
	call, parents, err := g.call(reader, callAt, func(expr ast.Expr) bool { return calledName(expr) == writer.node.Name.Name })
	if err != nil || slot < 0 || slot >= len(call.Args) || call.Ellipsis.IsValid() || !g.nameLocalFileCall(reader, writer, call) ||
		len(parents) < 2 || call.End() >= read.Pos() {
		return false
	}
	address, ok := ast.Unparen(call.Args[slot]).(*ast.UnaryExpr)
	invoke, direct := parents[len(parents)-1].(*ast.AssignStmt)
	def, declared := local.Obj.Decl.(*ast.AssignStmt)
	if !ok || address.Op != token.AND || !nameUsesObject(address.X, local.Obj) || !direct ||
		len(invoke.Rhs) != 1 || invoke.Rhs[0] != call || !declared || def.Tok != token.DEFINE ||
		def.End() >= call.Pos() || !slices.Contains(reader.node.Body.List, ast.Stmt(def)) ||
		!slices.Contains(reader.node.Body.List, ast.Stmt(invoke)) || len(def.Lhs) != 1 || len(def.Rhs) != 1 {
		return false
	}
	literal, initialized := ast.Unparen(def.Rhs[0]).(*ast.CompositeLit)
	paramType := param.Obj.Decl.(*ast.Field).Type.(*ast.StarExpr)
	if !initialized || !sameNameExpression(literal.Type, nameExpression(paramType.X)) {
		return false
	}
	for node := range ast.Preorder(reader.node.Body) {
		if jump, ok := node.(*ast.BranchStmt); ok && jump.Tok == token.GOTO {
			return false
		}
	}
	if !namePointerFieldSafe(reader.node.Body, local.Obj, fields, field.Sel.Name, address, nil, read.Pos()) {
		return false
	}

	for _, stmt := range reader.node.Body.List {
		loop, ok := stmt.(*ast.RangeStmt)
		if !ok || !nameNodeContains(loop.X, read) {
			continue
		}
		list, ok := ast.Unparen(loop.X).(*ast.CompositeLit)
		if !ok || !sameNameExpression(list.Type, "[]string") {
			return false
		}
		for _, item := range list.Elts {
			dir, ok := ast.Unparen(item).(*ast.CallExpr)
			if ok && g.nameDurableCall(reader, dir, "path/filepath", "Dir", 1) && ast.Unparen(dir.Args[0]) == read {
				return g.namePointerPath(reader, reader.node.Body, loop, nil)
			}
		}
	}
	return false
}
