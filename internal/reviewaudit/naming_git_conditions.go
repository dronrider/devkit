package reviewaudit

import (
	"go/ast"
	"go/constant"
	"go/token"
	"slices"
)

type nameGitCondition struct {
	object *ast.Object
	value  constant.Value
	equal  bool
}

// A nil slice marks an impossible path. A possible path can start with no facts.
type nameGitConditions []nameGitCondition

// Only the required side of && or || implies facts about both operands.
func (p nameGitPath) branchConditions(facts nameGitConditions, expr ast.Expr, want bool, call ast.Node) nameGitConditions {
	if v := p.value(expr); v != nil && v.Kind() == constant.Bool {
		if constant.BoolVal(v) != want {
			return nil
		}
		return facts
	}
	switch n := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return p.withCondition(facts, n, constant.MakeBool(true), want, call)
	case *ast.UnaryExpr:
		if n.Op == token.NOT {
			return p.branchConditions(facts, n.X, !want, call)
		}
	case *ast.BinaryExpr:
		switch n.Op {
		case token.LAND, token.LOR:
			if want == (n.Op == token.LAND) {
				preceding := p.branchConditions(facts, n.X, want, call)
				if preceding == nil {
					return nil
				}
				return p.branchConditions(preceding, n.Y, want, call)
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
	return facts
}

func (p nameGitPath) withCondition(facts nameGitConditions, id *ast.Ident, value constant.Value, equal bool, call ast.Node) nameGitConditions {
	if value == nil || p.stableLocal(id, call) == nil {
		return facts
	}
	switch value.Kind() {
	case constant.Bool:
		if !equal {
			value, equal = constant.MakeBool(!constant.BoolVal(value)), true
		}
	case constant.Int, constant.String:
	default:
		return facts
	}
	for _, prior := range facts {
		if prior.object != id.Obj || prior.value.Kind() != value.Kind() {
			continue
		}
		same := constant.Compare(prior.value, token.EQL, value)
		if same && prior.equal != equal || !same && prior.equal && equal {
			return nil
		}
	}
	return append(slices.Clone(facts), nameGitCondition{object: id.Obj, value: value, equal: equal})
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
