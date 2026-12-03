package reviewaudit

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type nameStateCondition func(ast.Expr) (bool, bool)

func (s *nameStateSource) boolean(expr ast.Expr) (bool, bool) {
	return s.evalCondition(expr, nil)
}

func (s *nameStateSource) evalCondition(expr ast.Expr, atom nameStateCondition) (bool, bool) {
	expr = ast.Unparen(expr)
	if value := s.Types[expr].Value; value != nil && value.Kind() == constant.Bool {
		return constant.BoolVal(value), true
	}
	if atom != nil {
		if value, known := atom(expr); known {
			return value, true
		}
	}
	switch x := expr.(type) {
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			value, known := s.evalCondition(x.X, atom)
			return !value, known
		}
	case *ast.BinaryExpr:
		switch x.Op {
		case token.LAND, token.LOR:
			left, hasLeft := s.evalCondition(x.X, atom)
			right, hasRight := s.evalCondition(x.Y, atom)
			if x.Op == token.LAND && (hasLeft && !left || hasRight && !right) {
				return false, true
			}
			if x.Op == token.LOR && (hasLeft && left || hasRight && right) {
				return true, true
			}
			return x.Op == token.LAND, hasLeft && hasRight
		case token.EQL, token.NEQ:
			if s.reflexiveScalar(x.X) && s.sameStorage(x.X, x.Y) {
				return x.Op == token.EQL, true
			}
			left, hasLeft := s.evalCondition(x.X, atom)
			right, hasRight := s.evalCondition(x.Y, atom)
			if hasLeft && hasRight {
				return (left == right) == (x.Op == token.EQL), true
			}
		}
	}
	return false, false
}

func (s *nameStateSource) reflexiveScalar(expr ast.Expr) bool {
	t := s.TypeOf(expr)
	if t == nil {
		return false
	}
	switch t := t.Underlying().(type) {
	case *types.Basic:
		return t.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0
	case *types.Pointer, *types.Chan:
		return true
	default:
		return false
	}
}

func (s *nameStateSource) callCondition(callee queryFunc, call *ast.CallExpr) nameStateCondition {
	bindings := make(map[types.Object]bool)
	for i, value := range call.Args {
		param := s.parameter(callee, i)
		if constant, known := s.boolean(value); known && param != nil {
			for node := range ast.Preorder(callee.node.Body) {
				id, ok := node.(*ast.Ident)
				if ok && s.object(id) == param &&
					s.stable(callee.node.Body, callee.node.Body.Pos(), callee.node.Body.End(), id) {
					bindings[param] = constant
					break
				}
			}
		}
	}
	evaluateCall := func(expr ast.Expr) (bool, bool) {
		return s.evalCondition(expr, func(x ast.Expr) (bool, bool) {
			value, known := bindings[s.object(x)]
			return value, known
		})
	}
	return evaluateCall
}

func (s *nameStateSource) nilCondition(object types.Object, nilValue bool) nameStateCondition {
	evaluateNil := func(expr ast.Expr) (bool, bool) {
		return s.evalCondition(expr, func(x ast.Expr) (bool, bool) {
			comparison, ok := x.(*ast.BinaryExpr)
			if !ok || comparison.Op != token.EQL && comparison.Op != token.NEQ {
				return false, false
			}
			left, right := s.object(comparison.X), s.object(comparison.Y)
			builtinNil := types.Universe.Lookup("nil")
			if left == object && right == builtinNil || left == builtinNil && right == object {
				return nilValue == (comparison.Op == token.EQL), true
			}
			return false, false
		})
	}
	return evaluateNil
}
