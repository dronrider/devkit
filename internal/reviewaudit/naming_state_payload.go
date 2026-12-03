package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

func (s *nameStateSource) checkNameStatePayload(e Evidence, writer, wrapper, reader queryFunc, write *ast.AssignStmt, target ast.Expr) error {
	a := e.ObjectComparison.Proof.Assignment
	flow := a.State.Calls
	if len(flow) < 2 || a.State.Method == "" || a.State.Output == nil || len(e.WriteEvidence.Calls) != 0 ||
		e.ObjectComparison.ActualAt != e.WriteEvidence.WriteAt {
		return fmt.Errorf("proof.assignment.state: укажите цепочку от карты до отправки JSON")
	}
	mapObject, outerKey, err := s.payloadAlias(writer, write, target, e.ObjectComparison.Actual)
	if err != nil {
		return err
	}
	call, err := s.callSite(wrapper, writer, flow[0].At)
	if err != nil {
		return err
	}
	if !s.reachableWhen(writer, write, s.callCondition(writer, call)) {
		return fmt.Errorf("proof.assignment.state: аргументы вызова пропускают указанную запись")
	}
	argument := s.object(s.argument(writer, call, mapObject))
	last := wrapper.node.Body.List[len(wrapper.node.Body.List)-1]
	returned, ok := last.(*ast.ReturnStmt)
	stmt := s.enclosingStatement(wrapper, call)
	if !namePlainMap(argument) || !ok || len(returned.Results) != 1 || s.object(returned.Results[0]) != argument ||
		!slices.Contains(wrapper.node.Body.List, stmt) || stmt.End() >= returned.Pos() ||
		!s.protectMap(wrapper, argument, outerKey, call.End(), returned.Pos(), 0) {
		return fmt.Errorf("proof.assignment.state: вспомогательный вызов должен вернуть ту же карту")
	}

	var payload types.Object
	var previous queryFunc
	for i := 1; i < len(flow); i++ {
		caller, err := s.declaration(flow[i].Declaration)
		if err != nil {
			return err
		}
		next := reader
		if i+1 < len(flow) {
			next, err = s.declaration(flow[i+1].Declaration)
			if err != nil {
				return err
			}
		}
		call, err = s.callSite(caller, next, flow[i].At)
		if err != nil {
			return err
		}
		if i == 1 {
			nested, err := s.callSite(caller, wrapper, flow[i].At)
			if err != nil {
				return err
			}
			payload = s.parameter(next, slices.Index(call.Args, ast.Expr(nested)))
		} else {
			if caller.node != previous.node || !s.protectMap(caller, payload, outerKey, caller.node.Body.Pos(), call.Pos(), 0) {
				return fmt.Errorf("proof.assignment.state: карта подменена до передачи")
			}

			slot := slices.IndexFunc(call.Args, func(x ast.Expr) bool { return s.object(x) == payload })
			if slot < 0 || !s.callUsesPayloadOnce(call, slot, payload) {
				return fmt.Errorf("proof.assignment.state: передайте исходную карту ровно в одном аргументе")
			}
			payload = s.parameter(next, slot)
		}
		if payload == nil {
			return fmt.Errorf("proof.assignment.state: в следующий вызов должна попасть та же карта")
		}
		previous = next
	}
	marshal, err := s.expression(reader, a.Use)
	if err != nil {
		return err
	}
	encoder, ok := marshal.(*ast.CallExpr)
	if !ok || !s.namePackageSelector(reader, encoder.Fun, "encoding/json", "Marshal") || len(encoder.Args) != 1 ||
		!s.protectMap(reader, payload, outerKey, reader.node.Body.Pos(), encoder.Pos(), 0) {
		return fmt.Errorf("proof.assignment.state.use: та же карта должна попасть в json.Marshal")
	}
	literal, ok := ast.Unparen(encoder.Args[0]).(*ast.CompositeLit)
	if !ok || s.jsonPayloadMember(literal, "params") != payload {
		return fmt.Errorf("proof.assignment.state.use: карта должна сериализоваться как params")
	}

	methodObject := s.jsonPayloadMember(literal, "method")
	method := s.argument(reader, call, methodObject)
	if method == nil {
		return fmt.Errorf("proof.assignment.state.use: метод JSON должен получить аргумент исходящего вызова")
	}
	methodName, ok := nameLiteralString(method)

	if !ok || methodName != a.State.Method || !s.objectIdle(reader, methodObject, reader.node.Body.Pos(), encoder.Pos()) {
		return fmt.Errorf("proof.assignment.state.use: метод исходящего JSON не совпадает с method")
	}
	return s.payloadOutput(reader, encoder, *a.State.Output)
}

func (s *nameStateSource) payloadAlias(fn queryFunc, write *ast.AssignStmt, target ast.Expr, actual string) (types.Object, string, error) {
	invalid := fmt.Errorf("proof.assignment.state: покажите существующую или созданную вложенную карту с тем же внешним ключом")
	index, ok := target.(*ast.IndexExpr)
	if !ok || nameIdentifier(index.X) != actual {
		return nil, "", invalid
	}
	innerKey, ok := nameLiteralString(index.Index)
	if !ok {
		return nil, "", invalid
	}
	binding := s.object(index.X)
	statements := fn.node.Body.List
	i := slices.Index(statements, ast.Stmt(write))
	if binding == nil || i < 2 {
		return nil, "", invalid
	}
	load, ok := statements[i-2].(*ast.AssignStmt)
	if !ok || load.Tok != token.DEFINE || len(load.Lhs) != 2 || len(load.Rhs) != 1 ||
		s.object(load.Lhs[0]) != binding || nameIdentifier(load.Lhs[1]) != "_" {
		return nil, "", invalid
	}
	assertion, ok := ast.Unparen(load.Rhs[0]).(*ast.TypeAssertExpr)
	if !ok || assertion.Type == nil {
		return nil, "", invalid
	}
	lookup, ok := ast.Unparen(assertion.X).(*ast.IndexExpr)
	if !ok {
		return nil, "", invalid
	}
	container := s.object(lookup.X)
	key, literal := nameLiteralString(lookup.Index)
	branch, ok := statements[i-1].(*ast.IfStmt)
	if container == nil || !literal || !ok || branch.Init != nil || branch.Else != nil || len(branch.Body.List) != 2 {
		return nil, "", invalid
	}
	condition, ok := ast.Unparen(branch.Cond).(*ast.BinaryExpr)
	if !ok || condition.Op != token.EQL || s.object(condition.X) != binding || s.object(condition.Y) != types.Universe.Lookup("nil") {
		return nil, "", invalid
	}
	init, ok := nameStateSimpleAssign(branch.Body.List[0])
	if !ok || s.object(init.Lhs[0]) != binding {
		return nil, "", invalid
	}
	fresh, ok := ast.Unparen(init.Rhs[0]).(*ast.CompositeLit)
	if !ok || len(fresh.Elts) != 0 {
		return nil, "", invalid
	}
	if freshType := s.TypeOf(fresh); freshType == nil || !types.Identical(freshType, binding.Type()) {
		return nil, "", invalid
	}
	save, ok := nameStateSimpleAssign(branch.Body.List[1])
	if !ok || s.object(save.Rhs[0]) != binding {
		return nil, "", invalid
	}
	destination, ok := ast.Unparen(save.Lhs[0]).(*ast.IndexExpr)
	if !ok || s.object(destination.X) != container {
		return nil, "", invalid
	}
	if dest, ok := nameLiteralString(destination.Index); !ok || dest != key {
		return nil, "", invalid
	}
	// Subsequent settings may add independent literal data to the
	// outgoing object. They must preserve both keys, including when the
	// inner and outer maps happen to refer to the same object.
	for _, statement := range statements[i+1:] {
		set, ok := nameStateSimpleAssign(statement)
		if !ok {
			return nil, "", invalid
		}
		field, ok := ast.Unparen(set.Lhs[0]).(*ast.IndexExpr)
		if !ok || s.object(field.X) != container {
			return nil, "", invalid
		}
		other, literal := nameLiteralString(field.Index)
		if !literal || other == key || other == innerKey || !s.literalJSONSetting(set.Rhs[0]) {
			return nil, "", invalid
		}
	}
	return container, key, nil
}

// Only predeclared scalars and plain containers can be encoded without
// invoking application-defined methods or evaluating a runtime expression.
func (s *nameStateSource) literalJSONSetting(expr ast.Expr) bool {
	expr = ast.Unparen(expr)
	t := s.TypeOf(expr)
	if scalar, ok := t.(*types.Basic); ok {
		return s.Types[expr].Value != nil && scalar.Info()&(types.IsBoolean|types.IsString|types.IsInteger|types.IsFloat) != 0
	}
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		return false
	}
	switch t := t.(type) {
	case *types.Map:
		if !types.Identical(t.Key(), types.Typ[types.String]) ||
			!types.Identical(t.Elem(), types.Universe.Lookup("any").Type()) && !types.Identical(t.Elem(), types.Typ[types.String]) {
			return false
		}
		for _, entry := range lit.Elts {
			field, ok := entry.(*ast.KeyValueExpr)
			if !ok {
				return false
			}
			if _, literal := nameLiteralString(field.Key); !literal || !s.literalJSONSetting(field.Value) {
				return false
			}
		}
	case *types.Slice:
		if !types.Identical(t.Elem(), types.Typ[types.String]) {
			return false
		}
		for _, value := range lit.Elts {
			if !s.literalJSONSetting(value) {
				return false
			}
		}
	default:
		return false
	}
	return true
}

func nameStateSimpleAssign(stmt ast.Stmt) (*ast.AssignStmt, bool) {
	a, ok := stmt.(*ast.AssignStmt)
	return a, ok && a.Tok == token.ASSIGN && len(a.Lhs) == 1 && len(a.Rhs) == 1
}

// A protected map can be indexed under unrelated literal keys. Passing the
// whole map needs a same-package declaration with the same guarantee.
func (s *nameStateSource) protectMap(fn queryFunc, object types.Object, key string, from, to token.Pos, depth int) bool {
	if object == nil || depth > 8 {
		return false
	}
	ok := true
	ast.PreorderStack(fn.node.Body, nil, func(n ast.Node, parents []ast.Node) bool {
		if !ok || n.Pos() >= to {
			return false
		}
		id, matched := n.(*ast.Ident)
		if !matched || n.Pos() < from || s.object(id) != object {
			return true
		}
		next, ancestors := nameStateParent(parents)
		switch p := next.(type) {
		case *ast.IndexExpr:
			actual, constant := nameLiteralString(p.Index)
			ok = ast.Unparen(p.X) == id && constant && actual != key && s.mapIndexDoesNotEscape(p, ancestors)
		case *ast.CallExpr:
			slot := slices.Index(p.Args, ast.Expr(id))
			next := s.localFunction(p.Fun)
			ok = next.node != nil && slot >= 0 && s.protectMap(next, s.parameter(next, slot), key, next.node.Body.Pos(), next.node.Body.End(), depth+1)
		default:
			ok = false
		}
		return ok
	})
	return ok
}

func nameStateParent(parents []ast.Node) (ast.Node, []ast.Node) {
	for i := len(parents) - 1; i >= 0; i-- {
		parent := parents[i]
		if _, wrapped := parent.(*ast.ParenExpr); !wrapped {
			return parent, parents[:i]
		}
	}
	return nil, nil
}

func (s *nameStateSource) localFunction(expr ast.Expr) queryFunc {
	callee := s.object(expr)
	if method := s.selection(expr); method != nil && method.Kind() == types.MethodVal {
		callee = method.Obj()
	}
	if callee == nil {
		return queryFunc{}
	}
	for fn, tree := range s.files {
		for _, decl := range tree.Decls {
			if decl, ok := decl.(*ast.FuncDecl); ok && decl.Body != nil && s.Defs[decl.Name] == callee {
				fn.node = decl
				return fn
			}
		}
	}
	return queryFunc{}
}

func (s *nameStateSource) jsonPayloadMember(literal *ast.CompositeLit, key string) types.Object {
	st, ok := literal.Type.(*ast.StructType)
	if !ok || len(st.Fields.List) != len(literal.Elts) {
		return nil
	}
	for i, field := range st.Fields.List {
		if len(field.Names) != 1 || !ast.IsExported(field.Names[0].Name) || field.Tag == nil {
			continue
		}
		tag, err := strconv.Unquote(field.Tag.Value)
		name, _, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ",")
		if err == nil && name == key {
			return s.object(literal.Elts[i])
		}
	}
	return nil
}

func (s *nameStateSource) payloadOutput(fn queryFunc, encoder *ast.CallExpr, use NameCodeUse) error {
	invalid := fmt.Errorf("proof.assignment.state.output: покажите передачу тех же закодированных байтов в Write")
	n, err := s.expression(fn, use)
	if err != nil {
		return err
	}
	if use.Declaration == "" {
		return invalid
	}
	found, err := s.declaration(use.Declaration)
	if err != nil || found.node != fn.node {
		return invalid
	}
	output, ok := n.(*ast.CallExpr)
	if !ok || calledName(output.Fun) != "Write" || len(output.Args) != 1 {
		return invalid
	}
	sent := ast.Unparen(output.Args[0])
	if appendCall, ok := sent.(*ast.CallExpr); ok {
		if s.object(appendCall.Fun) != types.Universe.Lookup("append") || len(appendCall.Args) != 2 || !sameNameExpression(appendCall.Args[1], "'\\n'") {
			return invalid
		}
		sent = appendCall.Args[0]
	}
	init, ok := s.enclosingStatement(fn, encoder).(*ast.AssignStmt)
	write := s.enclosingStatement(fn, output)
	if !ok || len(init.Rhs) != 1 || init.Rhs[0] != encoder || len(init.Lhs) != 2 || s.object(init.Lhs[0]) != s.object(sent) ||
		s.object(sent) == nil || write == nil || !nameStateSameBlock(fn.node.Body, init, write) ||
		!s.objectIdle(fn, s.object(sent), init.End(), write.Pos()) ||
		!s.marshalSendsOnSuccess(fn, init, output) {
		return invalid
	}
	return nil
}

func namePlainMap(obj types.Object) bool {
	if obj == nil {
		return false
	}
	_, ok := obj.Type().(*types.Map)
	return ok
}

func (s *nameStateSource) callUsesPayloadOnce(call *ast.CallExpr, slot int, payload types.Object) bool {
	for i, arg := range call.Args {
		if i == slot {
			continue
		}
		for node := range ast.Preorder(arg) {
			if id, ok := node.(*ast.Ident); ok && s.object(id) == payload {
				return false
			}
		}
	}
	return true
}

func (s *nameStateSource) objectIdle(fn queryFunc, object types.Object, from, to token.Pos) bool {
	for n := range ast.Preorder(fn.node.Body) {
		if id, ok := n.(*ast.Ident); ok && n.Pos() >= from && n.Pos() < to && s.object(id) == object {
			return false
		}
	}
	return true
}

func (s *nameStateSource) mapIndexDoesNotEscape(index *ast.IndexExpr, parents []ast.Node) bool {
	parent, _ := nameStateParent(parents)
	switch p := parent.(type) {
	case *ast.AssignStmt:
		return slices.ContainsFunc(p.Lhs, func(x ast.Expr) bool { return ast.Unparen(x) == index })
	case *ast.TypeAssertExpr:
		target := s.TypeOf(p.Type)
		if target == nil {
			return false
		}
		_, scalar := target.Underlying().(*types.Basic)
		return scalar
	}
	return false
}

func (s *nameStateSource) marshalSendsOnSuccess(fn queryFunc, init *ast.AssignStmt, output *ast.CallExpr) bool {
	failure := s.object(init.Lhs[1])
	if failure == nil || failure == s.object(init.Lhs[0]) || nameIdentifier(init.Lhs[1]) == "_" ||
		!s.stable(fn.node.Body, init.End(), output.Pos(), init.Lhs[1]) {
		return false
	}
	return s.reachableWhen(fn, output, s.nilCondition(failure, true)) &&
		!s.reachableWhen(fn, output, s.nilCondition(failure, false))
}
