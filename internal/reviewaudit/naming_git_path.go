package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
)

type nameGitPath struct {
	g        *queryGoSource
	fn       queryFunc
	packages map[queryFunc]*nameStateSource
	bindings map[*ast.Object]constant.Value
}

func (p nameGitPath) source() *nameStateSource {
	key := queryFunc{file: p.fn.file, base: p.fn.base}
	s := p.packages[key]
	if s == nil {
		s, _ = p.g.nameStateSource(p.fn)
		if s != nil {
			for file := range s.files {
				p.packages[file] = s
			}
		}
	}
	return s
}

func (p nameGitPath) follow(hop NameWriteCall) (nameGitPath, error) {
	next, err := p.g.declaration(hop.Declaration)
	if err != nil {
		return p, err
	}
	call, parents, err := p.g.call(p.fn, hop.At, func(x ast.Expr) bool {
		return calledName(x) == next.node.Name.Name
	})
	if err != nil || p.fn.base != next.base || hop.ReceiverAt != "" || !p.resolves(call, next) {
		return p, fmt.Errorf("укажите достижимый вызов объявленной функции")
	}
	if err := p.checkCallPath(call, parents); err != nil {
		return p, err
	}
	params := paramNames(next.node.Type.Params)
	if len(params) != len(call.Args) || len(hop.Bindings) != len(call.Args) || call.Ellipsis.IsValid() {
		return p, fmt.Errorf("bindings: укажите все аргументы вызова")
	}
	for j, binding := range hop.Bindings {
		if binding.Parameter != params[j] || !sameNameExpression(call.Args[j], binding.Argument) {
			return p, fmt.Errorf("bindings[%d]: параметр %s получает %s", j, params[j], nameExpression(call.Args[j]))
		}
	}
	return p.bind(next, call), nil
}

func (p nameGitPath) resolves(call *ast.CallExpr, next queryFunc) bool {
	if p.g.nameLocalFileCall(p.fn, next, call) {
		return true
	}
	// Resolve methods by object identity. A matching name on a receiver of
	// another type cannot connect the audited symbol to this operation.
	s := p.source()
	return call != nil && s != nil && s.localFunction(call.Fun).node == next.node
}

func (p nameGitPath) bind(next queryFunc, call *ast.CallExpr) nameGitPath {
	out := nameGitPath{g: p.g, fn: next, packages: p.packages, bindings: map[*ast.Object]constant.Value{}}
	for slot, arg := range call.Args {
		param := nameHTTPParameter(next, slot)
		if param == nil || param.Obj == nil {
			continue
		}
		if v := p.value(arg); v != nil {
			out.bindings[param.Obj] = v
		}
	}
	return out
}

func (p nameGitPath) value(expr ast.Expr) constant.Value {
	if expr == nil {
		return nil
	}
	if source := p.source(); source != nil {
		v := source.Types[expr].Value
		if v != nil && v.Kind() != constant.Unknown {
			return v
		}
	}
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		if decl := p.stableLocal(e, e); decl != nil {
			if v := p.bindings[e.Obj]; v != nil {
				return v
			}
			return p.localValue(e, decl)
		}
	case *ast.SelectorExpr:
		if init := p.fieldInitializer(e); init != nil {
			return p.value(init)
		}
	case *ast.UnaryExpr:
		if left := p.value(e.X); e.Op == token.NOT && left != nil && left.Kind() == constant.Bool {
			return constant.MakeBool(!constant.BoolVal(left))
		}
	case *ast.BinaryExpr:
		left, right := p.value(e.X), p.value(e.Y)
		switch e.Op {
		case token.ADD:
			if left != nil && left.Kind() == constant.String && right != nil && right.Kind() == constant.String {
				return constant.BinaryOp(left, token.ADD, right)
			}
		case token.LAND:
			if nameGitBool(left, false) || nameGitBool(right, false) {
				return constant.MakeBool(false)
			}
			if nameGitBool(left, true) && nameGitBool(right, true) {
				return constant.MakeBool(true)
			}
		case token.LOR:
			if nameGitBool(left, true) || nameGitBool(right, true) {
				return constant.MakeBool(true)
			}
			if nameGitBool(left, false) && nameGitBool(right, false) {
				return constant.MakeBool(false)
			}
		case token.EQL, token.NEQ:
			if left != nil && right != nil && left.Kind() == right.Kind() {
				return constant.MakeBool(constant.Compare(left, e.Op, right))
			}
		}
	}
	return nil
}

// Restrict symbolic assumptions to local variables that cannot be reassigned
// or escape by address before the selected call.
func (p nameGitPath) stableLocal(id *ast.Ident, until ast.Node) ast.Node {
	if id.Obj == nil || id.Obj.Kind != ast.Var {
		return nil
	}
	decl, ok := id.Obj.Decl.(ast.Node)
	if !ok || decl.End() >= until.Pos() ||
		!nameStateContains(p.fn.node.Body, decl) && !nameStateContains(p.fn.node.Type.Params, decl) ||
		!namePointerResultStable(p.fn.node.Body, decl, until, id.Obj) {
		return nil
	}
	return decl
}

func (p nameGitPath) localValue(id *ast.Ident, decl ast.Node) constant.Value {
	if init := nameGitLocalInitializer(id, decl); init != nil {
		return p.value(init)
	}
	spec, ok := decl.(*ast.ValueSpec)
	source := p.source()
	if !ok || len(spec.Values) != 0 || source == nil || source.TypeOf(id) == nil {
		return nil
	}
	if b, ok := source.TypeOf(id).Underlying().(*types.Basic); ok {
		switch b.Kind() {
		case types.Bool:
			return constant.MakeBool(false)
		case types.String:
			return constant.MakeString("")
		}
	}
	return nil
}

func nameGitLocalInitializer(id *ast.Ident, decl ast.Node) ast.Expr {
	switch n := decl.(type) {
	case *ast.AssignStmt:
		if n.Tok == token.DEFINE && len(n.Lhs) == len(n.Rhs) {
			for i, lhs := range n.Lhs {
				if nameUsesObject(lhs, id.Obj) {
					return n.Rhs[i]
				}
			}
		}
	case *ast.ValueSpec:
		if len(n.Names) == len(n.Values) {
			for i, name := range n.Names {
				if name.Obj == id.Obj {
					return n.Values[i]
				}
			}
		}
	}
	return nil
}

func nameGitBool(v constant.Value, want bool) bool {
	return v != nil && v.Kind() == constant.Bool && constant.BoolVal(v) == want
}

func (p nameGitPath) checkCallPath(call *ast.CallExpr, parents []ast.Node) error {
	branches := 0
	var condition ast.Expr
	for _, parent := range parents {
		switch stmt := parent.(type) {
		case *ast.IfStmt:
			if nameStateContains(stmt.Body, call) || nameStateContains(stmt.Else, call) {
				branches++
				condition = stmt.Cond
			}
		case *ast.CaseClause:
			branches++
		}
	}
	if branches > 1 {
		return fmt.Errorf("достижимость вызова через вложенные ветви if или switch не проверяется")
	}
	if condition != nil && !p.guardSupported(condition) {
		return fmt.Errorf("достижимость вызова: условие должно опираться на исходные скалярные значения")
	}
	if !p.reachable(call, parents) {
		return fmt.Errorf("укажите достижимый прямой вызов")
	}
	return nil
}

func (p nameGitPath) reachable(call *ast.CallExpr, parents []ast.Node) bool {
	node, _ := nameStateParent(parents)
	switch stmt := node.(type) {
	case *ast.AssignStmt:
		if len(stmt.Rhs) != 1 || ast.Unparen(stmt.Rhs[0]) != call {
			return false
		}
	case *ast.ReturnStmt:
		if !slices.ContainsFunc(stmt.Results, func(x ast.Expr) bool { return ast.Unparen(x) == call }) {
			return false
		}
	case *ast.ExprStmt:
		if ast.Unparen(stmt.X) != call {
			return false
		}
	default:
		return false
	}
	for n := range ast.Preorder(p.fn.node.Body) {
		if branch, ok := n.(*ast.BranchStmt); ok && (branch.Tok == token.GOTO || branch.Tok == token.FALLTHROUGH) {
			return false
		}
	}
	facts := make(nameGitConditions)
	for i, parent := range parents {
		switch n := parent.(type) {
		case *ast.BlockStmt:
			if i > 0 {
				if sw, ok := parents[i-1].(*ast.SwitchStmt); ok && sw.Body == n {
					continue
				}
			}
			if !p.prefix(n.List, call, facts) {
				return false
			}
		case *ast.IfStmt:
			inThen, inElse := nameStateContains(n.Body, call), nameStateContains(n.Else, call)
			if (inThen || inElse) && !p.possible(facts, n.Cond, inThen, call) {
				return false
			}
		case *ast.SwitchStmt:
			if !p.switchArm(n, call) {
				return false
			}
		case *ast.CaseClause:
			if !p.prefix(n.Body, call, facts) {
				return false
			}
		case *ast.AssignStmt, *ast.ReturnStmt, *ast.ExprStmt, *ast.ParenExpr:
		default:
			return false
		}
	}
	return true
}

func (p nameGitPath) excludedByIf(branch *ast.IfStmt, node ast.Node) bool {
	value := p.value(branch.Cond)
	return nameStateContains(branch.Body, node) && nameGitBool(value, false) ||
		nameStateContains(branch.Else, node) && nameGitBool(value, true)
}

func (p nameGitPath) switchArm(sw *ast.SwitchStmt, call ast.Node) bool {
	if sw.Tag != nil && !p.guardSupported(sw.Tag) {
		return false
	}
	tag := p.value(sw.Tag)
	if sw.Tag == nil {
		tag = constant.MakeBool(true)
	}
	var fallback bool
	for _, arm := range sw.Body.List {
		clause := arm.(*ast.CaseClause)
		inside := nameStateContains(clause, call)
		if len(clause.List) == 0 {
			fallback = inside
			continue
		}
		var possible, definite bool
		for _, expr := range clause.List {
			v := p.value(expr)
			if v == nil {
				return false
			}
			if tag == nil {
				possible = true
			} else if v.Kind() == tag.Kind() && constant.Compare(v, token.EQL, tag) {
				possible, definite = true, true
			}
		}
		if inside {
			return possible
		}
		if definite {
			return false
		}
	}
	return fallback
}

func (p nameGitPath) prefix(stmts []ast.Stmt, call ast.Node, facts nameGitConditions) bool {
	for _, stmt := range stmts {
		if nameStateContains(stmt, call) {
			return true
		}
		if p.stops(stmt) {
			return false
		}
		if branch, ok := stmt.(*ast.IfStmt); ok {
			if p.stops(branch.Body) && !p.possible(facts, branch.Cond, false, call) ||
				p.stops(branch.Else) && !p.possible(facts, branch.Cond, true, call) {
				return false
			}
		}
	}
	return false
}

func (p nameGitPath) stops(stmt ast.Stmt) bool {
	switch n := stmt.(type) {
	case *ast.BlockStmt:
		return slices.ContainsFunc(n.List, p.stops)
	case *ast.IfStmt:
		v := p.value(n.Cond)
		if nameGitBool(v, true) {
			return p.stops(n.Body)
		}
		if nameGitBool(v, false) {
			return p.stops(n.Else)
		}
		return n.Else != nil && p.stops(n.Body) && p.stops(n.Else)
	case *ast.ExprStmt:
		if call, ok := ast.Unparen(n.X).(*ast.CallExpr); ok && p.g.namePackageSelector(p.fn, call.Fun, "os", "Exit") {
			return true
		}
	}
	return p.g.nameNestedFieldExit(p.fn, stmt)
}

func (p nameGitPath) excluded(call *ast.CallExpr, parents []ast.Node) bool {
	return slices.ContainsFunc(parents, func(parent ast.Node) bool {
		branch, ok := parent.(*ast.IfStmt)
		return ok && p.excludedByIf(branch, call)
	})
}

func (p nameGitPath) pushCommand(call *ast.CallExpr) bool {
	method := calledName(call.Fun)
	if method != "Run" && method != "RunRaw" {
		return false
	}
	args := p.g.nameGitArgs(p.fn, call, method)
	if len(args) == 0 {
		return false
	}
	command, known := p.stringValue(args[0])
	if !known || command != "push" {
		return false
	}
	for _, arg := range args[1:] {
		switch nameSettingKey(arg) {
		case "--":
			return true
		case "-n", "--dry-run":
			return false
		}
	}
	return true
}
