package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

func (s *nameStateSource) checkNameStateTest(e Evidence, writer, test queryFunc) error {
	pair := e.ObjectComparison
	a, w := pair.Proof.Assignment, e.WriteEvidence
	if len(a.State.Calls) != 1 || a.State.Calls[0].Declaration != a.Use.Declaration || !s.transitionTest(test) ||
		len(w.Calls) > 1 || len(w.Calls) == 1 && w.Calls[0].At != a.State.Calls[0].At {
		return fmt.Errorf("proof.assignment.state: укажите один прямой вызов записи и чтение в том же тесте")
	}
	invoke, err := s.callSite(test, writer, a.State.Calls[0].At)
	if err != nil {
		return err
	}
	read, err := s.expression(test, a.Use)
	if err != nil {
		return err
	}
	callStmt := s.controlStatement(test, invoke)
	observed, ok := s.controlStatement(test, read).(*ast.IfStmt)
	if !ok || !s.transitionCallStatement(test, callStmt, invoke) || !s.transitionFailsTest(test, observed) ||
		!nameStateNextStatement(test.node.Body, callStmt, observed) || !s.transitionReadInAssertion(observed, read) {
		return fmt.Errorf("proof.assignment.state: тест должен проверить записанное значение сразу после вызова")
	}
	if a.State.Kind == "map_delete_test" {
		return s.checkNameStateTestDelete(e, writer, test, invoke, read, observed)
	}
	return s.checkNameStateTestField(e, writer, test, invoke, read, observed)
}

func (s *nameStateSource) transitionTest(test queryFunc) bool {
	if !strings.HasSuffix(test.file, "_test.go") || !strings.HasPrefix(test.node.Name.Name, "Test") ||
		test.node.Recv != nil || len(test.node.Type.Params.List) != 1 || test.node.Type.Results != nil {
		return false
	}
	param, ok := test.node.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok || !s.namePackageSelector(test, param.X, "testing", "T") {
		return false
	}
	for n := range ast.Preorder(test.node.Body) {
		switch n.(type) {
		case *ast.GoStmt, *ast.DeferStmt, *ast.LabeledStmt, *ast.FuncLit:
			return false
		}
	}
	return true
}

func (s *nameStateSource) transitionCallStatement(test queryFunc, stmt ast.Stmt, call *ast.CallExpr) bool {
	switch stmt := stmt.(type) {
	case *ast.ExprStmt:
		return ast.Unparen(stmt.X) == call
	case *ast.IfStmt:
		negated, ok := ast.Unparen(stmt.Cond).(*ast.UnaryExpr)
		return ok && negated.Op == token.NOT && ast.Unparen(negated.X) == call && stmt.Init == nil && s.transitionFailsTest(test, stmt)
	}
	return false
}

func (s *nameStateSource) transitionFailsTest(test queryFunc, stmt *ast.IfStmt) bool {
	if stmt.Else != nil || len(stmt.Body.List) != 1 {
		return false
	}
	statement, ok := stmt.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := ast.Unparen(statement.X).(*ast.CallExpr)
	if !ok {
		return false
	}
	method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	return ok && (method.Sel.Name == "Fatal" || method.Sel.Name == "Fatalf") && s.object(method.X) == s.parameter(test, 0)
}

func (s *nameStateSource) transitionReadInAssertion(assertion *ast.IfStmt, read ast.Expr) bool {
	if s.transitionComparison(assertion.Cond, read) {
		return true
	}
	binding, ok := assertion.Init.(*ast.AssignStmt)
	if !ok || binding.Tok != token.DEFINE || len(binding.Rhs) != 1 || ast.Unparen(binding.Rhs[0]) != read {
		return false
	}
	for _, lhs := range binding.Lhs {
		if object := s.object(lhs); object != nil && object.Name() != "_" && s.transitionComparison(assertion.Cond, lhs) {
			return true
		}
	}
	return false
}

// A passing disjunction of failure conditions must evaluate every term.
func (s *nameStateSource) transitionComparison(condition, read ast.Expr) bool {
	if s.sameStorage(condition, read) {
		return true
	}
	comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok {
		return false
	}
	switch comparison.Op {
	case token.LOR:
		return s.transitionComparison(comparison.X, read) || s.transitionComparison(comparison.Y, read)
	case token.EQL, token.NEQ:
		return s.transitionObservedValue(comparison.X, read) && s.transitionExpectedValue(comparison.Y, read) ||
			s.transitionObservedValue(comparison.Y, read) && s.transitionExpectedValue(comparison.X, read)
	}
	return false
}

func (s *nameStateSource) transitionObservedValue(expr, read ast.Expr) bool {
	for expr != nil {
		if expr == read || s.sameStorage(expr, read) {
			return true
		}
		field, ok := ast.Unparen(expr).(*ast.SelectorExpr)
		if !ok || s.selection(field) == nil || s.selection(field).Kind() != types.FieldVal {
			return false
		}
		expr = field.X
	}
	return false
}

func (s *nameStateSource) transitionExpectedValue(expr, read ast.Expr) bool {
	return !s.transitionObservedValue(expr, read) && (s.Types[expr].Value != nil || s.object(expr) == types.Universe.Lookup("nil"))
}

func (s *nameStateSource) checkNameStateTestDelete(e Evidence, writer, test queryFunc, invoke *ast.CallExpr, read ast.Expr, observed *ast.IfStmt) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	invalid := fmt.Errorf("proof.assignment.state: тест должен проверить отсутствие того же ключа в исходном реестре")
	call, _, err := s.call(writer, w.WriteAt, func(x ast.Expr) bool { return s.object(x) == types.Universe.Lookup("delete") })
	if err != nil || len(call.Args) != 2 || !sameNameExpression(call, pair.Proof.Expression) ||
		!sameNameExpression(call.Args[0], w.Target) || !sameNameExpression(call.Args[1], w.Value) ||
		!s.namesField(call.Args[0], pair.Actual, pair.ActualAt) || pair.Proof.Assignment.State.GuardAt != "" {
		return invalid
	}
	registry := ast.Unparen(call.Args[0]).(*ast.SelectorExpr)
	key := s.argument(writer, invoke, s.object(call.Args[1]))
	index, ok := read.(*ast.IndexExpr)
	stmt := s.enclosingStatement(writer, call)
	binding, declared := observed.Init.(*ast.AssignStmt)
	if !ok || !declared || len(binding.Lhs) != 2 || !s.transitionFailureTerm(observed.Cond, binding.Lhs[1]) ||
		!slices.Contains(writer.node.Body.List, stmt) || !s.reachable(writer, call) || !s.transitionFieldMatches(writer, invoke, registry, index.X) ||
		key == nil || !s.transitionKey(key, index.Index) || !s.stable(writer.node.Body, writer.node.Body.Pos(), writer.node.Body.End(), call.Args[1]) ||
		!s.canonicalMapBody(writer.node.Body, s.selection(registry).Obj(), nil, nil) || !s.transitionFixtureHasEntry(test, invoke, index) {
		return invalid
	}
	return nil
}

func (s *nameStateSource) transitionFailureTerm(condition, wanted ast.Expr) bool {
	if s.sameStorage(condition, wanted) {
		return true
	}
	b, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	return ok && b.Op == token.LOR && (s.transitionFailureTerm(b.X, wanted) || s.transitionFailureTerm(b.Y, wanted))
}

func (s *nameStateSource) transitionKey(argument, read ast.Expr) bool {
	if s.sameStorage(argument, read) {
		return true
	}
	a, b := s.Types[argument].Value, s.Types[read].Value
	return a != nil && b != nil && a.Kind() == b.Kind() && a.ExactString() == b.ExactString()
}

func (s *nameStateSource) checkNameStateTestField(e Evidence, writer, test queryFunc, invoke *ast.CallExpr, read ast.Expr, observed *ast.IfStmt) error {
	pair := e.ObjectComparison
	a := pair.Proof.Assignment
	write, err := s.assignment(writer, a.Writes[0], pair.Proof.Expression)
	if err != nil {
		return err
	}
	invalid := fmt.Errorf("proof.assignment.state: проверьте поле исходного экземпляра после записи под условием того же поколения")
	field, ok := ast.Unparen(write.Lhs[0]).(*ast.SelectorExpr)
	if !ok || !s.namesField(field, pair.Actual, pair.ActualAt) || !s.transitionClearAssertion(write.Rhs[0], observed.Cond, read) {
		return invalid
	}
	for value := read; value != nil; {
		if s.transitionFieldMatches(writer, invoke, field, value) && s.transitionFixture(test, invoke, value) != nil &&
			s.transitionGenerationGuard(writer, test, invoke, write, field, a.State.GuardAt, observed, read) {
			return nil
		}
		selector, ok := ast.Unparen(value).(*ast.SelectorExpr)
		if !ok {
			break
		}
		value = selector.X
	}
	return invalid
}

func (s *nameStateSource) transitionClearAssertion(written, condition, read ast.Expr) bool {
	literal, empty := ast.Unparen(written).(*ast.CompositeLit)
	if !(empty && len(literal.Elts) == 0 || s.object(written) == types.Universe.Lookup("nil")) {
		return true
	}
	b, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok {
		return false
	}
	if b.Op == token.LOR {
		return s.transitionClearAssertion(written, b.X, read) || s.transitionClearAssertion(written, b.Y, read)
	}
	nilValue := types.Universe.Lookup("nil")
	return b.Op == token.NEQ && (s.sameStorage(b.X, read) && s.object(b.Y) == nilValue || s.sameStorage(b.Y, read) && s.object(b.X) == nilValue)
}

func (s *nameStateSource) transitionFieldMatches(writer queryFunc, invoke *ast.CallExpr, written, read ast.Expr) bool {
	if base := s.object(written); base != nil {
		argument := s.argument(writer, invoke, base)
		return argument != nil && s.sameStorage(argument, read)
	}
	left, right := s.selection(written), s.selection(read)
	return left != nil && right != nil && left.Kind() == types.FieldVal && right.Kind() == types.FieldVal &&
		len(left.Index()) == 1 && len(right.Index()) == 1 && left.Obj() == right.Obj() &&
		s.transitionFieldMatches(writer, invoke, ast.Unparen(written).(*ast.SelectorExpr).X, ast.Unparen(read).(*ast.SelectorExpr).X)
}

func (s *nameStateSource) transitionFixture(test queryFunc, invoke *ast.CallExpr, field ast.Expr) *ast.CompositeLit {
	root := transitionRoot(field)
	for _, stmt := range test.node.Body.List {
		binding, ok := stmt.(*ast.AssignStmt)
		if !ok || binding.Tok != token.DEFINE || len(binding.Lhs) != 1 || !s.sameStorage(binding.Lhs[0], root) || len(binding.Rhs) != 1 || binding.End() >= invoke.Pos() {
			continue
		}
		if allocate, ok := ast.Unparen(binding.Rhs[0]).(*ast.UnaryExpr); ok && allocate.Op == token.AND {
			literal, _ := ast.Unparen(allocate.X).(*ast.CompositeLit)
			if s.stable(test.node.Body, binding.End(), invoke.Pos(), root) {
				return literal
			}
		}
	}
	return nil
}

func transitionRoot(expr ast.Expr) ast.Expr {
	for {
		selector, ok := ast.Unparen(expr).(*ast.SelectorExpr)
		if !ok {
			return expr
		}
		expr = selector.X
	}
}

func (s *nameStateSource) transitionGenerationGuard(writer, test queryFunc, invoke *ast.CallExpr, write *ast.AssignStmt, field *ast.SelectorExpr, at string, observed *ast.IfStmt, read ast.Expr) bool {
	guard, err := s.nameNodeAt(writer, at, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.IfStmt, *ast.CaseClause:
			return true
		}
		return false
	})
	if err != nil {
		return false
	}
	var condition ast.Expr
	switch guard := guard.(type) {
	case *ast.IfStmt:
		if guard.Init != nil || len(guard.Body.List) != 2 || guard.Body.List[0] != write {
			return false
		}
		ret, ok := guard.Body.List[1].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 || s.object(ret.Results[0]) != types.Universe.Lookup("true") {
			return false
		}
		condition = guard.Cond
	case *ast.CaseClause:
		last, ok := writer.node.Body.List[len(writer.node.Body.List)-1].(*ast.SwitchStmt)
		if !ok || last.Tag != nil || last.Init != nil || len(last.Body.List) == 0 || last.Body.List[0] != guard ||
			len(guard.List) != 1 || len(guard.Body) != 1 || guard.Body[0] != write {
			return false
		}
		condition = guard.List[0]
	}
	check, owner, event := s.transitionGenerationEquality(writer, condition, transitionRoot(field))
	if enabled, known := s.boolean(condition); check == nil || known && !enabled ||
		!s.transitionPureGuard(condition, make(map[types.Object]bool)) || !s.transitionMatchingGuardCalls(writer, test, invoke, field, event, condition) ||
		!s.stable(writer.node.Body, writer.node.Body.Pos(), write.Pos(), field.X) || !s.transitionKnownDefers(writer) {
		return false
	}
	left, right := s.transitionFixtureScalar(test, invoke, s.argument(writer, invoke, s.object(transitionRoot(owner))), s.selection(owner).Obj()),
		s.transitionFixtureScalar(test, invoke, s.argument(writer, invoke, s.object(transitionRoot(event))), s.selection(event).Obj())
	if left == nil || right == nil || left.Kind() != right.Kind() || left.ExactString() != right.ExactString() ||
		!s.stable(writer.node.Body, writer.node.Body.Pos(), write.Pos(), owner) ||
		!s.mapFieldStable(writer.node.Body, writer.node.Body.Pos(), write.Pos(), s.selection(event).Obj()) {
		return false
	}
	// A published result exposes its generation. Match the actual member
	// checked by the test, even when another member has the same fixture value.
	_, publishes := guard.(*ast.IfStmt)
	return !publishes || s.transitionObservedGeneration(observed, read, s.selection(event).Obj(), right)
}

func (s *nameStateSource) transitionObservedGeneration(assertion *ast.IfStmt, read ast.Expr, member types.Object, generation constant.Value) bool {
	binding, ok := assertion.Init.(*ast.AssignStmt)
	if ok && binding.Tok == token.DEFINE && len(binding.Lhs) == 1 && len(binding.Rhs) == 1 && ast.Unparen(binding.Rhs[0]) == read {
		read = binding.Lhs[0]
	}
	var observes func(ast.Expr) bool
	observes = func(condition ast.Expr) bool {
		comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
		if !ok {
			return false
		}
		switch comparison.Op {
		case token.LOR:
			return observes(comparison.X) || observes(comparison.Y)
		case token.NEQ:
			for _, operands := range [][2]ast.Expr{{comparison.X, comparison.Y}, {comparison.Y, comparison.X}} {
				picked := s.selection(operands[0])
				expected := s.Types[ast.Unparen(operands[1])].Value
				if picked != nil && picked.Obj() == member && s.transitionObservedValue(operands[0], read) &&
					expected != nil && expected.Kind() == generation.Kind() && expected.ExactString() == generation.ExactString() {
					return true
				}
			}
		}
		return false
	}
	return observes(assertion.Cond)
}

func (s *nameStateSource) transitionGenerationEquality(writer queryFunc, condition, owner ast.Expr) (*ast.BinaryExpr, ast.Expr, ast.Expr) {
	check, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok {
		return nil, nil, nil
	}
	if check.Op == token.LAND {
		return s.transitionGenerationEquality(writer, check.X, owner)
	}
	left, right := s.selection(check.X), s.selection(check.Y)
	if check.Op != token.EQL || !s.reflexiveScalar(check.X) || left == nil || right == nil || len(left.Index()) != 1 || len(right.Index()) != 1 {
		return nil, nil, nil
	}
	a, b := check.X, check.Y
	if s.sameStorage(transitionRoot(b), owner) {
		a, b = b, a
	}
	for i := range paramNames(writer.node.Type.Params) {
		if s.sameStorage(transitionRoot(a), owner) && !s.sameStorage(transitionRoot(b), owner) && s.object(transitionRoot(b)) == s.parameter(writer, i) {
			return check, a, b
		}
	}
	return nil, nil, nil
}

func (s *nameStateSource) transitionKnownDefers(writer queryFunc) bool {
	for n := range ast.Preorder(writer.node.Body) {
		switch node := n.(type) {
		case *ast.GoStmt, *ast.LabeledStmt:
			return false
		case *ast.DeferStmt:
			method, ok := ast.Unparen(node.Call.Fun).(*ast.SelectorExpr)
			if !ok || method.Sel.Name != "Unlock" || len(node.Call.Args) != 0 || !s.transitionMutex(method.X) {
				return false
			}
		}
	}
	return true
}

func (s *nameStateSource) transitionMutex(expr ast.Expr) bool {
	field := s.selection(expr)
	if field == nil || field.Kind() != types.FieldVal || len(field.Index()) != 1 {
		return false
	}
	for file, tree := range s.files {
		if s.fset.Position(tree.Pos()).Filename != s.fset.Position(field.Obj().Pos()).Filename {
			continue
		}
		for n := range ast.Preorder(tree) {
			declaration, ok := n.(*ast.Field)
			if ok && slices.ContainsFunc(declaration.Names, func(id *ast.Ident) bool { return id.Pos() == field.Obj().Pos() }) {
				return s.namePackageSelector(file, declaration.Type, "sync", "Mutex")
			}
		}
	}
	return false
}
