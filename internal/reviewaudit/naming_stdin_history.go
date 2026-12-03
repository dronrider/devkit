package reviewaudit

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

func (s *nameStateSource) processBoundFinal(fn queryFunc, binding ast.Expr, use token.Pos) map[types.Object]string {
	definition := s.processLocalDefinition(fn, binding)
	if definition == nil || definition.End() >= use || !s.stable(fn.node.Body, definition.End(), use, binding) {
		return nil
	}
	literal, ok := ast.Unparen(definition.Rhs[0]).(*ast.CompositeLit)
	if !ok || len(literal.Elts) == 0 {
		return nil
	}
	fields := make(map[types.Object]string, len(literal.Elts))
	for _, elt := range literal.Elts {
		pair, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return nil
		}
		field := s.object(pair.Key)
		value := s.Types[pair.Value].Value
		if field == nil || value == nil || value.Kind() != constant.String {
			return nil
		}
		fields[field] = constant.StringVal(value)
	}
	return fields
}

func (s *nameStateSource) processTestHistory(fn queryFunc, at, checkAt string, cmd ast.Expr, request *ast.CallExpr) (string, map[types.Object]string) {
	reader, parents, err := s.call(fn, at, func(expr ast.Expr) bool {
		return s.namePackageSelector(fn, expr, "os", "ReadFile")
	})
	if err != nil || len(reader.Args) != 1 || len(parents) < 2 || reader.Pos() <= request.End() || !s.reachable(fn, reader) {
		return "", nil
	}
	path := s.processTestFile(fn, reader.Args[0], cmd)
	binding, ok := parents[len(parents)-1].(*ast.AssignStmt)
	if path == "" || !ok || binding.Tok != token.DEFINE || len(binding.Lhs) != 2 || len(binding.Rhs) != 1 || binding.Rhs[0] != reader {
		return "", nil
	}
	check, _ := channelNodeAt[*ast.IfStmt](s.queryGoSource, fn, checkAt)
	expected, history := s.processHistoryCheck(fn, check)
	if expected == nil || history == nil || !s.processHistoryDecode(fn, binding, check, history) {
		return "", nil
	}
	return path, s.processBoundFinal(fn, expected, check.Pos())
}

func (s *nameStateSource) processHistoryCheck(fn queryFunc, guard *ast.IfStmt) (ast.Expr, ast.Expr) {
	if guard == nil || guard.Else != nil || len(guard.Body.List) != 1 || !s.reachable(fn, guard) {
		return nil, nil
	}
	init, ok := guard.Init.(*ast.AssignStmt)
	if !ok || init.Tok != token.DEFINE || len(init.Lhs) != 2 || len(init.Rhs) != 1 {
		return nil, nil
	}
	load, ok := ast.Unparen(init.Rhs[0]).(*ast.CallExpr)
	if !ok || len(load.Args) != 0 || s.localFunction(load.Fun).node == nil {
		return nil, nil
	}
	project, ok := ast.Unparen(load.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, nil
	}
	item, ok := ast.Unparen(project.X).(*ast.IndexExpr)
	if !ok || !sameNameExpression(item.Index, "0") || s.object(item.X) == nil {
		return nil, nil
	}
	cond, ok := ast.Unparen(guard.Cond).(*ast.BinaryExpr)
	fatal := nameHTTPCallStatement(guard.Body.List[0])
	tester := s.nameProcessTestParameter(fn)
	if !ok || cond.Op != token.NEQ || !s.sameStorage(cond.X, init.Lhs[1]) || s.object(cond.Y) == nil ||
		fatal == nil || tester == nil || nameTestingMethod(fatal, tester) != "Fatalf" {
		return nil, nil
	}
	return cond.Y, item.X
}

func (s *nameStateSource) processHistoryDecode(fn queryFunc, read *ast.AssignStmt, check *ast.IfStmt, history ast.Expr) bool {
	for _, stmt := range fn.node.Body.List {
		decode, ok := stmt.(*ast.IfStmt)
		if !ok || decode.Pos() <= read.End() || decode.End() >= check.Pos() {
			continue
		}
		init, ok := decode.Init.(*ast.AssignStmt)
		if !ok || init.Tok != token.DEFINE || len(init.Lhs) != 1 || len(init.Rhs) != 1 {
			continue
		}
		call, ok := ast.Unparen(init.Rhs[0]).(*ast.CallExpr)
		if !ok || len(call.Args) != 2 || !s.namePackageSelector(fn, call.Fun, "encoding/json", "Unmarshal") ||
			!s.sameStorage(call.Args[0], read.Lhs[0]) || !s.processTestFailure(fn, decode, s.object(init.Lhs[0])) {
			continue
		}
		address, ok := ast.Unparen(call.Args[1]).(*ast.UnaryExpr)
		return ok && address.Op == token.AND && s.sameStorage(address.X, history) &&
			s.stable(fn.node.Body, read.End(), call.Pos(), read.Lhs[0]) &&
			s.stable(fn.node.Body, decode.End(), check.Pos(), history)
	}
	return false
}
