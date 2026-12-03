package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

func (s *nameStateSource) checkNameStateCleanup(e Evidence, entry, writer, context, consumer queryFunc, write *ast.AssignStmt, target, value ast.Expr) error {
	a := e.ObjectComparison.Proof.Assignment
	flow := a.State.Calls
	if len(flow) != 1 || context.node != writer.node || a.State.ReadCallAt == "" {
		return fmt.Errorf("proof.assignment.state: укажите запуск обработчика после регистрации и его вызов чтения")
	}
	index, err := s.registeredPointer(e, writer, write, target, value)
	if err != nil {
		return err
	}
	if _, _, err := s.registrationArguments(e, entry, writer, index); err != nil {
		return err
	}
	if !s.freshPointer(writer, value, write) ||
		!s.stable(writer.node.Body, write.End(), writer.node.Body.End(), index.Index) {
		return fmt.Errorf("proof.assignment.state: для контроля отсутствующей записи нужен ненулевой опубликованный указатель")
	}
	launched, err := s.nameNodeAt(writer, flow[0].At, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		return ok && s.waitGroupGo(call)
	})
	if err != nil || !s.reachable(writer, launched) || !nameStateSameBlock(writer.node.Body, write, launched) {
		return fmt.Errorf("proof.assignment.state: обработчик должен запускаться после регистрации через sync.WaitGroup.Go")
	}
	literal, ok := ast.Unparen(launched.(*ast.CallExpr).Args[0]).(*ast.FuncLit)
	if !ok || literal.Type.Params.NumFields() != 0 || len(literal.Body.List) == 0 || len(literal.Body.List) > 2 {
		return fmt.Errorf("proof.assignment.state: требуется обработчик с прямым чтением")
	}
	callback := queryFunc{file: writer.file, base: writer.base, node: &ast.FuncDecl{
		Name: ast.NewIdent("callback"), Type: literal.Type, Body: literal.Body,
	}}
	call, err := s.callSite(callback, consumer, a.State.ReadCallAt)
	if err != nil {
		return err
	}
	list := literal.Body.List
	last, ok := list[len(list)-1].(*ast.ExprStmt)
	if !ok || last.X != call || len(list) == 2 && !s.channelWait(list[0]) {
		return fmt.Errorf("proof.assignment.state: чтение должно выполняться прямо в обработчике запуска или после приёма события")
	}
	expression, err := s.expression(consumer, a.Use)
	if err != nil {
		return err
	}
	read, ok := expression.(*ast.IndexExpr)
	if !ok || !s.namesField(read.X, e.ObjectComparison.Actual, e.ObjectComparison.ActualAt) || !s.readIndex(consumer, read) ||
		!s.canonicalMapBody(consumer.node.Body, s.selection(read.X).Obj(), nil, nil) ||
		!s.sameStorage(index.X.(*ast.SelectorExpr).X, s.argument(consumer, call, s.object(read.X.(*ast.SelectorExpr).X))) ||
		!s.sameStorage(index.Index, s.argument(consumer, call, s.object(read.Index))) {
		return fmt.Errorf("proof.assignment.state.use: обработчик должен читать исходный реестр по тому же ключу")
	}
	if !s.consumesRegistration(consumer, call, read, value) {
		return fmt.Errorf("proof.assignment.state.use: покажите удаление ключа только при совпадении записанного указателя")
	}
	return nil
}

func (s *nameStateSource) freshPointer(fn queryFunc, pointer ast.Expr, before ast.Stmt) bool {
	object := s.object(pointer)
	if object == nil {
		return false
	}
	for _, stmt := range fn.node.Body.List {
		if stmt == before {
			break
		}
		decl, ok := stmt.(*ast.AssignStmt)
		if !ok || decl.Tok != token.DEFINE || len(decl.Lhs) != 1 || len(decl.Rhs) != 1 || s.object(decl.Lhs[0]) != object {
			continue
		}
		address, ok := ast.Unparen(decl.Rhs[0]).(*ast.UnaryExpr)
		if !ok || address.Op != token.AND {
			return false
		}
		_, composite := ast.Unparen(address.X).(*ast.CompositeLit)
		return composite && s.stable(fn.node.Body, decl.End(), before.Pos(), pointer)
	}
	return false
}

func (s *nameStateSource) waitGroupGo(call *ast.CallExpr) bool {
	method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Go" || len(call.Args) != 1 {
		return false
	}
	var object types.Object
	if field := s.selection(method.X); field != nil && field.Kind() == types.FieldVal && len(field.Index()) == 1 {
		object = field.Obj()
	}
	if object == nil {
		return false
	}
	for fn, tree := range s.files {
		if tree.Pos() > object.Pos() || tree.End() < object.Pos() {
			continue
		}
		for n := range ast.Preorder(tree) {
			if field, ok := n.(*ast.Field); ok && slices.ContainsFunc(field.Names, func(id *ast.Ident) bool { return s.Defs[id] == object }) {
				return s.namePackageSelector(fn, field.Type, "sync", "WaitGroup")
			}
		}
	}
	return false
}

func (s *nameStateSource) channelWait(stmt ast.Stmt) bool {
	expression, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return false
	}
	receive, ok := ast.Unparen(expression.X).(*ast.UnaryExpr)
	if !ok || receive.Op != token.ARROW {
		return false
	}
	signal := s.TypeOf(receive.X)
	if signal == nil {
		return false
	}
	_, channel := signal.Underlying().(*types.Chan)
	return channel && s.selection(receive.X) != nil
}

func (s *nameStateSource) consumesRegistration(fn queryFunc, call *ast.CallExpr, read *ast.IndexExpr, value ast.Expr) bool {
	load, ok := s.enclosingStatement(fn, read).(*ast.AssignStmt)
	if !ok || load.Tok != token.DEFINE || len(load.Rhs) != 1 || load.Rhs[0] != read || len(load.Lhs) != 1 {
		return false
	}
	registered := load.Lhs[0]
	if nameIdentifier(registered) == "_" || s.object(registered) == nil {
		return false
	}
	for _, stmt := range fn.node.Body.List {
		expression, ok := stmt.(*ast.ExprStmt)
		if !ok || expression.Pos() <= load.End() {
			continue
		}
		deleteCall, ok := ast.Unparen(expression.X).(*ast.CallExpr)
		if !ok || s.object(deleteCall.Fun) != types.Universe.Lookup("delete") || len(deleteCall.Args) != 2 ||
			!s.sameStorage(deleteCall.Args[0], read.X) || !s.sameStorage(deleteCall.Args[1], read.Index) ||
			!s.stable(fn.node.Body, load.End(), expression.Pos(), registered) ||
			!s.stable(fn.node.Body, load.End(), expression.Pos(), read.X) ||
			!s.stable(fn.node.Body, load.End(), expression.Pos(), read.Index) {
			continue
		}
		for i, argument := range call.Args {
			expected := s.parameter(fn, i)
			if expected == nil || !s.sameStorage(argument, value) {
				continue
			}
			installed := s.registeredComparison(fn, load, deleteCall, registered, expected, true)
			missing := s.registeredComparison(fn, load, deleteCall, registered, expected, false)
			if s.reachableWhen(fn, deleteCall, installed) && !s.reachableWhen(fn, deleteCall, missing) {
				return true
			}
		}
	}
	return false
}

func (s *nameStateSource) registeredComparison(fn queryFunc, from, to ast.Node, registered ast.Expr, expected types.Object, installed bool) nameStateCondition {
	return func(expr ast.Expr) (bool, bool) {
		return s.evalCondition(expr, func(expr ast.Expr) (bool, bool) {
			x, ok := expr.(*ast.BinaryExpr)
			if !ok || x.Op != token.EQL && x.Op != token.NEQ || x.Pos() <= from.End() || x.End() >= to.Pos() {
				return false, false
			}
			left, right := x.X, x.Y
			if s.object(left) != expected {
				left, right = right, left
			}
			if s.object(left) != expected || !s.sameStorage(right, registered) || !s.stable(fn.node.Body, from.End(), x.Pos(), left) {
				return false, false
			}
			return installed == (x.Op == token.EQL), true
		})
	}
}
