package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strings"
)

// NameProcessInput identifies the constructor of a process transport and the
// method and parameters sent by the audited caller in one line of JSON.
type NameProcessInput struct {
	Factory   string `json:"factory"`
	Receiver  string `json:"receiver"`
	Method    string `json:"method"`
	Params    string `json:"params"`
	MethodKey string `json:"method_key"`
	ParamsKey string `json:"params_key"`
}

func (g *queryGoSource) checkNameProcessInput(e Evidence, entry, writer queryFunc) error {
	p, w := e.ObjectComparison.Proof, e.WriteEvidence
	proof := p.Effect.Stdin
	if p.Type != "" || len(p.Guards) != 0 || p.Effect.OpenAt != "" || p.Effect.Path != "" ||
		len(w.Calls) == 0 || proof.Method == "" || proof.MethodKey == "" || proof.ParamsKey == "" || proof.MethodKey == proof.ParamsKey {
		return fmt.Errorf("proof.effect: укажите фабрику процесса, цепочку вызовов и метод с параметрами JSONL")
	}
	s, err := g.nameStateSource(entry)
	if err != nil {
		return err
	}
	call, err := s.nameCallExpression(writer, w.WriteAt, p.Expression)
	if err != nil || !s.reachable(writer, call) {
		return fmt.Errorf("proof.effect: требуется достижимая запись JSONL")
	}
	target, input, field := s.processWireDestination(writer, call, w)
	if field == nil || e.ObjectComparison.Actual != field.Name() || e.ObjectComparison.ActualAt != w.WriteAt {
		return fmt.Errorf("proof.effect: покажите JSONL на поле stdin исходного процесса")
	}
	if names := nameProofObjects(e.ObjectComparison); e.Result == "checked" && len(names) != 0 &&
		!sameObjectName(names, identifierWords(field.Name())) {
		return fmt.Errorf("proof.effect: поле stdin не соответствует объекту в имени")
	}
	factory, err := s.declaration(proof.Factory)
	if err != nil || factory.base != writer.base || !s.nameSameGoPackage(writer, factory.file) ||
		!s.processWireFactory(factory, field, s.TypeOf(target.X)) {
		return fmt.Errorf("proof.effect: фабрика должна вернуть процесс с полем от его StdinPipe")
	}
	envelope, marshal, err := s.processWireEnvelope(writer, call, input)
	if err != nil {
		return err
	}
	method := nameProcessWireMember(envelope, proof.MethodKey)
	params := nameProcessWireMember(envelope, proof.ParamsKey)
	if method == nil || params == nil {
		return fmt.Errorf("proof.effect: метод и параметры должны входить в сериализуемый JSON")
	}
	receiver := writer.node.Recv.List[0].Names[0]
	if err := s.processWireChain(entry, call, receiver, method, params, w.Calls, proof); err != nil {
		return err
	}
	verified := map[string]bool{w.WriteAt: true, proof.Factory: true, nameRef(writer, s.fset.Position(marshal.Pos()).Line): true}
	return checkNameWriteWordLinks(p.Words, nameWriteLines(e, verified))
}

func (s *nameStateSource) processWireDestination(fn queryFunc, call *ast.CallExpr, w *WriteEvidence) (*ast.SelectorExpr, ast.Expr, types.Object) {
	write, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || write.Sel.Name != "Write" || len(call.Args) != 1 || !sameNameExpression(call.Args[0], w.Value) {
		return nil, nil, nil
	}
	target, ok := ast.Unparen(write.X).(*ast.SelectorExpr)
	if !ok || !sameNameExpression(target, w.Target) || fn.node.Recv == nil || len(fn.node.Recv.List) != 1 ||
		len(fn.node.Recv.List[0].Names) != 1 || !s.sameStorage(target.X, fn.node.Recv.List[0].Names[0]) ||
		!s.stable(fn.node.Body, fn.node.Body.Pos(), call.Pos(), target) {
		return nil, nil, nil
	}
	field := s.selection(target)
	appendLine, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr)
	if field == nil || field.Kind() != types.FieldVal || len(field.Index()) != 1 || !ok || len(appendLine.Args) != 2 ||
		s.object(appendLine.Fun) != types.Universe.Lookup("append") {
		return nil, nil, nil
	}
	newline, ok := ast.Unparen(appendLine.Args[1]).(*ast.BasicLit)
	if !ok || newline.Kind != token.CHAR || nameString(newline) != "\n" {
		return nil, nil, nil
	}
	return target, appendLine.Args[0], field.Obj()
}

func (s *nameStateSource) processWireEnvelope(fn queryFunc, write *ast.CallExpr, input ast.Expr) (*ast.CompositeLit, *ast.CallExpr, error) {
	var envelope *ast.CompositeLit
	var marshal *ast.CallExpr
	var assigned *ast.AssignStmt
	for _, stmt := range fn.node.Body.List {
		if nameStateContains(stmt, write) {
			break
		}
		candidate, ok := stmt.(*ast.AssignStmt)
		if !ok || candidate.Tok != token.DEFINE || len(candidate.Lhs) != 2 || len(candidate.Rhs) != 1 || !s.sameStorage(candidate.Lhs[0], input) {
			continue
		}
		call, ok := ast.Unparen(candidate.Rhs[0]).(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || !s.namePackageSelector(fn, call.Fun, "encoding/json", "Marshal") {
			break
		}
		envelope, _ = ast.Unparen(call.Args[0]).(*ast.CompositeLit)
		assigned, marshal = candidate, call
	}
	if envelope == nil || !s.stable(fn.node.Body, assigned.End(), write.Pos(), input) {
		return nil, nil, fmt.Errorf("proof.effect: запись JSONL должна использовать байты json.Marshal")
	}
	err := s.object(assigned.Lhs[1])
	if err == nil || s.reachableWhen(fn, write, s.nilCondition(err, false)) ||
		!s.reachableWhen(fn, write, s.nilCondition(err, true)) ||
		!s.stable(fn.node.Body, assigned.End(), write.Pos(), assigned.Lhs[1]) {
		return nil, nil, fmt.Errorf("proof.effect: запись должна пропускаться при ошибке сериализации")
	}
	return envelope, marshal, nil
}

// Inspect every JSON field so an embedded field or duplicate tag cannot hide
// either of the values being traced.
func nameProcessWireMember(literal *ast.CompositeLit, key string) ast.Expr {
	structure, ok := literal.Type.(*ast.StructType)
	if !ok || len(structure.Fields.List) != len(literal.Elts) {
		return nil
	}
	names := map[string]bool{}
	var member ast.Expr
	for i, field := range structure.Fields.List {
		if len(field.Names) != 1 || !field.Names[0].IsExported() || field.Tag == nil {
			return nil
		}
		name := reflect.StructTag(nameString(field.Tag)).Get("json")
		if name == "" || name == "-" || strings.Contains(name, ",") || names[name] {
			return nil
		}
		names[name] = true
		if name == key {
			member = literal.Elts[i]
		}
	}
	return member
}

func (s *nameStateSource) processWireChain(entry queryFunc, write *ast.CallExpr, receiver, method, params ast.Expr, hops []NameWriteCall, proof *NameProcessInput) error {
	functions := []queryFunc{entry}
	var calls []*ast.CallExpr
	for _, hop := range hops {
		callee, err := s.declaration(hop.Declaration)
		if err != nil {
			return err
		}
		caller := functions[len(functions)-1]
		call, err := s.callSite(caller, callee, hop.At)
		if err != nil {
			return fmt.Errorf("proof.effect: цепочка JSONL должна вызывать подтверждённые функции")
		}
		functions, calls = append(functions, callee), append(calls, call)
	}
	site := ast.Node(write)
	for i := len(calls) - 1; i >= 0; i-- {
		fn, call := functions[i+1], calls[i]
		if !s.reachableWhen(fn, site, s.callCondition(fn, call)) ||
			!s.stable(fn.node.Body, fn.node.Body.Pos(), site.Pos(), method) ||
			!s.stable(fn.node.Body, fn.node.Body.Pos(), site.Pos(), params) ||
			!s.stable(fn.node.Body, fn.node.Body.Pos(), site.Pos(), receiver) {
			return fmt.Errorf("proof.effect: метод и параметры должны доходить до JSON без подмены")
		}
		method = s.argument(fn, call, s.object(method))
		params = s.argument(fn, call, s.object(params))
		if method == nil || params == nil {
			return fmt.Errorf("proof.effect: метод и параметры должны передаваться по цепочке вызовов")
		}
		receiver = s.argument(fn, call, s.object(receiver))
		if receiver == nil || (i != 0 && !s.processWireReceiver(functions[i], receiver)) {
			return fmt.Errorf("proof.effect: получатель должен оставаться тем же процессом")
		}
		site = call
	}
	if !sameNameExpression(receiver, proof.Receiver) || !s.processWireReceiver(entry, receiver) ||
		!s.stable(entry.node.Body, entry.node.Body.Pos(), site.Pos(), receiver) {
		return fmt.Errorf("proof.effect: получатель должен быть исходным процессом вызывающей функции")
	}
	if nameString(ast.Unparen(method)) != proof.Method || !sameNameExpression(params, proof.Params) {
		return fmt.Errorf("proof.effect: метод и параметры должны совпадать в исходном вызове и кадре")
	}
	return nil
}

func (s *nameStateSource) processWireReceiver(fn queryFunc, expr ast.Expr) bool {
	if field := s.selection(expr); field != nil && field.Kind() == types.FieldVal && len(field.Index()) == 1 {
		if fn.node.Recv != nil {
			return false
		}
		expr = ast.Unparen(expr).(*ast.SelectorExpr).X
	}
	object := s.object(expr)
	if object == nil {
		return false
	}
	if recv := fn.node.Recv; recv != nil {
		return len(recv.List) == 1 && len(recv.List[0].Names) == 1 && s.object(recv.List[0].Names[0]) == object
	}
	for _, field := range fn.node.Type.Params.List {
		for _, id := range field.Names {
			if s.object(id) == object {
				return true
			}
		}
	}
	return false
}

func (s *nameStateSource) processWireFactory(fn queryFunc, stdin types.Object, process types.Type) bool {
	body := fn.node.Body.List
	if len(body) < 3 {
		return false
	}
	result, ok := body[len(body)-1].(*ast.ReturnStmt)
	if !ok || len(result.Results) != 2 || !s.stateSuccessfulReturn(result) || !types.Identical(s.TypeOf(result.Results[0]), process) {
		return false
	}
	for _, stmt := range body[:len(body)-1] {
		setup, ok := stmt.(*ast.AssignStmt)
		if !ok || setup.Tok != token.DEFINE || len(setup.Lhs) != 1 || len(setup.Rhs) != 1 || !s.sameStorage(setup.Lhs[0], result.Results[0]) {
			continue
		}
		addr, ok := ast.Unparen(setup.Rhs[0]).(*ast.UnaryExpr)
		if !ok || addr.Op != token.AND || !s.reachable(fn, setup) ||
			!s.stable(fn.node.Body, setup.End(), result.Pos(), result.Results[0]) {
			return false
		}
		literal, ok := ast.Unparen(addr.X).(*ast.CompositeLit)
		if !ok {
			return false
		}
		var pipe *ast.KeyValueExpr
		for _, expr := range literal.Elts {
			field, ok := expr.(*ast.KeyValueExpr)
			if ok && s.object(field.Key) == stdin {
				pipe = field
			}
		}
		if pipe == nil {
			return false
		}
		for _, expr := range literal.Elts {
			cmd, ok := expr.(*ast.KeyValueExpr)
			if ok && cmd != pipe && s.processWirePipe(fn, setup, pipe.Value, cmd.Value) &&
				s.startedCommand(fn, addr, calledName(cmd.Key)) {
				object := s.object(cmd.Key)
				return object != nil && s.completionFieldsStable(object, stdin, process)
			}
		}
	}
	return false
}

func (s *nameStateSource) processWirePipe(fn queryFunc, construction *ast.AssignStmt, pipe, cmd ast.Expr) bool {
	if s.object(pipe) == nil || s.object(cmd) == nil {
		return false
	}
	for i, stmt := range fn.node.Body.List {
		if stmt.Pos() >= construction.Pos() {
			break
		}
		open, ok := stmt.(*ast.AssignStmt)
		if !ok || open.Tok != token.DEFINE || len(open.Lhs) != 2 || len(open.Rhs) != 1 || !s.sameStorage(open.Lhs[0], pipe) {
			continue
		}
		call, ok := ast.Unparen(open.Rhs[0]).(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return false
		}
		selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		err := s.object(open.Lhs[1])
		return ok && selector.Sel.Name == "StdinPipe" && s.sameStorage(selector.X, cmd) && s.reachable(fn, open) &&
			err != nil && s.processWirePipeError(fn.node.Body.List[i+1], err) &&
			s.stable(fn.node.Body, open.End(), construction.Pos(), pipe) &&
			!s.processAlreadyStarted(fn, cmd, open)
	}
	return false
}

func (s *nameStateSource) processWirePipeError(stmt ast.Stmt, err types.Object) bool {
	guard, ok := stmt.(*ast.IfStmt)
	if !ok || guard.Init != nil || guard.Else != nil || !s.stops(guard.Body, s.boolean) {
		return false
	}
	failed, failKnown := s.nilCondition(err, false)(guard.Cond)
	success, successKnown := s.nilCondition(err, true)(guard.Cond)
	return failKnown && failed && successKnown && !success
}

func (s *nameStateSource) processAlreadyStarted(fn queryFunc, cmd ast.Expr, before ast.Node) bool {
	for n := range ast.Preorder(fn.node.Body) {
		if n.Pos() >= before.Pos() {
			break
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			continue
		}
		selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok || !s.sameStorage(selector.X, cmd) {
			continue
		}
		switch selector.Sel.Name {
		case "Start", "Run", "Output", "CombinedOutput":
			return true
		}
	}
	return false
}
