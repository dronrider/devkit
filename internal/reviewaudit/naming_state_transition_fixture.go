package reviewaudit

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

// Resolve fixture scalars from local bindings and single-return value constructors.
// A changed argument or a different member of the fixture is a different generation.
func (s *nameStateSource) transitionFixtureScalar(test queryFunc, invoke *ast.CallExpr, initializer ast.Expr, field types.Object) constant.Value {
	active := make(map[ast.Expr]bool)
	var resolve func(ast.Expr, []types.Object, map[types.Object]ast.Expr) constant.Value
	resolve = func(expr ast.Expr, path []types.Object, arguments map[types.Object]ast.Expr) constant.Value {
		expr = ast.Unparen(expr)
		if expr == nil || active[expr] {
			return nil
		}
		active[expr] = true
		defer delete(active, expr)
		if len(path) == 0 && s.Types[expr].Value != nil {
			return s.Types[expr].Value
		}
		switch node := expr.(type) {
		case *ast.Ident:
			if arg, ok := arguments[s.object(node)]; ok {
				return resolve(arg, path, arguments)
			}
			for _, stmt := range test.node.Body.List {
				decl, ok := stmt.(*ast.AssignStmt)
				if !ok || decl.Tok != token.DEFINE || len(decl.Lhs) != 1 || len(decl.Rhs) != 1 || !s.sameStorage(decl.Lhs[0], node) || decl.End() >= invoke.Pos() ||
					!s.transitionFixtureBindingStable(test, invoke, decl, node) {
					continue
				}
				for _, field := range path {
					if !s.mapFieldStable(test.node.Body, decl.End(), invoke.Pos(), field) {
						return nil
					}
				}
				return resolve(decl.Rhs[0], path, nil)
			}
		case *ast.SelectorExpr:
			member := s.selection(node)
			if member != nil && member.Kind() == types.FieldVal && len(member.Index()) == 1 {
				return resolve(node.X, append([]types.Object{member.Obj()}, path...), arguments)
			}
		case *ast.CompositeLit:
			if len(path) > 0 {
				for _, member := range node.Elts {
					kv, ok := member.(*ast.KeyValueExpr)
					if ok && s.object(kv.Key) == path[0] {
						return resolve(kv.Value, path[1:], arguments)
					}
				}
			}
		case *ast.UnaryExpr:
			if node.Op == token.AND {
				return resolve(node.X, path, arguments)
			}
		case *ast.CallExpr:
			result, bindings := s.transitionFixtureConstructor(node)
			return resolve(result, path, bindings)
		}
		return nil
	}
	return resolve(initializer, []types.Object{field}, nil)
}

func (s *nameStateSource) transitionFixtureConstructor(call *ast.CallExpr) (ast.Expr, map[types.Object]ast.Expr) {
	callee, ok := s.object(call.Fun).(*types.Func)
	if !ok || call.Ellipsis.IsValid() {
		return nil, nil
	}
	fn, key := s.transitionFunction(callee)
	if fn == nil || fn.Recv != nil || fn.Body == nil || len(fn.Body.List) != 1 || len(paramNames(fn.Type.Params)) != len(call.Args) {
		return nil, nil
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil, nil
	}
	bindings := make(map[types.Object]ast.Expr, len(call.Args))
	for i, arg := range call.Args {
		bindings[s.parameter(key, i)] = arg
	}
	return ret.Results[0], bindings
}

func (s *nameStateSource) transitionFixtureBindingStable(test queryFunc, invoke *ast.CallExpr, decl *ast.AssignStmt, binding *ast.Ident) bool {
	valid := true
	ast.PreorderStack(test.node.Body, nil, func(n ast.Node, parents []ast.Node) bool {
		if !valid || n == nil || n.Pos() >= invoke.Pos() {
			return false
		}
		if n.Pos() < decl.End() {
			return true
		}
		switch x := n.(type) {
		case *ast.AssignStmt:
			for _, lhs := range x.Lhs {
				_, indirect := ast.Unparen(lhs).(*ast.StarExpr)
				if indirect || s.sameStorage(lhs, binding) {
					valid = false
				}
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND && s.sameStorage(x.X, binding) {
				parent, ancestors := nameStateParent(parents)
				_, directMember := parent.(*ast.KeyValueExpr)
				container, _ := nameStateParent(ancestors)
				_, literal := container.(*ast.CompositeLit)
				comparison, compares := parent.(*ast.BinaryExpr)
				valid = directMember && literal || compares && (comparison.Op == token.EQL || comparison.Op == token.NEQ)
			}
		}
		return valid
	})
	return valid
}

func (s *nameStateSource) transitionFixtureHasEntry(test queryFunc, invoke *ast.CallExpr, read *ast.IndexExpr) bool {
	fixture := s.transitionFixture(test, invoke, read.X)
	field := s.selection(read.X)
	if fixture == nil || field == nil {
		return false
	}
	for _, elem := range fixture.Elts {
		member, ok := elem.(*ast.KeyValueExpr)
		if !ok || s.object(member.Key) != field.Obj() {
			continue
		}
		entries, ok := ast.Unparen(member.Value).(*ast.CompositeLit)
		if !ok {
			return false
		}
		for _, elem := range entries.Elts {
			entry, ok := elem.(*ast.KeyValueExpr)
			if ok && s.transitionKey(entry.Key, read.Index) {
				return true
			}
		}
	}
	return false
}

// The generation comparison stays valid throughout the remaining guard.
// Calls in that guard may only read from locally available objects.
func (s *nameStateSource) transitionPureGuard(node ast.Node, active map[types.Object]bool) bool {
	for n := range ast.Preorder(node) {
		switch x := n.(type) {
		case *ast.CallExpr:
			callee := s.object(x.Fun)
			if member := s.selection(x.Fun); member != nil && member.Kind() == types.MethodVal {
				callee = member.Obj()
			}
			if _, ok := callee.(*types.Func); !ok || active[callee] {
				return false
			}
			fn, _ := s.transitionFunction(callee)
			if fn == nil || fn.Body == nil {
				return false
			}
			active[callee] = true
			pure := s.transitionPureGuard(fn.Body, active)
			delete(active, callee)
			if !pure {
				return false
			}
		case *ast.AssignStmt:
			if x.Tok != token.DEFINE {
				return false
			}
		case *ast.Ident:
			if v, ok := s.object(x).(*types.Var); ok && v.Pkg() != nil && v.Parent() == v.Pkg().Scope() {
				return false
			}
		case *ast.UnaryExpr:
			if x.Op == token.ARROW {
				return false
			}
		case *ast.GoStmt, *ast.DeferStmt, *ast.SendStmt, *ast.IncDecStmt, *ast.FuncLit, *ast.RangeStmt, *ast.ForStmt:
			return false
		}
	}
	return true
}

func (s *nameStateSource) transitionFunction(callee types.Object) (*ast.FuncDecl, queryFunc) {
	for key, file := range s.files {
		if s.fset.Position(file.Pos()).Filename != s.fset.Position(callee.Pos()).Filename {
			continue
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if ok && s.Defs[fn.Name] == callee {
				key.node = fn
				return fn, key
			}
		}
	}
	return nil, queryFunc{}
}

func (s *nameStateSource) transitionMatchingGuardCalls(writer, test queryFunc, invoke *ast.CallExpr, written, event, condition ast.Expr) bool {
	comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok {
		return s.transitionNoCalls(condition)
	}
	if comparison.Op == token.LAND {
		return s.transitionMatchingGuardCalls(writer, test, invoke, written, event, comparison.X) &&
			s.transitionMatchingGuardCalls(writer, test, invoke, written, event, comparison.Y)
	}
	if s.transitionNoCalls(comparison) {
		return true
	}
	firstCall, first := ast.Unparen(comparison.X).(*ast.CallExpr)
	secondCall, second := ast.Unparen(comparison.Y).(*ast.CallExpr)
	if comparison.Op != token.EQL || !first || !second || len(firstCall.Args) != 0 || len(secondCall.Args) != 0 {
		return false
	}
	firstMethod, secondMethod := s.selection(firstCall.Fun), s.selection(secondCall.Fun)
	if firstMethod == nil || secondMethod == nil || firstMethod.Kind() != types.MethodVal || secondMethod.Kind() != types.MethodVal || firstMethod.Obj() != secondMethod.Obj() {
		return false
	}
	saved := ast.Unparen(firstCall.Fun).(*ast.SelectorExpr).X
	current := ast.Unparen(secondCall.Fun).(*ast.SelectorExpr).X
	if s.sameStorage(saved, transitionRoot(event)) {
		saved, current = current, saved
	}
	if !s.sameStorage(current, transitionRoot(event)) || !s.transitionObservedValue(saved, written) {
		return false
	}
	actor := s.argument(writer, invoke, s.object(transitionRoot(written)))
	fixture := s.transitionFixture(test, invoke, actor)
	if fixture == nil {
		return false
	}
	initializer := s.transitionLiteralMember(fixture, saved)
	address, ok := ast.Unparen(initializer).(*ast.UnaryExpr)
	return ok && address.Op == token.AND && s.sameStorage(address.X, s.argument(writer, invoke, s.object(current)))
}

func (s *nameStateSource) transitionNoCalls(expr ast.Expr) bool {
	for n := range ast.Preorder(expr) {
		if _, call := n.(*ast.CallExpr); call {
			return false
		}
	}
	return true
}

func (s *nameStateSource) transitionLiteralMember(fixture ast.Expr, field ast.Expr) ast.Expr {
	selection := s.selection(field)
	if selection == nil {
		return fixture
	}
	previous := s.transitionLiteralMember(fixture, ast.Unparen(field).(*ast.SelectorExpr).X)
	literal, ok := ast.Unparen(previous).(*ast.CompositeLit)
	if !ok {
		return nil
	}
	for _, element := range literal.Elts {
		kv, ok := element.(*ast.KeyValueExpr)
		if ok && s.object(kv.Key) == selection.Obj() {
			return kv.Value
		}
	}
	return nil
}
