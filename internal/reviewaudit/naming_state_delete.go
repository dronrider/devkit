package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

func (s *nameStateSource) checkNameStateDelete(e Evidence, writer, scenario, reader queryFunc) error {
	pair := e.ObjectComparison
	proof, a := pair.Proof, pair.Proof.Assignment
	flow := a.State.Calls
	invalid := fmt.Errorf("proof.assignment.state: удаление и чтение должны относиться к исходному экземпляру и его ключу")
	if len(flow) < 1 || a.State.ReadCallAt == "" || a.State.OriginAt == "" || a.State.Registration == nil || len(e.WriteEvidence.Calls) != 0 {
		return invalid
	}
	site := a.Writes[0]
	deleteCall, _, err := s.call(writer, site.At, func(expr ast.Expr) bool { return s.object(expr) == types.Universe.Lookup("delete") })
	if err != nil || len(deleteCall.Args) != 2 || !sameNameExpression(deleteCall, proof.Expression) ||
		!sameNameExpression(deleteCall.Args[0], site.Target) || !sameNameExpression(deleteCall.Args[1], site.Value) ||
		!s.namesField(deleteCall.Args[0], pair.Actual, pair.ActualAt) ||
		!s.reachable(writer, deleteCall) || !s.guarded(writer, deleteCall, a.State.GuardAt) {
		return fmt.Errorf("proof.assignment.state: укажите достижимое удаление выбранного ключа под условием")
	}
	keyField, ok := ast.Unparen(deleteCall.Args[1]).(*ast.SelectorExpr)
	if !ok || s.selection(keyField) == nil || s.selection(keyField).Kind() != types.FieldVal {
		return invalid
	}
	readExpr, err := s.expression(reader, a.Use)
	if err != nil {
		return err
	}
	read, ok := readExpr.(*ast.IndexExpr)
	if !ok || !s.namesField(read.X, pair.Actual, pair.ActualAt) || !s.readIndex(reader, read) ||
		!s.lookupReturns(reader, read) || !s.canonicalMap(a.State.Registration, s.selection(deleteCall.Args[0]).Obj(), s.selection(keyField).Obj()) {
		return invalid
	}

	if !s.stable(writer.node.Body, writer.node.Body.Pos(), deleteCall.Pos(), keyField) ||
		!s.stable(writer.node.Body, writer.node.Body.Pos(), deleteCall.Pos(), deleteCall.Args[0]) {
		return invalid
	}
	base, client := s.object(deleteCall.Args[0].(*ast.SelectorExpr).X), s.object(keyField.X)
	child := writer
	var invoke *ast.CallExpr
	var baseArg, clientArg ast.Expr
	for i := len(flow) - 1; i >= 0; i-- {
		parent := scenario
		if i > 0 {
			parent, err = s.declaration(flow[i].Declaration)
			if err != nil {
				return err
			}
		}
		invoke, err = s.callSite(parent, child, flow[i].At)
		if err != nil {
			return err
		}
		baseArg, clientArg = s.argument(child, invoke, base), s.argument(child, invoke, client)
		if baseArg == nil || clientArg == nil ||
			i > 0 && (!s.stable(parent.node.Body, parent.node.Body.Pos(), invoke.Pos(), baseArg) ||
				!s.stable(parent.node.Body, parent.node.Body.Pos(), invoke.Pos(), clientArg)) {
			return invalid
		}
		base, client, child = s.object(baseArg), s.object(clientArg), parent
	}
	origin, err := s.callSite(scenario, reader, a.State.OriginAt)
	if err != nil {
		return err
	}
	observed, err := s.callSite(scenario, reader, a.State.ReadCallAt)
	if err != nil {
		return err
	}
	registered, ok := s.enclosingStatement(scenario, origin).(*ast.AssignStmt)
	writerStmt, readerStmt := s.controlStatement(scenario, invoke), s.controlStatement(scenario, observed)
	keyObject := s.object(read.Index)
	baseObject := s.object(read.X.(*ast.SelectorExpr).X)
	key := s.argument(reader, origin, keyObject)
	if !s.canonicalMapBody(scenario.node.Body, s.selection(deleteCall.Args[0]).Obj(), s.selection(keyField).Obj(), nil) ||
		!ok || registered.Tok != token.DEFINE || len(registered.Lhs) != 1 || len(registered.Rhs) != 1 ||
		registered.Rhs[0] != origin || !s.sameStorage(registered.Lhs[0], clientArg) ||
		!s.sameStorage(s.argument(reader, origin, baseObject), baseArg) ||
		!s.sameStorage(s.argument(reader, observed, baseObject), baseArg) ||
		key == nil || !s.sameStorage(s.argument(reader, observed, keyObject), key) ||
		writerStmt == nil || readerStmt == nil ||
		!nameStateSameBlock(scenario.node.Body, registered, writerStmt) || !nameStateSameBlock(scenario.node.Body, writerStmt, readerStmt) ||
		!s.stable(scenario.node.Body, origin.End(), invoke.Pos(), clientArg) ||
		!s.stable(scenario.node.Body, origin.End(), observed.Pos(), baseArg) ||
		!s.stable(scenario.node.Body, origin.End(), observed.Pos(), key) {
		return invalid
	}
	lines := map[string]bool{
		site.At: true, pair.ActualAt: true, a.Use.At: true, a.State.GuardAt: true,
		a.State.ReadCallAt: true, a.State.OriginAt: true, a.State.Registration.At: true,
	}
	for _, hop := range flow {
		lines[hop.At] = true
	}
	return checkNameWriteWordLinks(proof.Words, lines)
}

func (s *nameStateSource) controlStatement(fn queryFunc, target ast.Node) ast.Stmt {
	var stmt ast.Stmt
	for n := range ast.Preorder(fn.node.Body) {
		if list, ok := n.(*ast.BlockStmt); ok && nameStateContains(list, target) {
			stmt = nameFieldStatement(list, target)
		}
	}
	return stmt
}

func (s *nameStateSource) lookupReturns(reader queryFunc, read *ast.IndexExpr) bool {
	stmt, ok := s.enclosingStatement(reader, read).(*ast.AssignStmt)
	if !ok || stmt.Tok != token.DEFINE || len(stmt.Rhs) != 1 || stmt.Rhs[0] != read || len(stmt.Lhs) != 1 {
		return false
	}
	found := false
	for n := range ast.Preorder(reader.node.Body) {
		if ret, ok := n.(*ast.ReturnStmt); ok {
			if len(ret.Results) != 1 {
				return false
			}
			if s.object(ret.Results[0]) == types.Universe.Lookup("nil") {
				continue
			}
			if !s.sameStorage(ret.Results[0], stmt.Lhs[0]) || !s.stable(reader.node.Body, stmt.End(), ret.Pos(), stmt.Lhs[0]) {
				return false
			}
			found = found || s.reachable(reader, ret)
		}
	}
	return found
}

func (s *nameStateSource) canonicalMap(registration *NameCodeUse, mapField, keyField types.Object) bool {
	fn, err := s.declaration(registration.Declaration)
	if err != nil || strings.HasSuffix(fn.file, "_test.go") {
		return false
	}
	n, err := s.nameNodeAt(fn, registration.At, func(n ast.Node) bool {
		stmt, ok := n.(*ast.AssignStmt)
		return ok && sameNameAssignment(stmt, registration.Expression)
	})
	if err != nil {
		return false
	}
	write, ok := nameStateSimpleAssign(n.(ast.Stmt))
	if !ok || !s.reachable(fn, write) {
		return false
	}
	index, ok := write.Lhs[0].(*ast.IndexExpr)
	receiver := s.object(write.Rhs[0])
	if !ok || s.selection(index.X) == nil || s.selection(index.X).Obj() != mapField || receiver == nil {
		return false
	}
	key := s.object(index.Index)
	if key == nil || !s.canonicalMapEntry(fn, write, receiver, key, keyField) {
		return false
	}
	for file, tree := range s.files {
		if strings.HasSuffix(file.file, "_test.go") {
			continue
		}
		if !s.canonicalMapBody(tree, mapField, keyField, index) {
			return false
		}
	}
	return true
}

func (s *nameStateSource) canonicalMapBody(body ast.Node, mapField, keyField types.Object, registration *ast.IndexExpr) bool {
	ok := true
	ast.PreorderStack(body, nil, func(n ast.Node, parents []ast.Node) bool {
		ok = ok && s.canonicalMapUse(n, parents, mapField, keyField, registration)
		return ok
	})
	return ok
}

func (s *nameStateSource) canonicalMapEntry(fn queryFunc, write *ast.AssignStmt, client, key, keyField types.Object) bool {
	for n := range ast.Preorder(fn.node.Body) {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || assign.Pos() >= write.Pos() || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 ||
			len(assign.Rhs) != 1 || s.object(assign.Lhs[0]) != client {
			continue
		}
		address, ok := ast.Unparen(assign.Rhs[0]).(*ast.UnaryExpr)
		if !ok || address.Op != token.AND {
			return false
		}
		init, ok := ast.Unparen(address.X).(*ast.CompositeLit)
		if !ok {
			return false
		}
		for _, elem := range init.Elts {
			prop, ok := elem.(*ast.KeyValueExpr)
			if ok && s.object(prop.Key) == keyField && s.object(prop.Value) == key {
				return s.stable(fn.node.Body, assign.End(), write.Pos(), prop.Value) &&
					s.stable(fn.node.Body, assign.End(), write.Pos(), assign.Lhs[0])
			}
		}
	}
	return false
}

func (s *nameStateSource) canonicalMapUse(n ast.Node, parents []ast.Node, mapField, keyField types.Object, registration *ast.IndexExpr) bool {
	if entry, ok := n.(*ast.KeyValueExpr); ok && s.object(entry.Key) == mapField {
		m, literal := ast.Unparen(entry.Value).(*ast.CompositeLit)
		return literal && len(m.Elts) == 0
	}
	sel, ok := n.(*ast.SelectorExpr)
	if !ok || s.selection(sel) == nil {
		return true
	}
	member := s.selection(sel).Obj()
	if member != mapField && member != keyField {
		return true
	}
	var skip int
	parent := nameStateParent(parents, &skip)
	if member == mapField {
		switch p := parent.(type) {
		case *ast.IndexExpr:
			if p == registration {
				return true
			}
			return !nameStateModifiable(p, parents[:len(parents)-1-skip])
		case *ast.RangeStmt:
			return ast.Unparen(p.X) == sel
		case *ast.CallExpr:
			return s.object(p.Fun) == types.Universe.Lookup("delete") &&
				len(p.Args) == 2 && ast.Unparen(p.Args[0]) == sel
		default:
			return false
		}
	}
	return !nameStateModifiable(sel, parents)
}

func nameStateModifiable(x ast.Expr, parents []ast.Node) bool {
	var skip int
	switch parent := nameStateParent(parents, &skip).(type) {
	case *ast.AssignStmt:
		return slices.ContainsFunc(parent.Lhs, func(lhs ast.Expr) bool { return ast.Unparen(lhs) == x })
	case *ast.UnaryExpr:
		return parent.Op == token.AND
	case *ast.IncDecStmt:
		return true
	}
	return false
}
