package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"slices"
)

// Each hop is checked in the preceding function, starting at the audited symbol.
type NameWriteCall struct {
	At          string            `json:"at"`
	Declaration string            `json:"declaration"`
	ReceiverAt  string            `json:"receiver_at,omitempty"`
	Bindings    []NameCallBinding `json:"bindings"`
}
type NameCallBinding struct {
	Parameter string `json:"parameter"`
	Argument  string `json:"argument"`
}

type nameWriteCallPosition int

const (
	nameWriteCallAnywhere nameWriteCallPosition = iota
	nameWriteCallReachable
	nameWriteCallFirst
)

func (g *queryGoSource) nameWriteFunction(fn queryFunc, calls []NameWriteCall) (queryFunc, error) {
	return g.nameFollowWriteCalls(fn, calls, nameWriteCallAnywhere)
}

func (g *queryGoSource) nameFollowWriteCalls(fn queryFunc, calls []NameWriteCall, position nameWriteCallPosition) (queryFunc, error) {
	for i, hop := range calls {
		next, err := g.declaration(hop.Declaration)
		if err != nil {
			return fn, fmt.Errorf("write_evidence.calls[%d]: %w", i, err)
		}
		if next.base != fn.base {
			return fn, fmt.Errorf("write_evidence.calls[%d]: другая ревизия", i)
		}
		call, _, err := g.call(fn, hop.At, func(x ast.Expr) bool { return calledName(x) == next.node.Name.Name })
		if err != nil {
			return fn, fmt.Errorf("write_evidence.calls[%d]: %w", i, err)
		}
		if position == nameWriteCallReachable && !g.nameOperationReachable(fn, call) {
			return fn, fmt.Errorf("write_evidence.calls[%d]: нужен достижимый вызов", i)
		}
		if position == nameWriteCallFirst {
			direct := false
			switch stmt := fn.node.Body.List[0].(type) {
			case *ast.AssignStmt:
				direct = stmt.Tok == token.DEFINE && len(stmt.Lhs) == 1 && nameIdentifier(stmt.Lhs[0]) != "" &&
					len(stmt.Rhs) == 1 && ast.Unparen(stmt.Rhs[0]) == call
			case *ast.ExprStmt:
				direct = ast.Unparen(stmt.X) == call
			}
			uncheckedArgument := slices.ContainsFunc(call.Args, func(arg ast.Expr) bool {
				_, literal := ast.Unparen(arg).(*ast.BasicLit)
				return !literal && nameFileParameter(fn, arg) == nil
			})
			if !direct || uncheckedArgument || fn.file != next.file || !g.nameLocalFileCall(fn, next, call) {
				return fn, fmt.Errorf("write_evidence.calls[%d]: нужен достижимый вызов объявленной фикстуры первым оператором", i)
			}
		}
		if err := g.receiver(fn, next, call, hop.ReceiverAt); err != nil {
			return fn, err
		}
		var parameters []string
		for _, field := range next.node.Type.Params.List {
			for _, p := range field.Names {
				parameters = append(parameters, p.Name)
			}
		}
		variadic := false
		if len(next.node.Type.Params.List) > 0 {
			_, variadic = next.node.Type.Params.List[len(next.node.Type.Params.List)-1].Type.(*ast.Ellipsis)
		}
		if (!variadic && len(parameters) != len(call.Args)) || (variadic && len(call.Args) < len(parameters)-1) || len(hop.Bindings) != len(call.Args) {
			return fn, fmt.Errorf("write_evidence.calls[%d]: укажите соответствие всех аргументов параметрам вызова", i)
		}
		for j, b := range hop.Bindings {
			parameter := parameters[min(j, len(parameters)-1)]
			if b.Parameter != parameter || !sameNameExpression(call.Args[j], b.Argument) {
				return fn, fmt.Errorf("write_evidence.calls[%d].bindings[%d]: параметр %s получает %s", i, j, parameter, nameExpression(call.Args[j]))
			}
		}
		fn = next
	}
	return fn, nil
}

func (g *queryGoSource) checkNameUseExpression(fn queryFunc, call *ast.CallExpr, parents []ast.Node, value string, slot int, use NameCodeUse) error {
	file, line, base, err := evidenceLocation(use.At)
	if err != nil || file != fn.file || base != fn.base {
		return fmt.Errorf("use_expression: укажите использование в вызывающей функции той же ревизии")
	}
	if g.nameInUnreachableBranch(fn, parents, call) {
		return fmt.Errorf("use_expression: вызов находится в недостижимой ветке")
	}
	matches := 0
	ast.PreorderStack(fn.node.Body, nil, func(n ast.Node, stack []ast.Node) bool {
		if _, closure := n.(*ast.FuncLit); closure {
			return false
		}
		x, ok := n.(ast.Expr)
		if !ok || g.fset.Position(x.Pos()).Line != line || !sameNameExpression(x, use.Expression) ||
			nameIsAssignmentTarget(fn, x) || g.nameInUnreachableBranch(fn, stack, x) {
			return true
		}
		var block ast.Node
		for _, parent := range stack {
			switch parent.(type) {
			case *ast.BlockStmt, *ast.CaseClause:
				block = parent
			}
		}
		if value == "" {
			directUse := x == call && slices.ContainsFunc(stack, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.ReturnStmt:
					return slices.Contains(n.Results, ast.Expr(call))
				case *ast.IfStmt:
					return n.Cond == call
				case *ast.ForStmt:
					return n.Cond == call
				case *ast.SwitchStmt:
					return n.Tag == call
				}
				return false
			})
			if (directUse || x != call && slices.Contains(slices.Collect(ast.Preorder(x)), ast.Node(call))) && slot == 0 {
				matches++
			}
			return true
		}
		if nameIntersects(x, map[string]bool{value: true}) && g.nameBoundResultReachesUse(fn, call, parents, nameEnclosingStatement(stack, x), block, value, slot) {
			matches++
		}
		return true
	})
	if matches != 1 {
		return fmt.Errorf("use_expression: %s должен однозначно использовать результат %q в выражении %q без переприсваивания", use.At, value, use.Expression)
	}
	return nil
}

func (g *queryGoSource) nameInUnreachableBranch(fn queryFunc, stack []ast.Node, node ast.Node) bool {
	for _, parent := range stack {
		branch, ok := parent.(*ast.IfStmt)
		if !ok {
			continue
		}
		inThen := branch.Body.Pos() <= node.Pos() && node.End() <= branch.Body.End()
		inElse := branch.Else != nil && branch.Else.Pos() <= node.Pos() && node.End() <= branch.Else.End()
		if !inThen && !inElse {
			continue
		}
		if condition, known := g.nameConstantCondition(fn, branch.Cond); known && condition != inThen {
			return true
		}
	}
	return false
}

func (g *queryGoSource) nameConstantCondition(fn queryFunc, expr ast.Expr) (bool, bool) {
	for n := range ast.Preorder(expr) {
		if id, ok := n.(*ast.Ident); ok && (id.Obj != nil || !g.nameUniverseIdentifier(fn, id.Name)) {
			return false, false
		}
	}
	value, err := types.Eval(token.NewFileSet(), nil, token.NoPos, nameExpression(expr))
	if err != nil || value.Value == nil || value.Value.Kind() != constant.Bool {
		return false, false
	}
	return constant.BoolVal(value.Value), true
}

// Eval has no package scope. Check the source snapshot before resolving a name
// as a predeclared object. Any same-package declaration may shadow it.
func (g *queryGoSource) nameUniverseIdentifier(fn queryFunc, name string) bool {
	if types.Universe.Lookup(name) == nil {
		return false
	}
	current, err := g.parseFile(fn.file, fn.base)
	if err != nil {
		return false
	}
	names := g.source.names
	dir := path.Dir(fn.file)
	if fn.base {
		args := []string{"ls-tree", "-z", "--name-only", g.source.base}
		if dir != "." {
			args = append(args, "--", ":(literal)"+dir+"/")
		}
		paths, err := gitRaw(g.source.root, args...)
		if err != nil {
			return false
		}
		names = pathSet(paths)
	}
	for file := range names {
		if path.Dir(file) != dir || path.Ext(file) != ".go" {
			continue
		}
		tree, err := g.parseFile(file, fn.base)
		if err != nil {
			return false
		}
		if tree.Name.Name == current.Name.Name && tree.Scope.Lookup(name) != nil {
			return false
		}
	}
	return true
}

func (g *queryGoSource) namePackageBitFlags(fn queryFunc, expr ast.Expr, pkg string, required, optional []string) bool {
	found := make(map[string]bool)
	var collect func(ast.Expr) bool
	collect = func(expr ast.Expr) bool {
		expr = ast.Unparen(expr)
		if pair, ok := expr.(*ast.BinaryExpr); ok && pair.Op == token.OR {
			return collect(pair.X) && collect(pair.Y)
		}
		name := calledName(expr)
		if found[name] || (!slices.Contains(required, name) && !slices.Contains(optional, name)) ||
			!g.namePackageSelector(fn, expr, pkg, name) {
			return false
		}
		found[name] = true
		return true
	}
	return collect(expr) && !slices.ContainsFunc(required, func(name string) bool { return !found[name] })
}

func nameInsideFunctionLiteral(parents []ast.Node) bool {
	return slices.ContainsFunc(parents, func(parent ast.Node) bool {
		_, closure := parent.(*ast.FuncLit)
		return closure
	})
}

func (g *queryGoSource) nameOperationReachable(fn queryFunc, target ast.Node) bool {
	reaches := false
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, parents []ast.Node) bool {
		if node.Pos() > target.Pos() || node.End() < target.End() {
			return false
		}
		if node != target {
			return true
		}
		for _, parent := range parents {
			switch n := parent.(type) {
			case *ast.BlockStmt:
				if !g.nameNestedFieldPrefix(fn, n, target) {
					return false
				}
			case *ast.IfStmt:
				inThen := n.Body.Pos() <= target.Pos() && target.End() <= n.Body.End()
				inElse := n.Else != nil && n.Else.Pos() <= target.Pos() && target.End() <= n.Else.End()
				if b, known := g.nameNestedFieldCondition(fn, n.Cond); known && (inThen || inElse) && b != inThen {
					return false
				}
			case *ast.ForStmt:
				if n.Init != nil || n.Cond != nil || n.Post != nil {
					return false
				}
			case *ast.SwitchStmt:
				if !nameInputStringCase(fn, n, target) {
					return false
				}
			case *ast.CaseClause:
				if !g.nameNestedFieldPrefix(fn, &ast.BlockStmt{List: n.Body}, target) {
					return false
				}
			case *ast.AssignStmt, *ast.ExprStmt, *ast.ReturnStmt:
			default:
				return false
			}
		}
		reaches = true
		return false
	})
	return reaches
}

func nameInputStringCase(fn queryFunc, branch *ast.SwitchStmt, target ast.Node) bool {
	selector, ok := branch.Tag.(*ast.SelectorExpr)
	if !ok || branch.Init != nil {
		return false
	}
	input, ok := selector.X.(*ast.Ident)
	if !ok || input.Obj == nil || !slices.ContainsFunc(fn.node.Type.Params.List, func(field *ast.Field) bool {
		return slices.ContainsFunc(field.Names, func(name *ast.Ident) bool { return name.Obj == input.Obj })
	}) {
		return false
	}
	for node := range ast.Preorder(fn.node.Body) {
		if id, ok := node.(*ast.Ident); ok && id.Obj == input.Obj && id.Pos() < branch.Pos() {
			return false
		}
	}
	var matching *ast.CaseClause
	values := map[string]bool{}
	for _, item := range branch.Body.List {
		clause, ok := item.(*ast.CaseClause)
		if !ok {
			return false
		}
		for _, condition := range clause.List {
			value := nameSettingKey(condition)
			if value == "" || values[value] {
				return false
			}
			values[value] = true
		}
		if clause.Pos() <= target.Pos() && target.End() <= clause.End() {
			matching = clause
		}
	}
	return matching != nil && len(matching.List) == 1
}

func nameValueUnchangedWithin(block ast.Node, from, to ast.Node, value string) bool {
	if from.End() >= to.Pos() || to.End() > block.End() {
		return false
	}
	valid := true
	ast.Inspect(block, func(n ast.Node) bool {
		if n == nil || !valid {
			return false
		}
		if _, closure := n.(*ast.FuncLit); closure {
			if n.Pos() <= to.Pos() && to.End() <= n.End() {
				valid = false
			}
			return false
		}
		if n.Pos() <= from.End() || n.Pos() >= to.Pos() {
			return true
		}
		switch x := n.(type) {
		case *ast.AssignStmt:
			if slices.ContainsFunc(x.Lhs, func(v ast.Expr) bool { return nameIdentifier(ast.Unparen(v)) == value }) {
				valid = false
			}
		case *ast.ValueSpec:
			if slices.ContainsFunc(x.Names, func(v *ast.Ident) bool { return v.Name == value }) {
				valid = false
			}
		case *ast.RangeStmt:
			if nameIdentifier(ast.Unparen(x.Key)) == value || nameIdentifier(ast.Unparen(x.Value)) == value {
				valid = false
			}
		case *ast.IncDecStmt:
			if nameIdentifier(ast.Unparen(x.X)) == value {
				valid = false
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND && nameIdentifier(ast.Unparen(x.X)) == value {
				valid = false
			}
		}
		return valid
	})
	return valid
}

// A function literal is a caller only at its own func token, never at a call site.
func (g *queryGoSource) nameCaller(ref string) (queryFunc, error) {
	fn, err := g.declaration(ref)
	if err == nil {
		return fn, nil
	}
	file, line, base, locErr := evidenceLocation(ref)
	if locErr != nil {
		return fn, err
	}
	tree, parseErr := g.parseFile(file, base)
	if parseErr != nil {
		return fn, parseErr
	}
	var found *ast.FuncLit
	for n := range ast.Preorder(tree) {
		if lit, ok := n.(*ast.FuncLit); ok && g.fset.Position(lit.Pos()).Line == line {
			if found != nil {
				return fn, err
			}
			found = lit
		}
	}
	if found == nil {
		return fn, err
	}
	return queryFunc{file: file, base: base, node: &ast.FuncDecl{Name: ast.NewIdent("anonymous"), Type: found.Type, Body: found.Body}}, nil
}

func nameWriteLines(e Evidence, lines map[string]bool) map[string]bool {
	for _, hop := range e.WriteEvidence.Calls {
		lines[hop.At] = true
	}
	return lines
}

func nameEnclosingStatement(stack []ast.Node, expr ast.Expr) ast.Node {
	for i := len(stack) - 1; i >= 0; i-- {
		if s, ok := stack[i].(ast.Stmt); ok {
			return s
		}
	}
	return expr
}
