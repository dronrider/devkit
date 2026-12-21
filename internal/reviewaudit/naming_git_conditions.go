package reviewaudit

import (
	"go/ast"
	"go/constant"
	"go/token"
)

type nameGitCondition struct {
	value constant.Value
	equal bool
}

type nameGitConditions map[*ast.Object][]nameGitCondition

// Keep scalar facts implied by the path to the call. An unknown condition
// stays possible. Only the required side of && or || implies both operands.
func (p nameGitPath) possible(facts nameGitConditions, expr ast.Expr, want bool, call ast.Node) bool {
	if v := p.value(expr); v != nil && v.Kind() == constant.Bool {
		return constant.BoolVal(v) == want
	}
	switch n := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return p.withCondition(facts, n, constant.MakeBool(true), want, call)
	case *ast.UnaryExpr:
		if n.Op == token.NOT {
			return p.possible(facts, n.X, !want, call)
		}
	case *ast.BinaryExpr:
		switch n.Op {
		case token.LAND, token.LOR:
			if want == (n.Op == token.LAND) {
				return p.possible(facts, n.X, want, call) && p.possible(facts, n.Y, want, call)
			}
		case token.EQL, token.NEQ:
			equal := want == (n.Op == token.EQL)
			if id, ok := ast.Unparen(n.X).(*ast.Ident); ok {
				if v := p.value(n.Y); v != nil {
					return p.withCondition(facts, id, v, equal, call)
				}
			}
			if id, ok := ast.Unparen(n.Y).(*ast.Ident); ok {
				return p.withCondition(facts, id, p.value(n.X), equal, call)
			}
		}
	}
	return true
}

func (p nameGitPath) withCondition(facts nameGitConditions, id *ast.Ident, value constant.Value, equal bool, call ast.Node) bool {
	if value == nil || p.stableLocal(id, call) == nil {
		return true
	}
	switch value.Kind() {
	case constant.Bool:
		if !equal {
			value, equal = constant.MakeBool(!constant.BoolVal(value)), true
		}
	case constant.Int, constant.String:
	default:
		return true
	}
	for _, prior := range facts[id.Obj] {
		if prior.value.Kind() != value.Kind() {
			continue
		}
		same := constant.Compare(prior.value, token.EQL, value)
		if same && prior.equal != equal || !same && prior.equal && equal {
			return false
		}
	}
	facts[id.Obj] = append(facts[id.Obj], nameGitCondition{value: value, equal: equal})
	return true
}

func (p nameGitPath) guardSupported(expr ast.Expr) bool {
	switch n := ast.Unparen(expr).(type) {
	case *ast.Ident:
		if n.Obj == nil || p.value(n) != nil {
			return true
		}
		decl, _ := n.Obj.Decl.(ast.Node)
		init := nameGitLocalInitializer(n, decl)
		_, computed := ast.Unparen(init).(*ast.CallExpr)
		return init == nil || computed
	case *ast.BasicLit:
		return true
	case *ast.SelectorExpr:
		return p.guardSupported(n.X)
	case *ast.IndexExpr:
		return p.guardSupported(n.X) && p.guardSupported(n.Index)
	case *ast.UnaryExpr:
		return n.Op == token.NOT && p.guardSupported(n.X)
	case *ast.BinaryExpr:
		switch n.Op {
		case token.EQL, token.NEQ, token.LAND, token.LOR:
			return p.guardSupported(n.X) && p.guardSupported(n.Y)
		}
	}
	return false
}
