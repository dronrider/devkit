package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"slices"
)

type NameStateWrite struct {
	Drain        *Evidence       `json:"drain,omitempty"`
	Kind         string          `json:"kind"`
	GuardAt      string          `json:"guard_at"`
	Calls        []NameStateCall `json:"calls"`
	ReadCallAt   string          `json:"read_call_at,omitempty"`
	Output       *NameCodeUse    `json:"output,omitempty"`
	Method       string          `json:"method,omitempty"`
	OriginAt     string          `json:"origin_at,omitempty"`
	Registration *NameCodeUse    `json:"registration,omitempty"`
}

type NameStateCall struct {
	Declaration string `json:"declaration"`
	At          string `json:"at"`
}

type nameStateSource struct {
	*queryGoSource
	types.Info
	files map[queryFunc]*ast.File
}

type nameStateImports struct{}

func (nameStateImports) Import(importPath string) (*types.Package, error) {
	// Only selected objects declared in the source package are used as
	// evidence. Import stubs keep this check independent of the build cache.
	pkg := types.NewPackage(importPath, path.Base(importPath))
	pkg.MarkComplete()
	return pkg, nil
}

func (g *queryGoSource) nameStateSource(fn queryFunc) (*nameStateSource, error) {
	files, err := g.nameGoPackage(fn)
	if err != nil {
		return nil, err
	}
	s := &nameStateSource{queryGoSource: g, files: files, Info: types.Info{
		Defs: make(map[*ast.Ident]types.Object), Uses: make(map[*ast.Ident]types.Object),
		Types: make(map[ast.Expr]types.TypeAndValue), Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}}
	trees := make([]*ast.File, 0, len(files))
	for _, tree := range files {
		trees = append(trees, tree)
	}
	slices.SortFunc(trees, func(a, b *ast.File) int { return int(a.Pos() - b.Pos()) })
	config := types.Config{Importer: nameStateImports{}, Error: func(error) {}}
	_, _ = config.Check(path.Dir(fn.file), g.fset, trees, &s.Info)
	return s, nil
}

func (g *queryGoSource) checkNameStateWrite(e Evidence, entry, writer queryFunc) error {
	pair := e.ObjectComparison
	p := pair.Proof
	a := p.Assignment
	w := e.WriteEvidence
	if p.Type != "" || len(p.Guards) != 0 || a.TypeAt != "" || a.PointerCallAt != "" || a.NextCallReturnAt != "" ||
		len(a.Writes) != 1 || a.Writes[0].At != w.WriteAt || a.Writes[0].Target != w.Target || a.Writes[0].Value != w.Value {
		return fmt.Errorf("proof.assignment.state: укажите одну запись с совпадающими target, value и write_at")
	}
	kind := a.State.Kind
	if (kind != "map_cleanup" && a.State.Drain != nil) || (kind != "map_payload" && (a.State.Method != "" || a.State.Output != nil)) ||
		(kind != "map_lookup" && kind != "map_delete" && kind != "map_cleanup" && a.State.ReadCallAt != "") ||
		(kind != "map_delete" && (a.State.OriginAt != "" || a.State.Registration != nil)) {
		return fmt.Errorf("proof.assignment.state: поля должны соответствовать форме доказательства")
	}
	context := entry
	if len(a.State.Calls) > 0 {
		var err error
		context, err = g.nameCaller(a.State.Calls[0].Declaration)
		if err != nil || context.base != writer.base || !g.nameSameGoPackage(writer, context.file) {
			return fmt.Errorf("proof.assignment.state.calls: требуется вызывающая функция того же пакета")
		}
	}
	s, err := g.nameStateSource(context)
	if err != nil {
		return err
	}
	consumer, err := g.declaration(a.Use.Declaration)
	if err != nil || consumer.base != writer.base || s.files[queryFunc{file: consumer.file, base: consumer.base}] == nil {
		return fmt.Errorf("proof.assignment.state.use: требуется потребитель в том же пакете")
	}
	if kind == "map_delete" {
		return s.checkNameStateDelete(e, writer, context, consumer)
	}
	if kind == "field_test" || kind == "map_delete_test" {
		if err := s.checkNameStateTest(e, writer, consumer); err != nil {
			return err
		}
		return checkNameWriteWordLinks(p.Words, nameWriteLines(e, map[string]bool{
			w.WriteAt: true, pair.ActualAt: true, a.Use.At: true, a.State.GuardAt: true, a.State.Calls[0].At: true,
		}))
	}
	stmt, err := s.assignment(writer, a.Writes[0], p.Expression)
	if err != nil {
		return err
	}
	if guard := a.State.GuardAt; guard != "" {
		if !s.guarded(writer, stmt, guard) {
			return fmt.Errorf("proof.assignment.state.guard_at: укажите условие, при отказе в котором запись пропускается")
		}
	} else if kind != "field" || !s.straightLineFieldWriter(writer, stmt) {
		return fmt.Errorf("proof.assignment.state.guard_at: укажите условие или прямую последовательность присваиваний полям")
	}
	target, value := ast.Unparen(stmt.Lhs[0]), ast.Unparen(stmt.Rhs[0])
	switch kind {
	case "field":
		err = s.checkNameStateField(e, writer, consumer, stmt, target)
	case "map_lookup":
		err = s.checkNameStateLookup(e, entry, writer, context, consumer, stmt, target, value)
	case "map_cleanup":
		err = s.checkNameStateCleanup(e, entry, writer, context, consumer, stmt, target, value)
	case "map_payload":
		err = s.checkNameStatePayload(e, writer, context, consumer, stmt, target)
	default:
		err = fmt.Errorf("proof.assignment.state.kind: неизвестная форма %q", kind)
	}
	if err != nil {
		return err
	}
	lines := map[string]bool{w.WriteAt: true, pair.ActualAt: true, a.Use.At: true}
	if a.State.GuardAt != "" {
		lines[a.State.GuardAt] = true
	}
	for _, call := range a.State.Calls {
		lines[call.At] = true
	}
	if a.State.ReadCallAt != "" {
		lines[a.State.ReadCallAt] = true
	}
	if a.State.Output != nil {
		lines[a.State.Output.At] = true
	}
	return checkNameWriteWordLinks(p.Words, nameWriteLines(e, lines))
}

func (s *nameStateSource) assignment(fn queryFunc, site NameAssignmentSite, expression string) (*ast.AssignStmt, error) {
	n, err := s.nameNodeAt(fn, site.At, func(node ast.Node) bool {
		stmt, ok := node.(*ast.AssignStmt)
		return ok && stmt.Tok == token.ASSIGN && len(stmt.Lhs) == 1 && len(stmt.Rhs) == 1 &&
			sameNameExpression(stmt.Lhs[0], site.Target) && sameNameExpression(stmt.Rhs[0], site.Value) &&
			(sameNameExpression(stmt.Lhs[0], expression) || sameNameAssignment(stmt, expression))
	})
	if err != nil || !s.reachable(fn, n) {
		return nil, fmt.Errorf("proof.assignment.state: требуется достижимое присваивание %s = %s", site.Target, site.Value)
	}
	assignment, ok := n.(*ast.AssignStmt)
	if !ok {
		return nil, fmt.Errorf("proof.assignment.state: ожидалось присваивание; получено %T", n)
	}
	return assignment, nil
}

func (s *nameStateSource) guarded(fn queryFunc, operation ast.Node, at string) bool {
	n, err := s.nameNodeAt(fn, at, func(n ast.Node) bool { _, ok := n.(*ast.IfStmt); return ok })
	if err != nil {
		return false
	}
	guard := n.(*ast.IfStmt)
	if _, known := s.boolean(guard.Cond); known {
		return false
	}
	if nameStateContains(guard.Body, operation) {
		return true
	}
	return guard.End() < operation.Pos() && nameStateSameBlock(fn.node.Body, guard, operation) &&
		s.stops(guard.Body, s.boolean) && !s.stops(guard.Else, s.boolean)
}

func nameStateContains(container, child ast.Node) bool {
	return container != nil && child != nil && container.Pos() <= child.Pos() && child.End() <= container.End()
}

func nameStateSameBlock(body *ast.BlockStmt, first ast.Stmt, second ast.Node) bool {
	for node := range ast.Preorder(body) {
		block, ok := node.(*ast.BlockStmt)
		if !ok {
			continue
		}
		i := slices.Index(block.List, first)
		if i >= 0 && slices.ContainsFunc(block.List[i+1:], func(stmt ast.Stmt) bool { return nameStateContains(stmt, second) }) {
			return true
		}
	}
	return false
}

func (s *nameStateSource) object(expr ast.Expr) types.Object {
	if expr == nil {
		return nil
	}
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok {
		return nil
	}
	if obj := s.Uses[id]; obj != nil {
		return obj
	}
	return s.Defs[id]
}

func (s *nameStateSource) selection(expr ast.Expr) *types.Selection {
	if sel, ok := ast.Unparen(expr).(*ast.SelectorExpr); ok {
		return s.Selections[sel]
	}
	return nil
}

func (s *nameStateSource) namesField(expr ast.Expr, name, at string) bool {
	sel := s.selection(expr)
	if sel == nil || sel.Kind() != types.FieldVal || len(sel.Index()) != 1 || sel.Obj().Name() != name {
		return false
	}
	file, line, base, err := evidenceLocation(at)
	pos := s.fset.Position(sel.Obj().Pos())
	prefix := ""
	if base {
		prefix = "base@"
	}
	return err == nil && pos.Filename == prefix+file && pos.Line == line
}

func (s *nameStateSource) calls(fn queryFunc, expr ast.Expr) bool {
	producer := s.Defs[fn.node.Name]
	if producer == nil {
		return false
	}
	if sel := s.selection(expr); sel != nil {
		return sel.Kind() == types.MethodVal && sel.Obj() == producer
	}
	return s.object(expr) == producer
}

func (s *nameStateSource) callSite(caller, callee queryFunc, at string) (*ast.CallExpr, error) {
	call, _, err := s.call(caller, at, func(expr ast.Expr) bool { return s.calls(callee, expr) })
	if err != nil {
		return nil, err
	}
	if !s.reachable(caller, call) {
		return nil, fmt.Errorf("%s: требуется достижимый синхронный вызов", at)
	}
	return call, nil
}

func (s *nameStateSource) expression(fn queryFunc, use NameCodeUse) (ast.Expr, error) {
	n, err := s.nameNodeAt(fn, use.At, func(n ast.Node) bool {
		x, ok := n.(ast.Expr)
		return ok && sameNameExpression(x, use.Expression) && !nameIsAssignmentTarget(fn, x)
	})
	if err != nil {
		return nil, err
	}
	expressionNode, ok := n.(ast.Expr)
	if !ok {
		return nil, fmt.Errorf("proof.assignment.state: ожидалось выражение; получено %T", n)
	}
	return expressionNode, nil
}

func (s *nameStateSource) parameter(fn queryFunc, slot int) types.Object {
	for _, field := range fn.node.Type.Params.List {
		for _, name := range field.Names {
			if slot == 0 {
				return s.Defs[name]
			}
			slot--
		}
	}
	return nil
}

func (s *nameStateSource) argument(fn queryFunc, call *ast.CallExpr, object types.Object) ast.Expr {
	if object == nil {
		return nil
	}
	if fn.node.Recv != nil && len(fn.node.Recv.List) == 1 && len(fn.node.Recv.List[0].Names) == 1 &&
		object == s.Defs[fn.node.Recv.List[0].Names[0]] {
		if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
			return sel.X
		}
	}
	for i, arg := range call.Args {
		if object == s.parameter(fn, i) {
			return arg
		}
	}
	return nil
}

func (s *nameStateSource) sameStorage(left, right ast.Expr) bool {
	if obj := s.object(left); obj != nil {
		return s.object(right) == obj
	}
	ls, lok := ast.Unparen(left).(*ast.SelectorExpr)
	rs, rok := ast.Unparen(right).(*ast.SelectorExpr)
	if !lok || !rok {
		return false
	}
	a, b := s.selection(ls), s.selection(rs)
	return a != nil && b != nil && a.Kind() == types.FieldVal && b.Kind() == types.FieldVal &&
		len(a.Index()) == 1 && len(b.Index()) == 1 && a.Obj() == b.Obj() && s.sameStorage(ls.X, rs.X)
}

func (s *nameStateSource) statePrefix(statements []ast.Stmt, target ast.Node, condition nameStateCondition) bool {
	for _, stmt := range statements {
		if nameStateContains(stmt, target) {
			return true
		}
		if s.stops(stmt, condition) {
			return false
		}
	}
	return false
}

func (s *nameStateSource) stops(stmt ast.Stmt, condition nameStateCondition) bool {
	switch x := stmt.(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return true
	case *ast.BlockStmt:
		return slices.ContainsFunc(x.List, func(child ast.Stmt) bool { return s.stops(child, condition) })
	case *ast.ForStmt:
		if yes, known := condition(x.Cond); x.Cond != nil && (!known || !yes) {
			return false
		}
		return !slices.ContainsFunc(slices.Collect(ast.Preorder(x.Body)), func(n ast.Node) bool {
			branch, ok := n.(*ast.BranchStmt)
			return ok && (branch.Tok == token.BREAK || branch.Tok == token.GOTO)
		})
	case *ast.IfStmt:
		if yes, known := condition(x.Cond); known {
			if yes {
				return s.stops(x.Body, condition)
			}
			return s.stops(x.Else, condition)
		}
		return x.Else != nil && s.stops(x.Body, condition) && s.stops(x.Else, condition)
	case *ast.ExprStmt:
		call, ok := x.X.(*ast.CallExpr)
		return ok && s.object(call.Fun) == types.Universe.Lookup("panic")
	}
	return false
}

func (s *nameStateSource) reachable(fn queryFunc, target ast.Node) bool {
	return s.reachableWhen(fn, target, s.boolean)
}

func (s *nameStateSource) reachableWhen(fn queryFunc, target ast.Node, condition nameStateCondition) bool {
	valid := false
	ast.PreorderStack(fn.node.Body, nil, func(n ast.Node, parents []ast.Node) bool {
		if n != target {
			return nameStateContains(n, target)
		}
		for _, parent := range parents {
			switch x := parent.(type) {
			case *ast.CaseClause:
				if n.Pos() > x.Colon && !s.statePrefix(x.Body, n, condition) {
					return false
				}
			case *ast.CommClause:
				if n.Pos() > x.Colon && !s.statePrefix(x.Body, n, condition) {
					return false
				}
			case *ast.BlockStmt:
				if !s.statePrefix(x.List, n, condition) {
					return false
				}
			case *ast.IfStmt:
				if yes, known := condition(x.Cond); known &&
					(nameStateContains(x.Body, n) && !yes || nameStateContains(x.Else, n) && yes) {
					return false
				}
			case *ast.FuncLit, *ast.GoStmt, *ast.DeferStmt:
				return false
			case *ast.BinaryExpr:
				if (x.Op == token.LAND || x.Op == token.LOR) && nameStateContains(x.Y, n) {
					return false
				}
			case *ast.ForStmt:
				if yes, known := condition(x.Cond); known && !yes {
					return false
				}
			}
		}
		valid = true
		return false
	})
	return valid
}
