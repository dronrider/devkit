package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
)

func (g *queryGoSource) checkNameProcessStdin(e Evidence, fn queryFunc, run *ast.CallExpr) error {
	pair, write := e.ObjectComparison, e.WriteEvidence
	effect := pair.Proof.Effect
	sel, selected := ast.Unparen(run.Fun).(*ast.SelectorExpr)
	if !selected || sel.Sel.Name != "Run" || len(run.Args) != 0 || !g.nameOperationReachable(fn, run) {
		return fmt.Errorf("proof.effect: требуется достижимый вызов Run у процесса")
	}
	cmd, ok := ast.Unparen(sel.X).(*ast.Ident)
	if !ok || cmd.Obj == nil || pair.Actual != "Stdin" {
		return fmt.Errorf("proof.effect: укажите поле Stdin локального процесса")
	}
	binding, ok := cmd.Obj.Decl.(*ast.AssignStmt)
	if !ok || binding.Tok != token.DEFINE || len(binding.Lhs) != 1 || len(binding.Rhs) != 1 ||
		!slices.Contains(fn.node.Body.List, ast.Stmt(binding)) ||
		nameRef(fn, g.fset.Position(binding.Pos()).Line) != effect.OpenAt {
		return fmt.Errorf("proof.effect.open_at: укажите создание того же локального процесса")
	}
	command, ok := ast.Unparen(binding.Rhs[0]).(*ast.CallExpr)
	if !ok || len(command.Args) < 2 || !g.namePackageSelector(fn, command.Fun, "os/exec", "CommandContext") ||
		!sameNameExpression(command.Args[1], effect.Path) || !g.nameOperationReachable(fn, command) {
		return fmt.Errorf("proof.effect.path: укажите фактический исполняемый файл в exec.CommandContext")
	}
	assign, err := g.nameNodeAt(fn, effect.StdinAt, func(node ast.Node) bool {
		stmt, ok := node.(*ast.AssignStmt)
		return ok && stmt.Tok == token.ASSIGN && len(stmt.Lhs) == 1 && len(stmt.Rhs) == 1
	})
	stdin, ok := assign.(*ast.AssignStmt)
	if err != nil || !ok || !slices.Contains(fn.node.Body.List, ast.Stmt(stdin)) ||
		assign.Pos() <= binding.End() || assign.End() >= run.Pos() {
		return fmt.Errorf("proof.effect.stdin_at: укажите прямое присваивание входа перед Run")
	}
	target, ok := ast.Unparen(stdin.Lhs[0]).(*ast.SelectorExpr)
	if !ok || target.Sel.Name != "Stdin" || !nameUsesObject(target.X, cmd.Obj) ||
		!sameNameExpression(target, write.Target) {
		return fmt.Errorf("write_evidence.target: укажите Stdin того же процесса")
	}
	reader, ok := ast.Unparen(stdin.Rhs[0]).(*ast.CallExpr)
	if !ok || len(reader.Args) != 1 || !g.namePackageSelector(fn, reader.Fun, "bytes", "NewReader") ||
		!sameNameExpression(reader.Args[0], write.Value) {
		return fmt.Errorf("write_evidence.value: укажите фактический аргумент bytes.NewReader")
	}
	payload, ok := ast.Unparen(reader.Args[0]).(*ast.Ident)
	if !ok || payload.Obj == nil || payload.Obj.Kind != ast.Var ||
		!g.nameProcessStdinStable(fn, cmd, binding, target, payload, run) {
		return fmt.Errorf("proof.effect: процесс и исходные байты не должны заменяться до запуска")
	}
	if objects := nameProofObjects(pair); e.Result == "checked" && len(objects) != 0 &&
		!sameObjectName(objects, []string{"Stdin"}) {
		return fmt.Errorf("proof.effect: операция подтверждает поток Stdin")
	}
	return checkNameWriteWordLinks(pair.Proof.Words, nameWriteLines(e, map[string]bool{
		write.WriteAt: true, effect.OpenAt: true, effect.StdinAt: true,
	}))
}

func (g *queryGoSource) nameProcessStdinStable(fn queryFunc, cmd *ast.Ident, binding *ast.AssignStmt, stdin *ast.SelectorExpr, payload *ast.Ident, run *ast.CallExpr) bool {
	stable := true
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, parents []ast.Node) bool {
		if !stable || node.Pos() >= run.Pos() {
			return false
		}
		if stmt, ok := node.(*ast.AssignStmt); ok && stmt.Tok == token.ASSIGN && len(stmt.Lhs) == 1 && len(stmt.Rhs) == 1 {
			field, _ := ast.Unparen(stmt.Lhs[0]).(*ast.SelectorExpr)
			if field != nil && field.Sel.Name == "Cancel" && nameUsesObject(field.X, cmd.Obj) {
				stable = slices.Contains(fn.node.Body.List, ast.Stmt(stmt)) && g.nameProcessStdinGroupCancel(fn, stmt.Rhs[0], cmd)
				return false
			}
		}
		id, ok := node.(*ast.Ident)
		if !ok {
			return true
		}
		if id.Obj == payload.Obj {
			declaration, _ := payload.Obj.Decl.(ast.Node)
			stable = id == payload || declaration != nil && nameStateContains(declaration, id)
		}
		if id.Obj != cmd.Obj || id.Pos() <= binding.End() {
			return stable
		}
		if len(parents) < 2 {
			stable = false
			return false
		}
		sel, ok := parents[len(parents)-1].(*ast.SelectorExpr)
		if ok && sel == stdin {
			return stable
		}
		if !ok || sel.X != id || !slices.Contains([]string{"Dir", "Env", "ExtraFiles", "Stderr", "Stdout", "SysProcAttr", "WaitDelay"}, sel.Sel.Name) {
			stable = false
			return false
		}
		stmt, ok := parents[len(parents)-2].(*ast.AssignStmt)
		stable = ok && stmt.Tok == token.ASSIGN && len(stmt.Lhs) == 1 && stmt.Lhs[0] == sel
		if !stable && sel.Sel.Name == "Env" && len(parents) >= 3 {
			appendEnv, isCall := parents[len(parents)-2].(*ast.CallExpr)
			stmt, isAssignment := parents[len(parents)-3].(*ast.AssignStmt)
			if !isCall || !isAssignment || stmt.Tok != token.ASSIGN || len(stmt.Lhs) != 1 || len(stmt.Rhs) != 1 ||
				stmt.Rhs[0] != appendEnv || len(appendEnv.Args) == 0 || appendEnv.Args[0] != sel {
				return false
			}
			appendName, builtin := ast.Unparen(appendEnv.Fun).(*ast.Ident)
			destination, sameField := ast.Unparen(stmt.Lhs[0]).(*ast.SelectorExpr)
			stable = builtin && appendName.Name == "append" && appendName.Obj == nil &&
				g.nameUniverseIdentifier(fn, "append") && sameField && destination.Sel.Name == "Env" &&
				nameUsesObject(destination.X, cmd.Obj)
		}
		return stable
	})
	return stable
}

func (g *queryGoSource) nameProcessStdinGroupCancel(fn queryFunc, callback ast.Expr, cmd *ast.Ident) bool {
	const cancel = `func() error {
		if err := syscall.Kill(-%s.Process.Pid, syscall.SIGKILL); !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return os.ErrProcessDone
	}`
	if !sameNameExpression(callback, fmt.Sprintf(cancel, cmd.Name)) || !g.nameUniverseIdentifier(fn, "error") {
		return false
	}
	for node := range ast.Preorder(callback) {
		if selector, ok := node.(*ast.SelectorExpr); ok {
			switch selector.Sel.Name {
			case "Process":
				if !nameUsesObject(selector.X, cmd.Obj) {
					return false
				}
			case "Kill":
				if !g.namePackageSelector(fn, selector, "syscall", "Kill") {
					return false
				}
			case "Is":
				if !g.namePackageSelector(fn, selector, "errors", "Is") {
					return false
				}
			case "ErrProcessDone":
				if !g.namePackageSelector(fn, selector, "os", "ErrProcessDone") {
					return false
				}
			}
		}
	}
	return true
}
