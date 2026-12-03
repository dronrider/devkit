package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

func (g *queryGoSource) checkNameBooleanForward(producer queryFunc, sourceReturn *ast.ReturnStmt, intermediate queryFunc, call *ast.CallExpr, result *ResultEvidence, hop NameResultHop) error {
	if hop.Value != "" {
		return fmt.Errorf("булев результат: передача через return требует прямых вызовов без value")
	}
	forwardedReturn, _, err := g.nameForwardReturn(intermediate, hop.ReturnAt)
	if err != nil {
		return err
	}
	consumer, next, parents, err := g.nameResultCall(intermediate, hop.Caller, hop.CallAt, hop.ReceiverAt)
	if err != nil {
		return err
	}
	resolved, err := g.nameStateSource(consumer)
	if err != nil {
		return err
	}
	if !resolved.calls(producer, call.Fun) || !resolved.calls(intermediate, next.Fun) ||
		!resolved.returnsBuiltinBoolean(producer) || !resolved.returnsBuiltinBoolean(intermediate) {
		return fmt.Errorf("булев результат: оба вызова должны вести к указанным объявлениям, возвращающим bool")
	}
	parameters := resolved.callCondition(intermediate, next)
	if len(forwardedReturn.Results) != 1 || !booleanCallAffects(forwardedReturn.Results[0], call, parameters) ||
		!resolved.booleanSiteReachable(producer, sourceReturn, resolved.callCondition(producer, call)) ||
		!resolved.booleanSiteReachable(intermediate, forwardedReturn, parameters) {
		return fmt.Errorf("булев результат: %s должен достижимо передавать результат вызова в возвращаемом предикате", hop.ReturnAt)
	}
	condition := booleanResultCondition(g, consumer, parents, result.ConsumerAt, result.Flow.UseExpression)
	if result.Consumer != consumer.node.Name.Name || !booleanCallAffects(condition, next, resolved.boolean) ||
		!resolved.booleanSiteReachable(consumer, condition, resolved.boolean) {
		return fmt.Errorf("булев результат: покажите достижимое условие конечного потребителя, которое использует этот вызов")
	}
	return nil
}

func (s *nameStateSource) returnsBuiltinBoolean(fn queryFunc) bool {
	function, ok := s.Defs[fn.node.Name].(*types.Func)
	if !ok {
		return false
	}
	signature, ok := function.Type().(*types.Signature)
	return ok && signature.Results().Len() == 1 && types.Identical(signature.Results().At(0).Type(), types.Typ[types.Bool])
}

// A constant sibling can make both outcomes of the call immaterial.
func booleanCallAffects(expression ast.Expr, call *ast.CallExpr, evaluate nameStateCondition) bool {
	switch x := ast.Unparen(expression).(type) {
	case *ast.CallExpr:
		return x == call
	case *ast.UnaryExpr:
		return x.Op == token.NOT && booleanCallAffects(x.X, call, evaluate)
	case *ast.BinaryExpr:
		if x.Op != token.LAND && x.Op != token.LOR {
			return false
		}
		operand, sibling := x.X, x.Y
		if nameStateContains(x.Y, call) {
			operand, sibling = x.Y, x.X
		}
		if value, known := evaluate(sibling); known && value != (x.Op == token.LAND) {
			return false
		}
		return booleanCallAffects(operand, call, evaluate)
	}
	return false
}

func (s *nameStateSource) booleanSiteReachable(fn queryFunc, node ast.Node, evaluate nameStateCondition) bool {
	if !s.reachableWhen(fn, node, evaluate) {
		return false
	}
	for child := range ast.Preorder(fn.node.Body) {
		if sw, ok := child.(*ast.SwitchStmt); ok && nameStateContains(sw.Body, node) && !s.booleanSwitchReachable(sw, node, evaluate) {
			return false
		}
	}
	return true
}

func (s *nameStateSource) booleanSwitchReachable(sw *ast.SwitchStmt, node ast.Node, evaluate nameStateCondition) bool {
	tag := constant.MakeBool(true)
	if sw.Tag != nil {
		tag = s.Types[sw.Tag].Value
		if tag == nil {
			value, known := evaluate(sw.Tag)
			if !known {
				return true
			}
			tag = constant.MakeBool(value)
		}
	}
	var inDefault bool
	for _, entry := range sw.Body.List {
		clause := entry.(*ast.CaseClause)
		contains := nameStateContains(clause, node)
		if len(clause.List) == 0 {
			inDefault = contains
			continue
		}
		unknown := false
		for _, expr := range clause.List {
			value := s.Types[expr].Value
			if value == nil && tag.Kind() == constant.Bool {
				if computed, known := evaluate(expr); known {
					value = constant.MakeBool(computed)
				}
			}
			unknown = unknown || value == nil
			if value != nil && tag.Kind() == value.Kind() && constant.Compare(tag, token.EQL, value) {
				return contains
			}
		}
		if contains {
			return unknown
		}
	}
	return inDefault
}
