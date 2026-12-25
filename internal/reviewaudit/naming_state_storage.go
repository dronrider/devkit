package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

func (s *nameStateSource) checkNameStateField(e Evidence, writer, reader queryFunc, write *ast.AssignStmt, target ast.Expr) error {
	a := e.ObjectComparison.Proof.Assignment
	calls := a.State.Calls
	field, ok := target.(*ast.SelectorExpr)
	if !ok || !s.namesField(field, e.ObjectComparison.Actual, e.ObjectComparison.ActualAt) ||
		len(calls) != 1 || calls[0].Declaration != a.Use.Declaration || len(e.WriteEvidence.Calls) != 0 {
		return fmt.Errorf("proof.assignment.state: укажите объявление поля и вызов записи в потребителе")
	}
	writeRoot := s.object(field.X)
	argType, ptr := s.TypeOf(field.X).(*types.Pointer)
	if writeRoot == nil || !ptr || argType == nil || !s.fieldRetained(writer, write, field, writeRoot) {
		return fmt.Errorf("proof.assignment.state: требуется запись в поле переданного указателя без последующей замены")
	}
	call, err := s.callSite(reader, writer, calls[0].At)
	if err != nil {
		return err
	}
	read, err := s.expression(reader, a.Use)
	if err != nil {
		return err
	}
	use, ok := read.(*ast.SelectorExpr)
	argument := s.argument(writer, call, writeRoot)
	if address, ok := ast.Unparen(argument).(*ast.UnaryExpr); a.State.GuardAt == "" && ok && address.Op == token.AND {
		local, _ := s.object(address.X).(*types.Var)
		if local != nil && local.Pkg() != nil && local.Parent() != nil && local.Parent() != local.Pkg().Scope() {
			argument = address.X
		}
	}
	invoke := s.enclosingStatement(reader, call)
	observe := s.enclosingStatement(reader, read)
	if !ok || argument == nil || !s.namesField(use, e.ObjectComparison.Actual, e.ObjectComparison.ActualAt) ||
		!s.sameStorage(argument, use.X) || !s.reachable(reader, read) || !nameStateNextStatement(reader.node.Body, invoke, observe) {
		return fmt.Errorf("proof.assignment.state.use: покажите последующее чтение поля того же экземпляра")
	}
	return nil
}

// Direct assignments to one receiver rule out writes through another alias.
func (s *nameStateSource) straightLineFieldWriter(fn queryFunc, write *ast.AssignStmt) bool {
	field, ok := ast.Unparen(write.Lhs[0]).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	for _, stmt := range fn.node.Body.List {
		assign, ok := stmt.(*ast.AssignStmt)
		if !ok || assign.Tok != token.ASSIGN || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return false
		}
		target, ok := ast.Unparen(assign.Lhs[0]).(*ast.SelectorExpr)
		if !ok || !s.sameStorage(field.X, target.X) {
			return false
		}
		selection := s.selection(target)
		if selection == nil || selection.Kind() != types.FieldVal || len(selection.Index()) != 1 {
			return false
		}
	}
	for node := range ast.Preorder(fn.node.Body) {
		if call, ok := node.(*ast.CallExpr); ok && !s.fieldWriterBuiltin(call) {
			return false
		}
	}
	return true
}

func (s *nameStateSource) fieldWriterBuiltin(call *ast.CallExpr) bool {
	callee := s.object(call.Fun)
	return callee == types.Universe.Lookup("len") || callee == types.Universe.Lookup("make")
}

func (s *nameStateSource) enclosingStatement(fn queryFunc, target ast.Node) ast.Stmt {
	var stmt ast.Stmt
	ast.PreorderStack(fn.node.Body, nil, func(n ast.Node, parents []ast.Node) bool {
		if n != target {
			return nameStateContains(n, target)
		}
		stmt, _ = nameEnclosingStatement(parents, target.(ast.Expr)).(ast.Stmt)
		return false
	})
	return stmt
}

func (s *nameStateSource) stable(body *ast.BlockStmt, from, to token.Pos, storage ast.Expr) bool {
	targetsStorage := func(expr ast.Expr) bool {
		for base := storage; expr != nil; {
			if s.sameStorage(expr, base) {
				return true
			}
			sel, ok := base.(*ast.SelectorExpr)
			if !ok {
				break
			}
			base = sel.X
		}
		return false
	}
	// Capture each name in the access path, since replacing the parent also
	// replaces the indicated storage.
	valid := true
	ast.Inspect(body, func(n ast.Node) bool {
		if !valid || n == nil || n.Pos() >= to {
			return false
		}
		if n.Pos() < from {
			return true
		}
		switch n := n.(type) {
		case *ast.AssignStmt:
			valid = !slices.ContainsFunc(n.Lhs, targetsStorage)
		case *ast.UnaryExpr:
			valid = n.Op != token.AND || !targetsStorage(n.X)
		case *ast.IncDecStmt:
			valid = !targetsStorage(n.X)
		case *ast.RangeStmt:
			valid = !targetsStorage(n.Key) && !targetsStorage(n.Value)
		}
		return valid
	})
	return valid
}

func (s *nameStateSource) checkNameStateLookup(e Evidence, entry, writer, caller, consumer queryFunc, write *ast.AssignStmt, target, value ast.Expr) error {
	a := e.ObjectComparison.Proof.Assignment
	if len(a.State.Calls) != 1 || a.State.ReadCallAt == "" || writer.node == consumer.node {
		return fmt.Errorf("proof.assignment.state: укажите вызовы операции и чтения в общем потребителе")
	}
	stored, err := s.registeredPointer(e, writer, write, target, value)
	if err != nil {
		return err
	}
	used, err := s.expression(consumer, a.Use)
	if err != nil {
		return err
	}
	read, ok := used.(*ast.IndexExpr)
	if !ok || !s.namesField(read.X, e.ObjectComparison.Actual, e.ObjectComparison.ActualAt) || !s.readIndex(consumer, read) || !s.lookupReturns(consumer, read) {
		return fmt.Errorf("proof.assignment.state.use: укажите читаемый индекс того же поля")
	}

	writeBase, writeKey, err := s.registrationArguments(e, entry, writer, stored)
	if err != nil {
		return err
	}
	writeCall, err := s.callSite(caller, entry, a.State.Calls[0].At)
	if err != nil {
		return err
	}
	readCall, err := s.callSite(caller, consumer, a.State.ReadCallAt)
	if err != nil {
		return err
	}
	baseArg := s.argument(entry, writeCall, writeBase)
	keyArg := s.argument(entry, writeCall, writeKey)
	readBase := s.argument(consumer, readCall, s.object(read.X.(*ast.SelectorExpr).X))
	readKey := s.argument(consumer, readCall, s.object(read.Index))

	from, to := writeCall.End(), readCall.Pos()
	if from >= to || !nameStateSameBlock(caller.node.Body, s.controlStatement(caller, writeCall), readCall) ||
		baseArg == nil || keyArg == nil || !s.sameStorage(baseArg, readBase) || !s.sameStorage(keyArg, readKey) ||
		!s.stable(caller.node.Body, from, to, baseArg) || !s.stable(caller.node.Body, from, to, keyArg) ||
		!s.mapFieldStable(caller.node.Body, from, to, s.selection(read.X).Obj()) {
		return fmt.Errorf("proof.assignment.state.use: запись и чтение должны получить тот же реестр и ключ")
	}
	return nil
}

func (s *nameStateSource) registeredPointer(e Evidence, writer queryFunc, write *ast.AssignStmt, target, value ast.Expr) (*ast.IndexExpr, error) {
	stored, ok := target.(*ast.IndexExpr)
	if !ok || !s.namesField(stored.X, e.ObjectComparison.Actual, e.ObjectComparison.ActualAt) ||
		!s.returnedBinding(writer, write, value) {
		return nil, fmt.Errorf("proof.assignment.state: запись должна сохранять указатель, возвращаемый после успеха")
	}
	if !s.stable(writer.node.Body, writer.node.Body.Pos(), write.Pos(), stored.X) ||
		!s.stable(writer.node.Body, writer.node.Body.Pos(), write.Pos(), stored.Index) ||
		!s.indexRetained(writer, write, stored) {
		return nil, fmt.Errorf("proof.assignment.state: ключ и реестр не должны подменяться")
	}
	return stored, nil
}

func (s *nameStateSource) registrationArguments(e Evidence, entry, writer queryFunc, index *ast.IndexExpr) (types.Object, types.Object, error) {
	base, key := s.object(index.X.(*ast.SelectorExpr).X), s.object(index.Index)
	for i := len(e.WriteEvidence.Calls) - 1; i >= 0; i-- {
		parent := entry
		if i > 0 {
			var err error
			parent, err = s.declaration(e.WriteEvidence.Calls[i-1].Declaration)
			if err != nil {
				return nil, nil, err
			}
		}
		call, err := s.callSite(parent, writer, e.WriteEvidence.Calls[i].At)
		if err != nil {
			return nil, nil, err
		}
		receiver, argument := s.argument(writer, call, base), s.argument(writer, call, key)
		if receiver == nil || argument == nil || !s.stable(parent.node.Body, parent.node.Body.Pos(), call.Pos(), receiver) ||
			!s.stable(parent.node.Body, parent.node.Body.Pos(), call.Pos(), argument) {
			return nil, nil, fmt.Errorf("proof.assignment.state: в цепочке записи подменяется ключ или сервер")
		}
		base, key, writer = s.object(receiver), s.object(argument), parent
	}
	return base, key, nil
}

func (s *nameStateSource) returnedBinding(writer queryFunc, write *ast.AssignStmt, value ast.Expr) bool {
	last := writer.node.Body.List[len(writer.node.Body.List)-1]
	ret, ok := last.(*ast.ReturnStmt)
	if !ok || !s.reachable(writer, ret) || !s.stateSuccessfulReturn(ret) || len(ret.Results) == 0 || write.End() >= ret.Pos() || !s.sameStorage(value, ret.Results[0]) ||
		!s.stable(writer.node.Body, write.End(), ret.Pos(), value) {
		return false
	}
	_, pointer := s.TypeOf(value).(*types.Pointer)
	return pointer && slices.Contains(writer.node.Body.List, ast.Stmt(write))
}

func (s *nameStateSource) readIndex(fn queryFunc, idx *ast.IndexExpr) bool {
	stmt := s.enclosingStatement(fn, idx)
	if !slices.Contains(fn.node.Body.List, stmt) || !s.reachable(fn, stmt) ||
		s.object(idx.Index) == nil || s.object(idx.X.(*ast.SelectorExpr).X) == nil {
		return false
	}
	start := fn.node.Body.Pos()
	return s.stable(fn.node.Body, start, stmt.Pos(), idx.Index) && s.stable(fn.node.Body, start, stmt.Pos(), idx.X)
}

func (s *nameStateSource) fieldRetained(fn queryFunc, write *ast.AssignStmt, field *ast.SelectorExpr, root types.Object) bool {
	if !s.normalFieldCompletion(fn, write) || !s.stable(fn.node.Body, fn.node.Body.Pos(), fn.node.Body.End(), field.X) ||
		!s.stable(fn.node.Body, write.End(), fn.node.Body.End(), field) {
		return false
	}
	ok := true
	ast.PreorderStack(fn.node.Body, nil, func(n ast.Node, parents []ast.Node) bool {
		id, matches := n.(*ast.Ident)
		if !ok || !matches || s.object(id) != root {
			return ok
		}
		parent, _ := nameStateParent(parents)
		sel, direct := parent.(*ast.SelectorExpr)
		selection := s.selection(sel)
		ok = direct && selection != nil && selection.Kind() == types.FieldVal && ast.Unparen(sel.X) == id
		return ok
	})
	return ok
}

func nameStateNextStatement(body *ast.BlockStmt, first, second ast.Stmt) bool {
	if first == nil || second == nil {
		return false
	}
	for node := range ast.Preorder(body) {
		if block, ok := node.(*ast.BlockStmt); ok {
			i := slices.Index(block.List, first)
			if i >= 0 && i+1 < len(block.List) && block.List[i+1] == second {
				return true
			}
		}
	}
	return false
}

func (s *nameStateSource) stateSuccessfulReturn(ret *ast.ReturnStmt) bool {
	return len(ret.Results) == 1 || len(ret.Results) == 2 && s.object(ret.Results[1]) == types.Universe.Lookup("nil")
}

func (s *nameStateSource) indexRetained(fn queryFunc, written *ast.AssignStmt, index *ast.IndexExpr) bool {
	return s.canonicalMapBody(fn.node.Body, s.selection(index.X).Obj(), nil, index) &&
		s.stable(fn.node.Body, written.End(), fn.node.Body.End(), index.X)
}

func (s *nameStateSource) normalFieldCompletion(fn queryFunc, write *ast.AssignStmt) bool {
	if !slices.Contains(fn.node.Body.List, ast.Stmt(write)) {
		return false
	}
	for node := range ast.Preorder(fn.node.Body) {
		switch n := node.(type) {
		case *ast.CallExpr:
			callee := s.object(n.Fun)
			if callee == types.Universe.Lookup("panic") ||
				n.Pos() >= write.End() && !s.fieldWriterBuiltin(n) {
				return false
			}
		case *ast.BranchStmt, *ast.GoStmt, *ast.DeferStmt:
			return false
		case *ast.ForStmt, *ast.RangeStmt, *ast.SelectStmt:
			if n.Pos() >= write.End() {
				return false
			}
		}
	}
	return true
}

func (s *nameStateSource) mapFieldStable(body *ast.BlockStmt, from, to token.Pos, field types.Object) bool {
	ok := true
	ast.PreorderStack(body, nil, func(n ast.Node, parents []ast.Node) bool {
		if !ok || n.Pos() >= to {
			return false
		}
		if sel, isField := n.(*ast.SelectorExpr); isField && n.Pos() >= from {
			picked := s.selection(sel)
			if picked != nil && picked.Obj() == field {
				ok = !nameStateModifiable(sel, parents)
			}
		}
		return ok
	})
	return ok
}
