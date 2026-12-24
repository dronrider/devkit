package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
)

type NameSignalGroup struct {
	ClosureAt string   `json:"closure_at"`
	Calls     []string `json:"calls"`
}

func (g *queryGoSource) checkNameSignalGroup(e Evidence, entry queryFunc) error {
	pair, write := e.ObjectComparison, e.WriteEvidence
	proof := pair.Proof
	effect := proof.Effect
	if effect.Path != "" || effect.OpenAt != "" || effect.Status != "" || len(effect.Group.Calls) == 0 {
		return fmt.Errorf("proof.effect.group: укажите только объявление замыкания и все его вызовы")
	}
	def, err := g.nameNodeAt(entry, effect.Group.ClosureAt, func(node ast.Node) bool {
		stmt, ok := node.(*ast.AssignStmt)
		return ok && stmt.Tok == token.DEFINE && len(stmt.Lhs) == 1 && len(stmt.Rhs) == 1
	})
	if err != nil {
		return fmt.Errorf("proof.effect.group.closure_at: %w", err)
	}
	stmt := def.(*ast.AssignStmt)
	binding, named := stmt.Lhs[0].(*ast.Ident)
	literal, closure := stmt.Rhs[0].(*ast.FuncLit)
	if !named || binding.Obj == nil || !closure || literal.Type.Params.NumFields() != 0 ||
		!slices.Contains(entry.node.Body.List, ast.Stmt(stmt)) || !g.nameOperationReachable(entry, stmt) {
		return fmt.Errorf("proof.effect.group.closure_at: нужно локальное замыкание без аргументов")
	}
	s, err := g.nameStateSource(entry)
	if err != nil {
		return err
	}
	lines := map[string]bool{write.WriteAt: true, effect.Group.ClosureAt: true}
	if err := s.checkNameSignalCalls(entry, binding, effect.Group.Calls); err != nil {
		return err
	}
	body := queryFunc{file: entry.file, base: entry.base, node: &ast.FuncDecl{Name: binding, Type: literal.Type, Body: literal.Body}}
	kill, err := g.nameCallExpression(body, write.WriteAt, proof.Expression)
	if err != nil || !g.namePackageSelector(body, kill.Fun, "syscall", "Kill") ||
		len(kill.Args) != 2 || !sameNameExpression(kill.Args[0], write.Target) ||
		!sameNameExpression(kill.Args[1], write.Value) || !g.namePackageSelector(body, kill.Args[1], "syscall", "SIGKILL") ||
		!g.nameOperationReachable(body, kill) {
		return fmt.Errorf("proof.effect.group: укажите достижимый syscall.Kill с точными аргументами группы и SIGKILL")
	}
	minus, ok := ast.Unparen(kill.Args[0]).(*ast.UnaryExpr)
	if !ok || minus.Op != token.SUB {
		return fmt.Errorf("proof.effect.group: укажите группу с отрицательным знаком")
	}
	group, ok := ast.Unparen(minus.X).(*ast.Ident)
	if !ok || group.Obj == nil || group.Name != pair.Actual ||
		!g.nameSignalGroupID(entry, body, stmt, kill, group.Obj) {
		return fmt.Errorf("proof.effect.group: укажите локальный идентификатор группы, вычисленный из PID")
	}
	if objects := nameProofObjects(pair); e.Result == "checked" && len(objects) != 0 &&
		!sameObjectName(objects, identifierWords(pair.Actual)) {
		return fmt.Errorf("proof.effect.group: группа не соответствует объекту в имени")
	}
	for _, ref := range effect.Group.Calls {
		lines[ref] = true
	}
	return checkNameWriteWordLinks(proof.Words, nameWriteLines(e, lines))
}

func (s *nameStateSource) checkNameSignalCalls(fn queryFunc, binding *ast.Ident, refs []string) error {
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		call, parents, err := s.call(fn, ref, func(expr ast.Expr) bool {
			id, ok := expr.(*ast.Ident)
			return ok && id.Obj == binding.Obj
		})
		if err != nil {
			return fmt.Errorf("proof.effect.group.calls: %w", err)
		}
		stmt, ok := parents[len(parents)-1].(*ast.ExprStmt)
		if !ok || stmt.X != call || len(call.Args) != 0 || seen[ref] || !s.reachable(fn, call) {
			return fmt.Errorf("proof.effect.group.calls: нужен достижимый прямой вызов на отдельной строке")
		}
		seen[ref] = true
	}
	valid := true
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, parents []ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok && id != binding && id.Obj == binding.Obj {
			call, ok := parents[len(parents)-1].(*ast.CallExpr)
			ref := nameRef(fn, s.fset.Position(id.Pos()).Line)
			valid = valid && ok && call.Fun == id && slices.Contains(refs, ref)
		}
		return valid
	})
	if !valid {
		return fmt.Errorf("proof.effect.group.calls: замыкание должно вызываться без подмены и передачи другим функциям")
	}
	return nil
}

func (g *queryGoSource) nameSignalGroupID(entry, fn queryFunc, closure *ast.AssignStmt, kill *ast.CallExpr, group *ast.Object) bool {
	decl, ok := group.Decl.(*ast.AssignStmt)
	if !ok || !slices.Contains(fn.node.Body.List, ast.Stmt(decl)) || len(decl.Lhs) != 1 || len(decl.Rhs) != 1 {
		return false
	}
	initial, ok := ast.Unparen(decl.Rhs[0]).(*ast.SelectorExpr)
	if !ok || initial.Sel.Name != "Pid" || !g.nameOperationReachable(fn, decl) || !g.nameSignalStartedProcess(entry, closure, initial.X) {
		return false
	}
	for node := range ast.Preorder(fn.node.Body) {
		if node.Pos() <= decl.End() || node.Pos() >= kill.Pos() {
			continue
		}
		switch stmt := node.(type) {
		case *ast.AssignStmt:
			if !slices.ContainsFunc(stmt.Lhs, func(expr ast.Expr) bool { return nameUsesObject(expr, group) }) {
				continue
			}
			if stmt.Tok != token.ASSIGN || len(stmt.Lhs) != 1 || len(stmt.Rhs) != 1 || !nameUsesObject(stmt.Lhs[0], group) {
				return false
			}
			call, ok := ast.Unparen(stmt.Rhs[0]).(*ast.CallExpr)
			if !ok || len(call.Args) != 0 || !g.namePackageSelector(fn, call.Fun, "os", "Getpid") {
				return false
			}
		case *ast.UnaryExpr:
			if stmt.Op == token.AND && nameUsesObject(stmt.X, group) {
				return false
			}
		case *ast.IncDecStmt:
			if nameUsesObject(stmt.X, group) {
				return false
			}
		case *ast.RangeStmt:
			if nameUsesObject(stmt.Key, group) || nameUsesObject(stmt.Value, group) {
				return false
			}
		}
	}
	return true
}

func (g *queryGoSource) nameSignalStartedProcess(fn queryFunc, closure *ast.AssignStmt, process ast.Expr) bool {
	selected, ok := ast.Unparen(process).(*ast.SelectorExpr)
	if !ok || selected.Sel.Name != "Process" {
		return false
	}
	cmd, ok := ast.Unparen(selected.X).(*ast.Ident)
	if !ok || cmd.Obj == nil {
		return false
	}
	decl, ok := cmd.Obj.Decl.(*ast.AssignStmt)
	if !ok || !slices.Contains(fn.node.Body.List, ast.Stmt(decl)) || decl.End() >= closure.Pos() ||
		!g.nameOperationReachable(fn, decl) {
		return false
	}
	command, binding, _ := nameDurableBinding(decl)
	if command == nil || binding != cmd.Obj ||
		!g.namePackageSelector(fn, command.Fun, "os/exec", "Command") && !g.namePackageSelector(fn, command.Fun, "os/exec", "CommandContext") {
		return false
	}
	var start *ast.IfStmt
	valid := true
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, parents []ast.Node) bool {
		if jump, ok := node.(*ast.BranchStmt); ok && jump.Tok == token.GOTO {
			valid = false
		}
		id, ok := node.(*ast.Ident)
		if !ok || id.Obj != cmd.Obj || id == decl.Lhs[0] {
			return valid
		}
		field, ok := parents[len(parents)-1].(*ast.SelectorExpr)
		if !ok || field.X != id {
			valid = false
			return false
		}
		switch field.Sel.Name {
		case "Process":
			valid = valid && field == selected
		case "Start":
			guard := g.nameSignalStartGuard(fn, field, parents)
			valid = valid && start == nil && guard != nil && guard.End() < closure.Pos()
			start = guard
		case "Wait":
			call, direct := parents[len(parents)-2].(*ast.CallExpr)
			valid = valid && direct && call.Fun == field && len(call.Args) == 0
		case "Stdin", "Stdout", "Stderr", "Env", "SysProcAttr", "WaitDelay":
			valid = valid && start == nil && nameIsAssignmentTarget(fn, field)
		default:
			valid = false
		}
		return valid
	})
	return valid && start != nil
}

func (g *queryGoSource) nameSignalStartGuard(fn queryFunc, selector *ast.SelectorExpr, parents []ast.Node) *ast.IfStmt {
	if len(parents) < 4 {
		return nil
	}
	call, called := parents[len(parents)-2].(*ast.CallExpr)
	init, assigned := parents[len(parents)-3].(*ast.AssignStmt)
	guard, guarded := parents[len(parents)-4].(*ast.IfStmt)
	if !called || call.Fun != selector || len(call.Args) != 0 || !assigned || !guarded || guard.Init != init ||
		len(init.Lhs) != 1 || len(init.Rhs) != 1 || init.Rhs[0] != call ||
		!slices.Contains(fn.node.Body.List, ast.Stmt(guard)) || !g.nameOperationReachable(fn, guard) ||
		guard.Else != nil || len(guard.Body.List) != 1 {
		return nil
	}
	err, ok := init.Lhs[0].(*ast.Ident)
	_, exits := guard.Body.List[0].(*ast.ReturnStmt)
	if !ok || err.Obj == nil || !exits || !g.nameFlockNilComparison(fn, guard.Cond, err.Obj, token.NEQ) {
		return nil
	}
	return guard
}
