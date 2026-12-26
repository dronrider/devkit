package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

type NameAssignmentHandler struct {
	RegisterAt string `json:"register_at"`
	Middleware string `json:"middleware,omitempty"`
	ServeHTTP  string `json:"serve_http"`
}

func (g *queryGoSource) checkNameAssignmentHandler(fn, reader queryFunc, write *ast.AssignStmt, field *ast.SelectorExpr, proof *NameAssignmentWrite) error {
	scope, err := g.nameStateSource(fn)
	if err != nil {
		return err
	}
	source, ok := field.X.(*ast.Ident)
	if !ok || source.Obj == nil || ast.IsExported(field.Sel.Name) ||
		!scope.nameFreshAssignmentInstance(fn, field, source.Obj, write) ||
		!slices.Contains(fn.node.Body.List, ast.Stmt(write)) || !scope.reachable(fn, write) {
		return assignmentHandlerError("покажите достижимую инициализацию поля нового экземпляра")
	}
	owner := scope.TypeOf(source)
	readReceiver := scope.handlerReceiver(reader, owner)
	selected := scope.Selections[field]
	if readReceiver == nil || selected == nil {
		return assignmentHandlerError("покажите метод того же типа экземпляра")
	}
	read, err := scope.nameNodeAt(reader, proof.Use.At, func(node ast.Node) bool {
		ref, ok := node.(*ast.SelectorExpr)
		return ok && nameUsesObject(ref.X, readReceiver.Obj) && sameNameExpression(ref, proof.Use.Expression) &&
			scope.Selections[ref] != nil && scope.Selections[ref].Obj() == selected.Obj() &&
			!nameIsAssignmentTarget(reader, ref) && scope.reachable(reader, ref)
	})
	if err != nil || !handlerHasSupportedControlFlow(reader.node.Body) {
		return assignmentHandlerError("покажите чтение записанного поля в обработчике")
	}

	register, _, err := scope.call(fn, proof.Handler.RegisterAt, func(expr ast.Expr) bool {
		return calledName(expr) == "HandleFunc"
	})
	if err != nil || len(register.Args) != 2 || nameSettingKey(register.Args[0]) == "" ||
		register.Pos() <= write.End() || !scope.reachable(fn, register) {
		return assignmentHandlerError("покажите регистрацию маршрута после инициализации поля")
	}
	registration := nameFieldStatement(fn.node.Body, register)
	statement, direct := registration.(*ast.ExprStmt)
	if !direct || statement.X != register {
		return assignmentHandlerError("зарегистрируйте обработчик прямым вызовом")
	}
	mux := assignmentHandlerMux(register, source.Obj, "HandleFunc")
	if mux == nil || ast.IsExported(mux.Sel.Name) || !scope.freshHandlerMux(fn, source, mux.Sel.Name) {
		return assignmentHandlerError("зарегистрируйте обработчик на новом http.ServeMux того же экземпляра")
	}
	if !scope.assignmentHandlerCallback(fn, reader, source, register.Args[1], proof.Handler.Middleware) {
		return assignmentHandlerError("свяжите обработчик с тем же экземпляром через регистрацию и обёртку")
	}
	if !scope.assignmentHandlerServe(fn, owner, mux.Sel.Name, proof.Handler.ServeHTTP) {
		return assignmentHandlerError("покажите ServeHTTP, передающий запрос зарегистрированному mux")
	}
	result := scope.assignmentHandlerReturn(fn, source)
	if result == nil || result.Pos() <= register.End() || read == nil ||
		!scope.assignmentHandlerStorage(fn, owner, field, mux.Sel.Name, write, result) {
		return assignmentHandlerError("верните зарегистрированный экземпляр и сохраните поле и mux до чтения")
	}
	return nil
}

func assignmentHandlerError(message string) error {
	return fmt.Errorf("proof.assignment.handler: %s", message)
}

func (s *nameStateSource) typedHandlerDeclaration(ref string) (queryFunc, bool) {
	file, line, base, err := evidenceLocation(ref)
	if err != nil {
		return queryFunc{}, false
	}
	tree := s.files[queryFunc{file: file, base: base}]
	if tree == nil {
		return queryFunc{}, false
	}
	for _, item := range tree.Decls {
		decl, ok := item.(*ast.FuncDecl)
		if ok && decl.Body != nil && s.Defs[decl.Name] != nil && s.fset.Position(decl.Pos()).Line == line {
			return queryFunc{file: file, base: base, node: decl}, true
		}
	}
	return queryFunc{}, false
}

func (s *nameStateSource) handlerReceiver(fn queryFunc, owner types.Type) *ast.Ident {
	if owner == nil || fn.node.Recv == nil || len(fn.node.Recv.List) != 1 || len(fn.node.Recv.List[0].Names) != 1 {
		return nil
	}
	receiver := fn.node.Recv.List[0].Names[0]
	if receiver.Obj == nil || !types.Identical(s.TypeOf(receiver), owner) {
		return nil
	}
	return receiver
}

func (s *nameStateSource) freshHandlerMux(fn queryFunc, source *ast.Ident, field string) bool {
	binding, ok := source.Obj.Decl.(*ast.AssignStmt)
	if !ok || len(binding.Lhs) != 1 || len(binding.Rhs) != 1 || !slices.Contains(fn.node.Body.List, ast.Stmt(binding)) {
		return false
	}
	address, ok := ast.Unparen(binding.Rhs[0]).(*ast.UnaryExpr)
	if !ok || address.Op != token.AND {
		return false
	}
	literal, ok := ast.Unparen(address.X).(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, item := range literal.Elts {
		key, ok := item.(*ast.KeyValueExpr)
		if !ok || nameIdentifier(key.Key) != field {
			continue
		}
		call, ok := ast.Unparen(key.Value).(*ast.CallExpr)
		return ok && len(call.Args) == 0 && s.namePackageSelector(fn, call.Fun, "net/http", "NewServeMux")
	}
	return false
}

func assignmentHandlerMux(call *ast.CallExpr, receiver *ast.Object, method string) *ast.SelectorExpr {
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != method {
		return nil
	}
	mux, ok := ast.Unparen(selector.X).(*ast.SelectorExpr)
	if !ok || !nameUsesObject(mux.X, receiver) {
		return nil
	}
	return mux
}

func (s *nameStateSource) assignmentHandlerCallback(fn, reader queryFunc, source *ast.Ident, value ast.Expr, middleware string) bool {
	directMethod := func(expr ast.Expr, method queryFunc) bool {
		sel, ok := ast.Unparen(expr).(*ast.SelectorExpr)
		return ok && nameUsesObject(sel.X, source.Obj) && s.Selections[sel] != nil &&
			s.Selections[sel].Obj() == s.Defs[method.node.Name]
	}
	if middleware == "" {
		return directMethod(value, reader) &&
			s.assignmentHTTPParameter(reader, nameHTTPParameter(reader, 0), 0) &&
			s.assignmentHTTPParameter(reader, nameHTTPParameter(reader, 1), 1)
	}
	wrapper, declared := s.typedHandlerDeclaration(middleware)
	call, ok := ast.Unparen(value).(*ast.CallExpr)
	if !ok || !declared || wrapper.base != fn.base || s.handlerReceiver(wrapper, s.TypeOf(source)) == nil ||
		len(call.Args) != 1 || !directMethod(call.Fun, wrapper) || !directMethod(call.Args[0], reader) ||
		len(wrapper.node.Body.List) != 1 {
		return false
	}
	next := nameHTTPParameter(wrapper, 0)
	callback, ok := nameFileReturn(wrapper.node.Body.List[0]).(*ast.FuncLit)
	if next == nil || next.Obj == nil || !ok || len(callback.Body.List) == 0 || !handlerHasSupportedControlFlow(callback.Body) {
		return false
	}
	handler := nameProofCallback(wrapper, callback)
	end, ok := callback.Body.List[len(callback.Body.List)-1].(*ast.ExprStmt)
	if !ok {
		return false
	}
	dispatch, ok := end.X.(*ast.CallExpr)
	if !ok || len(dispatch.Args) < 2 || !nameUsesObject(dispatch.Fun, next.Obj) || !s.reachable(handler, dispatch) ||
		nameAssignmentBindingUsed(callback.Body, callback.Body, end, next.Obj) {
		return false
	}
	for i := range 2 {
		arg := nameHTTPParameter(handler, i)
		if !s.assignmentHTTPParameter(handler, arg, i) || !nameUsesObject(dispatch.Args[i], arg.Obj) ||
			!nameHTTPParameterStable(handler, arg.Obj, dispatch) {
			return false
		}
	}
	return true
}

func (s *nameStateSource) assignmentHandlerServe(fn queryFunc, owner types.Type, mux, declaration string) bool {
	server, declared := s.typedHandlerDeclaration(declaration)
	if !declared || server.base != fn.base || server.node.Name.Name != "ServeHTTP" || len(server.node.Body.List) != 1 {
		return false
	}
	receiver := s.handlerReceiver(server, owner)
	stmt, ok := server.node.Body.List[0].(*ast.ExprStmt)
	if receiver == nil || !ok {
		return false
	}
	call, ok := stmt.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 2 {
		return false
	}
	selected := assignmentHandlerMux(call, receiver.Obj, "ServeHTTP")
	if selected == nil || selected.Sel.Name != mux {
		return false
	}
	for i := range 2 {
		arg := nameHTTPParameter(server, i)
		if !s.assignmentHTTPParameter(server, arg, i) || !nameUsesObject(call.Args[i], arg.Obj) {
			return false
		}
	}
	return true
}

func (s *nameStateSource) assignmentHTTPParameter(fn queryFunc, arg *ast.Ident, slot int) bool {
	if slot == 0 {
		return s.nameHTTPParam(fn, arg, slot)
	}
	if arg == nil || !s.nameParamUse(fn, arg, slot) {
		return false
	}
	field, ok := arg.Obj.Decl.(*ast.Field)
	if !ok {
		return false
	}
	pointer, ok := ast.Unparen(field.Type).(*ast.StarExpr)
	return ok && s.namePackageSelector(fn, pointer.X, "net/http", "Request")
}

func (s *nameStateSource) assignmentHandlerReturn(fn queryFunc, receiver *ast.Ident) *ast.ReturnStmt {
	body := fn.node.Body
	end, ok := body.List[len(body.List)-1].(*ast.ReturnStmt)
	if !ok || len(end.Results) == 0 || !nameUsesObject(end.Results[0], receiver.Obj) ||
		!s.reachable(fn, end) || !handlerHasSupportedControlFlow(body) {
		return nil
	}
	valid := true
	ast.Inspect(body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			valid = valid && len(node.Results) > 0 &&
				(node == end || s.object(node.Results[0]) == types.Universe.Lookup("nil"))
		}
		return valid
	})
	if !valid {
		return nil
	}
	return end
}

func handlerHasSupportedControlFlow(body *ast.BlockStmt) bool {
	for node := range ast.Preorder(body) {
		switch x := node.(type) {
		case *ast.BranchStmt:
			if x.Tok == token.GOTO {
				return false
			}
		case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			return false
		}
	}
	return true
}

func (s *nameStateSource) assignmentHandlerStorage(fn queryFunc, owner types.Type, field *ast.SelectorExpr, mux string, write *ast.AssignStmt, result *ast.ReturnStmt) bool {
	for _, file := range s.files {
		valid := true
		ast.PreorderStack(file, nil, func(node ast.Node, parents []ast.Node) bool {
			if !valid {
				return false
			}
			switch node := node.(type) {
			case *ast.Ident:
				if ref, ok := s.Uses[node].(*types.Var); ok && types.Identical(ref.Type(), owner) {
					parent := parents[len(parents)-1]
					if sel, ok := parent.(*ast.SelectorExpr); !ok || sel.X != node {
						valid = parent == result && node == result.Results[0]
					}
				}
			case *ast.SelectorExpr:
				if s.TypeOf(node.X) == nil || !types.Identical(s.TypeOf(node.X), owner) {
					break
				}
				switch node.Sel.Name {
				case mux:
					valid = handlerMuxUse(node, parents)
				case field.Sel.Name:
					valid = s.handlerFieldUse(fn, field, node, write, parents)
				}
			}
			return valid
		})
		if !valid {
			return false
		}
	}
	return true
}

func handlerMuxUse(field *ast.SelectorExpr, parents []ast.Node) bool {
	if len(parents) < 2 {
		return false
	}
	method, ok := parents[len(parents)-1].(*ast.SelectorExpr)
	if !ok || method.X != field || !slices.Contains([]string{"Handle", "HandleFunc", "ServeHTTP"}, method.Sel.Name) {
		return false
	}
	call, ok := parents[len(parents)-2].(*ast.CallExpr)
	return ok && call.Fun == method
}

func (s *nameStateSource) handlerFieldUse(fn queryFunc, field, use *ast.SelectorExpr, write *ast.AssignStmt, parents []ast.Node) bool {
	for i := len(parents) - 1; i >= 0; i-- {
		switch parent := parents[i].(type) {
		case *ast.UnaryExpr:
			if parent.Op == token.AND {
				return false
			}
		case *ast.RangeStmt:
			if nameStateContains(parent.Key, use) || nameStateContains(parent.Value, use) {
				return false
			}
		case *ast.IncDecStmt:
			return !nameStateContains(parent.X, use)
		case *ast.AssignStmt:
			for j, target := range parent.Lhs {
				if !nameStateContains(target, use) {
					continue
				}
				if parent == write && target == use {
					return true
				}
				if use.Pos() <= write.End() || !nameStateContains(fn.node.Body, use) ||
					!nameUsesObject(use.X, field.X.(*ast.Ident).Obj) {
					return false
				}
				if target != use {
					member, ok := target.(*ast.SelectorExpr)
					indexed, indexedOK := memberIndex(member)
					return ok && indexedOK && indexed.X == use
				}
				if len(parent.Lhs) != len(parent.Rhs) {
					return false
				}
				appendCall, ok := parent.Rhs[j].(*ast.CallExpr)
				if !ok || len(appendCall.Args) < 2 || s.object(appendCall.Fun) != types.Universe.Lookup("append") {
					return false
				}
				first, ok := ast.Unparen(appendCall.Args[0]).(*ast.SelectorExpr)
				return ok && first.Sel.Name == use.Sel.Name && nameUsesObject(first.X, field.X.(*ast.Ident).Obj)
			}
		}
	}
	return true
}

func memberIndex(member *ast.SelectorExpr) (*ast.IndexExpr, bool) {
	if member == nil {
		return nil, false
	}
	indexed, ok := member.X.(*ast.IndexExpr)
	return indexed, ok
}
