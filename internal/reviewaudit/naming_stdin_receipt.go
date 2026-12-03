package reviewaudit

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
)

func (s *nameStateSource) processReceiptDecode(fn queryFunc, request *ast.CallExpr, proof *NameProcessInputPeer) bool {
	body := fn.node.Body.List
	if len(body) != 6 || len(request.Args) != 2 {
		return false
	}
	pending, ok := body[0].(*ast.AssignStmt)
	if !ok || pending.Tok != token.DEFINE || len(pending.Rhs) != 1 || pending.Rhs[0] != request || len(pending.Lhs) != 2 {
		return false
	}
	data, requestErr := pending.Lhs[0], s.object(pending.Lhs[1])
	guard, ok := body[1].(*ast.IfStmt)
	ret := processReceiptRejects(guard)
	if !ok || guard.Init != nil || ret == nil || s.object(ret) != requestErr || !s.processReceiptError(guard, requestErr) {
		return false
	}
	original := s.parameter(fn, 1)
	if !s.processReceiptParams(request.Args[1], original, proof) || !processReceiptFinalType(original, proof) {
		return false
	}
	variable, keep, final := s.processReceiptFields(body[2], original, proof)
	if variable == nil {
		return false
	}
	decode, ok := body[3].(*ast.IfStmt)
	if !ok || !s.processReceiptJSON(fn, decode, variable, data) {
		return false
	}
	match, ok := body[4].(*ast.IfStmt)
	if !ok || match.Init != nil || !s.processReceiptCompare(match.Cond, variable, keep, final, original) {
		return false
	}
	failure, ok := processReceiptRejects(match).(*ast.UnaryExpr)
	if !ok || failure.Op != token.AND {
		return false
	}
	_, validFailure := ast.Unparen(failure.X).(*ast.CompositeLit)
	success, ok := body[5].(*ast.ReturnStmt)
	return validFailure && ok && len(success.Results) == 1 && s.namePointerBuiltin(fn, success.Results[0], "nil")
}

func processReceiptRejects(guard *ast.IfStmt) ast.Expr {
	if guard == nil || guard.Else != nil || len(guard.Body.List) != 1 {
		return nil
	}
	ret, ok := guard.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil
	}
	return ast.Unparen(ret.Results[0])
}

func (s *nameStateSource) processReceiptError(guard *ast.IfStmt, err types.Object) bool {
	if err == nil {
		return false
	}
	failed, hasFailure := s.nilCondition(err, false)(guard.Cond)
	success, hasSuccess := s.nilCondition(err, true)(guard.Cond)
	return hasFailure && failed && hasSuccess && !success
}

func (s *nameStateSource) processReceiptParams(expr ast.Expr, original types.Object, proof *NameProcessInputPeer) bool {
	literal, ok := ast.Unparen(expr).(*ast.CompositeLit)
	if !ok || !sameNameExpression(literal.Type, "map[string]any") || len(literal.Elts) != 2 || original == nil {
		return false
	}
	values := map[string]ast.Expr{}
	for _, element := range literal.Elts {
		field, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return false
		}
		values[nameString(ast.Unparen(field.Key))] = field.Value
	}
	return s.object(values[proof.KeepKey]) == types.Universe.Lookup("true") && s.object(values[proof.FinalKey]) == original
}

func processReceiptFinalType(original types.Object, proof *NameProcessInputPeer) bool {
	if original == nil || proof.StatusKey == "" || proof.TextKey == "" || proof.StatusKey == proof.TextKey {
		return false
	}
	structure, ok := original.Type().Underlying().(*types.Struct)
	if !ok || structure.NumFields() != 2 {
		return false
	}
	keys := map[string]bool{}
	for i := 0; i < structure.NumFields(); i++ {
		field := structure.Field(i)
		if !field.Exported() || !types.Identical(field.Type(), types.Typ[types.String]) {
			return false
		}
		key := reflect.StructTag(structure.Tag(i)).Get("json")
		keys[key] = true
	}
	return keys[proof.StatusKey] && keys[proof.TextKey]
}

func (s *nameStateSource) processReceiptFields(stmt ast.Stmt, original types.Object, proof *NameProcessInputPeer) (types.Object, string, string) {
	declaration, ok := stmt.(*ast.DeclStmt)
	if !ok {
		return nil, "", ""
	}
	generic, ok := declaration.Decl.(*ast.GenDecl)
	if !ok || generic.Tok != token.VAR || len(generic.Specs) != 1 {
		return nil, "", ""
	}
	spec, ok := generic.Specs[0].(*ast.ValueSpec)
	if !ok || len(spec.Names) != 1 || len(spec.Values) != 0 {
		return nil, "", ""
	}
	structure, ok := spec.Type.(*ast.StructType)
	if !ok || len(structure.Fields.List) != 2 {
		return nil, "", ""
	}
	keep, final := "", ""
	for _, field := range structure.Fields.List {
		if field.Tag == nil {
			return nil, "", ""
		}
		key := reflect.StructTag(nameString(field.Tag)).Get("json")
		switch {
		case key == proof.KeepKey && len(field.Names) == 1 && sameNameExpression(field.Type, "bool"):
			keep = field.Names[0].Name
		case key == proof.FinalKey && len(field.Names) == 1:
			pointer, ok := s.TypeOf(field.Type).(*types.Pointer)
			if !ok || !types.Identical(pointer.Elem(), original.Type()) {
				return nil, "", ""
			}
			final = field.Names[0].Name
		}
	}
	if keep == "" || final == "" {
		return nil, "", ""
	}
	return s.object(spec.Names[0]), keep, final
}

func (s *nameStateSource) processReceiptJSON(fn queryFunc, decode *ast.IfStmt, variable types.Object, data ast.Expr) bool {
	init, ok := decode.Init.(*ast.AssignStmt)
	if !ok || init.Tok != token.DEFINE || len(init.Lhs) != 1 || len(init.Rhs) != 1 {
		return false
	}
	call, ok := ast.Unparen(init.Rhs[0]).(*ast.CallExpr)
	failure := s.object(init.Lhs[0])
	if !ok || len(call.Args) != 2 || !s.namePackageSelector(fn, call.Fun, "encoding/json", "Unmarshal") ||
		!s.sameStorage(call.Args[0], data) || !s.processReceiptError(decode, failure) {
		return false
	}
	address, ok := ast.Unparen(call.Args[1]).(*ast.UnaryExpr)
	if !ok || address.Op != token.AND || s.object(address.X) != variable {
		return false
	}
	abort := processReceiptRejects(decode)
	if s.object(abort) == failure {
		return true
	}
	report, ok := abort.(*ast.CallExpr)
	return ok && len(report.Args) == 2 && s.namePackageSelector(fn, report.Fun, "fmt", "Errorf") &&
		s.object(report.Args[1]) == failure
}

func (s *nameStateSource) processReceiptCompare(expr ast.Expr, variable types.Object, keep, final string, original types.Object) bool {
	outer, ok := ast.Unparen(expr).(*ast.BinaryExpr)
	if !ok || outer.Op != token.LOR {
		return false
	}
	first, ok := ast.Unparen(outer.X).(*ast.BinaryExpr)
	if !ok || first.Op != token.LOR {
		return false
	}
	flag, ok := ast.Unparen(first.X).(*ast.UnaryExpr)
	absent, hasNil := ast.Unparen(first.Y).(*ast.BinaryExpr)
	changed, mismatch := ast.Unparen(outer.Y).(*ast.BinaryExpr)
	if !ok || !hasNil || !mismatch || flag.Op != token.NOT || absent.Op != token.EQL || changed.Op != token.NEQ ||
		!s.processReceiptField(flag.X, variable, keep) || !s.processReceiptField(absent.X, variable, final) ||
		s.object(absent.Y) != types.Universe.Lookup("nil") || s.object(changed.Y) != original {
		return false
	}
	value, deref := ast.Unparen(changed.X).(*ast.StarExpr)
	return deref && s.processReceiptField(value.X, variable, final)
}

func (s *nameStateSource) processReceiptField(expr ast.Expr, variable types.Object, field string) bool {
	selection, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	return ok && s.object(selection.X) == variable && selection.Sel.Name == field
}
