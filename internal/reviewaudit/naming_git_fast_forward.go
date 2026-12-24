package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
)

type NameFastForward struct {
	Runner    string `json:"runner"`
	Root      string `json:"root"`
	BeforeAt  string `json:"before_at"`
	BeforeRef string `json:"before_ref"`
	SuccessAt string `json:"success_at"`
}

func (g *queryGoSource) checkNameFastForward(e Evidence, entry queryFunc) error {
	pair, write := e.ObjectComparison, e.WriteEvidence
	proof, effect := pair.Proof, pair.Proof.Effect
	spec := effect.FastForward
	if pair.Actual != "HEAD" || write.Target != "HEAD" || pair.ActualAt != write.WriteAt ||
		effect.OpenAt != "" || effect.Path != "" || effect.Status != "" || effect.Use != nil || effect.Group != nil ||
		proof.Type != "" || len(proof.Guards) != 0 {
		return fmt.Errorf("proof.effect.fast_forward: укажите текущую ссылку HEAD как цель слияния")
	}
	typed, err := g.nameStateSource(entry)
	if err != nil {
		return err
	}
	path := nameGitPath{g: g, fn: entry, typed: typed}
	for i, hop := range write.Calls {
		path, err = path.follow(hop)
		if err != nil {
			return fmt.Errorf("write_evidence.calls[%d]: %w", i, err)
		}
	}
	fn := path.fn
	if spec == nil || path.typed == nil {
		return fmt.Errorf("proof.effect.fast_forward: укажите обёртку Git и проверку результата")
	}
	runner, err := g.declaration(spec.Runner)
	if err != nil || !g.nameFastForwardRunner(runner) {
		return fmt.Errorf("proof.effect.fast_forward.runner: укажите обёртку, которая передаёт root и argv в gitrun.Run")
	}
	merge, parents, err := g.call(fn, write.WriteAt, func(expr ast.Expr) bool {
		return calledName(expr) == runner.node.Name.Name
	})
	if err != nil || !g.nameLocalFileCall(fn, runner, merge) || len(merge.Args) != 4 || merge.Ellipsis.IsValid() ||
		!sameNameExpression(merge, proof.Expression) || !sameNameExpression(merge.Args[0], spec.Root) ||
		nameSettingKey(merge.Args[1]) != "merge" || nameSettingKey(merge.Args[2]) != "--ff-only" ||
		!sameNameExpression(merge.Args[3], write.Value) || !path.typed.reachable(fn, merge) {
		return fmt.Errorf("proof.effect.fast_forward: нужен достижимый git(root, \"merge\", \"--ff-only\", revision) без изменения аргументов")
	}
	revision := merge.Args[3]
	if !g.nameFastForwardRevision(fn, runner, revision, merge) {
		return fmt.Errorf("proof.effect.fast_forward: укажите проверенный параметр ветки или коммита")
	}
	before, beforeParents, err := g.call(fn, spec.BeforeAt, func(expr ast.Expr) bool {
		return calledName(expr) == runner.node.Name.Name
	})
	if err != nil || !g.nameLocalFileCall(fn, runner, before) || len(before.Args) != 3 || before.Ellipsis.IsValid() ||
		nameSettingKey(before.Args[1]) != "rev-parse" || !sameNameExpression(before.Args[2], spec.BeforeRef) ||
		!sameNameExpression(before.Args[0], spec.Root) || before.End() >= merge.Pos() ||
		!path.typed.sameStorage(before.Args[0], merge.Args[0]) || !path.typed.stable(fn.node.Body, before.Pos(), merge.Pos(), merge.Args[0]) ||
		!path.typed.reachable(fn, before) {
		return fmt.Errorf("proof.effect.fast_forward.before_at: укажите более ранний rev-parse в том же дереве без подмены корня")
	}
	previous, ok := beforeParents[len(beforeParents)-1].(*ast.AssignStmt)
	if !ok || len(previous.Lhs) != 2 || len(previous.Rhs) != 1 || previous.Rhs[0] != before ||
		!path.typed.stable(fn.node.Body, previous.End(), merge.Pos(), previous.Lhs[0]) {
		return fmt.Errorf("proof.effect.fast_forward.before_at: покажите сохранение предыдущей вершины")
	}
	if err := g.checkNameFastForwardSuccess(fn, merge, parents, spec.SuccessAt, previous.Lhs[0]); err != nil {
		return err
	}
	return checkNameWriteWordLinks(proof.Words, nameWriteLines(e, map[string]bool{
		write.WriteAt: true, spec.BeforeAt: true, spec.SuccessAt: true,
	}))
}

func (g *queryGoSource) nameFastForwardRunner(fn queryFunc) bool {
	body := fn.node.Body.List
	params := paramNames(fn.node.Type.Params)
	if fn.node.Recv != nil || len(body) != 3 || len(params) != 2 || len(fn.node.Type.Params.List) != 2 {
		return false
	}
	expansion, ok := fn.node.Type.Params.List[1].Type.(*ast.Ellipsis)
	if !ok || !sameNameExpression(fn.node.Type.Params.List[0].Type, "string") || !sameNameExpression(expansion.Elt, "string") {
		return false
	}
	timeout, limit, failed := nameDurableBinding(body[0])
	if !g.nameDurableCall(fn, timeout, nameGitrunImport, "Timeout", 0) || limit == nil || failed == nil ||
		!g.nameFastForwardRunnerError(fn, body[1], failed) {
		return false
	}
	run, ok := nameFileReturn(body[2]).(*ast.CallExpr)
	return ok && g.nameDurableCall(fn, run, nameGitrunImport, "Run", 3) &&
		nameUsesObject(run.Args[0], fn.node.Type.Params.List[0].Names[0].Obj) &&
		nameUsesObject(run.Args[1], fn.node.Type.Params.List[1].Names[0].Obj) &&
		nameUsesObject(run.Args[2], limit)
}

func (g *queryGoSource) nameFastForwardRunnerError(fn queryFunc, statement ast.Stmt, failure *ast.Object) bool {
	guard, ok := statement.(*ast.IfStmt)
	if !ok || guard.Init != nil || guard.Else != nil || len(guard.Body.List) != 1 ||
		!g.nameFlockNilComparison(fn, guard.Cond, failure, token.NEQ) {
		return false
	}
	ret, ok := guard.Body.List[0].(*ast.ReturnStmt)
	return ok && len(ret.Results) == 2 && sameNameExpression(ret.Results[0], `""`) &&
		nameUsesObject(ret.Results[1], failure)
}

func (g *queryGoSource) nameFastForwardRevision(fn, runner queryFunc, revision ast.Expr, merge *ast.CallExpr) bool {
	param := nameFileParameter(fn, revision)
	if param == nil {
		return false
	}
	for node := range ast.Preorder(fn.node.Body) {
		if node.Pos() >= merge.Pos() {
			continue
		}
		switch n := node.(type) {
		case *ast.AssignStmt:
			for i, target := range n.Lhs {
				if !nameUsesObject(target, param) {
					continue
				}
				if n.Tok != token.ASSIGN || len(n.Lhs) != 2 || i != 0 || len(n.Rhs) != 1 {
					return false
				}
				call, ok := ast.Unparen(n.Rhs[0]).(*ast.CallExpr)
				if !ok || !g.nameLocalFileCall(fn, runner, call) || len(call.Args) != 3 || call.Ellipsis.IsValid() ||
					nameSettingKey(call.Args[1]) != "rev-parse" || nameSettingKey(call.Args[2]) != "HEAD" {
					return false
				}
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND && nameUsesObject(n.X, param) {
				return false
			}
		case *ast.RangeStmt:
			if nameUsesObject(n.Key, param) || nameUsesObject(n.Value, param) {
				return false
			}
		case *ast.IncDecStmt:
			if nameUsesObject(n.X, param) {
				return false
			}
		}
	}
	return true
}

func (g *queryGoSource) checkNameFastForwardSuccess(fn queryFunc, merge *ast.CallExpr, parents []ast.Node, at string, previous ast.Expr) error {
	if len(parents) < 2 {
		return fmt.Errorf("proof.effect.fast_forward.success_at: покажите проверку ошибки слияния")
	}
	assign, ok := parents[len(parents)-1].(*ast.AssignStmt)
	if !ok || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 || assign.Rhs[0] != merge {
		return fmt.Errorf("proof.effect.fast_forward.success_at: вызов должен возвращать проверяемую ошибку")
	}
	errID, ok := assign.Lhs[1].(*ast.Ident)
	if !ok || errID.Obj == nil {
		return fmt.Errorf("proof.effect.fast_forward.success_at: укажите полученную ошибку")
	}
	var guard *ast.IfStmt
	polarity := token.EQL
	switch parent := parents[len(parents)-2].(type) {
	case *ast.IfStmt:
		if parent.Init == assign {
			guard, polarity = parent, token.NEQ
		}
	case *ast.BlockStmt:
		idx := slices.Index(parent.List, ast.Stmt(assign))
		if idx >= 0 && idx+1 < len(parent.List) {
			guard, _ = parent.List[idx+1].(*ast.IfStmt)
		}
	}
	if guard == nil || nameRef(fn, g.fset.Position(guard.Pos()).Line) != at || guard.Else != nil ||
		len(guard.Body.List) != 1 || !g.nameFlockNilComparison(fn, guard.Cond, errID.Obj, polarity) {
		return fmt.Errorf("proof.effect.fast_forward.success_at: покажите условие для ошибки именно этого merge")
	}
	ret, ok := guard.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) == 0 {
		return fmt.Errorf("proof.effect.fast_forward.success_at: проверенная ветка должна завершаться возвратом")
	}
	if polarity == token.NEQ {
		if last := ret.Results[len(ret.Results)-1]; !nameUsesObject(last, errID.Obj) {
			call, ok := ast.Unparen(last).(*ast.CallExpr)
			if !ok || !g.namePackageSelector(fn, call.Fun, "fmt", "Errorf") {
				return fmt.Errorf("proof.effect.fast_forward.success_at: при отказе merge нужна ненулевая ошибка")
			}
		}
		idx := slices.Index(fn.node.Body.List, ast.Stmt(guard))
		if idx < 0 || idx+1 >= len(fn.node.Body.List) {
			return fmt.Errorf("proof.effect.fast_forward.success_at: укажите итоговый возврат после успешного merge")
		}
		ret, ok = fn.node.Body.List[idx+1].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 4 {
			return fmt.Errorf("proof.effect.fast_forward.success_at: после успешного merge верните диапазон и число доборов")
		}
		sha, ok := ast.Unparen(merge.Args[3]).(*ast.Ident)
		if !ok || sha.Obj == nil || !nameUsesObject(ret.Results[1], sha.Obj) {
			return fmt.Errorf("proof.effect.fast_forward.success_at: после успешного merge верните слитый коммит")
		}
	}
	old, ok := ast.Unparen(previous).(*ast.Ident)
	if !ok || old.Obj == nil || !nameUsesObject(ret.Results[0], old.Obj) ||
		!g.namePointerBuiltin(fn, ret.Results[len(ret.Results)-1], "nil") {
		return fmt.Errorf("proof.effect.fast_forward.success_at: возврат должен содержать прежнюю вершину при успехе merge")
	}
	return nil
}
