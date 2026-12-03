package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// NameProcessInputPeer binds a checked JSONL write to one directly launched
// Python scenario and to the receipt checked by its audited helper.
type NameProcessInputPeer struct {
	Test           string    `json:"test"`
	CallAt         string    `json:"call_at"`
	CommandAt      string    `json:"command_at"`
	StdinAt        string    `json:"stdin_at"`
	StdoutAt       string    `json:"stdout_at"`
	StartAt        string    `json:"start_at"`
	ReadAt         string    `json:"read_at"`
	HistoryAt      string    `json:"history_at"`
	HistoryCheckAt string    `json:"history_check_at"`
	ModeAt         string    `json:"mode_at"`
	Reader         string    `json:"reader"`
	Receipt        string    `json:"receipt"`
	Wrapper        string    `json:"wrapper,omitempty"`
	WrapperAt      string    `json:"wrapper_at,omitempty"`
	Reply          *Evidence `json:"reply"`
	KeepKey        string    `json:"keep_key"`
	FinalKey       string    `json:"final_key"`
	StatusKey      string    `json:"status_key"`
	TextKey        string    `json:"text_key"`
	ControlMode    string    `json:"control_mode"`
}

type namePythonProcessReceipt struct {
	Source      string `json:"source"`
	Method      string `json:"method"`
	MethodKey   string `json:"method_key"`
	ParamsKey   string `json:"params_key"`
	KeepKey     string `json:"keep_key"`
	FinalKey    string `json:"final_key"`
	TextKey     string `json:"text_key"`
	HistoryPath string `json:"history_path"`
	ControlMode string `json:"control_mode"`
	ModePath    string `json:"mode_path"`
}

type nameProcessPeerError string

func (e nameProcessPeerError) Error() string { return "proof.effect.stdin.peer: " + string(e) }

func (s *nameStateSource) checkProcessPeer(entry, receipt, writer queryFunc, hops []NameWriteCall, wrapperAt string, input *NameProcessInput, writeField types.Object) error {
	peer := input.Peer
	if peer.Reply == nil || peer.Reply.WriteEvidence == nil || peer.Reply.WriteEvidence.Channel == nil ||
		peer.Reply.WriteEvidence.Channel.Register != nameRef(writer, s.fset.Position(writer.node.Pos()).Line) {
		return nameProcessPeerError("свяжите канал квитанции с методом записи")
	}
	reader, err := s.declaration(peer.Reader)
	if err != nil || reader.base != entry.base || !s.nameSameGoPackage(entry, reader.file) {
		return nameProcessPeerError("укажите метод чтения stdout в том же пакете")
	}
	if err := checkNameChannelWrite(*peer.Reply, peer.Reader, identifierWords(reader.node.Name.Name), s.source); err != nil {
		return fmt.Errorf("proof.effect.stdin.peer.reply: %w", err)
	}
	if !s.processPeerResult(writer, peer.Reply.WriteEvidence.Channel.ReceiveAt) {
		return nameProcessPeerError("верните поле result коррелированного ответа")
	}
	witness := entry
	if peer.Wrapper != "" || peer.WrapperAt != "" {
		if entry.node != receipt.node {
			return nameProcessPeerError("внешнюю обёртку указывают для самого помощника квитанции")
		}
		witness, err = s.declaration(peer.Wrapper)
		if err != nil || witness.base != entry.base || !s.nameSameGoPackage(entry, witness.file) {
			return nameProcessPeerError("укажите обёртку помощника квитанции в том же пакете")
		}
		wrapperAt = peer.WrapperAt
	}
	subject, err := s.processReceiptSubject(witness, receipt, hops, peer, wrapperAt)
	if err != nil {
		return err
	}
	source, history, mode, err := s.processPeerLaunch(witness, reader, peer, subject, writeField)
	if err != nil {
		return err
	}
	checked, err := runNamePythonVerifier[bool](nameProcessPythonAST, namePythonProcessReceipt{
		Source: source, Method: input.Method, MethodKey: input.MethodKey, ParamsKey: input.ParamsKey,
		KeepKey: peer.KeepKey, FinalKey: peer.FinalKey, TextKey: peer.TextKey,
		HistoryPath: history, ControlMode: peer.ControlMode, ModePath: mode,
	})
	if err != nil {
		return fmt.Errorf("proof.effect.stdin.peer: %w", err)
	}
	if !checked {
		return nameProcessPeerError("Python должен обработать поля из stdin и вернуть квитанцию с тем же id в stdout")
	}
	return nil
}

func (s *nameStateSource) processPeerResult(writer queryFunc, at string) bool {
	clause, _ := channelNodeAt[*ast.CommClause](s.queryGoSource, writer, at)
	if clause == nil || len(clause.Body) == 0 {
		return false
	}
	last, ok := clause.Body[len(clause.Body)-1].(*ast.ReturnStmt)
	if !ok || len(last.Results) != 2 {
		return false
	}
	field := s.selection(last.Results[0])
	if field == nil || field.Kind() != types.FieldVal || len(field.Index()) != 1 {
		return false
	}
	receiver := field.Recv()
	if pointer, ok := receiver.Underlying().(*types.Pointer); ok {
		receiver = pointer.Elem()
	}
	structure, ok := receiver.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	key, _, _ := strings.Cut(reflect.StructTag(structure.Tag(field.Index()[0])).Get("json"), ",")
	return key == "result"
}

type nameProcessSubject struct {
	slot  int
	field types.Object
	final map[types.Object]string
}

func (s *nameStateSource) processReceiptSubject(entry, receipt queryFunc, hops []NameWriteCall, peer *NameProcessInputPeer, wrapperAt string) (nameProcessSubject, error) {
	recipient, err := s.declaration(hops[0].Declaration)
	if err != nil {
		return nameProcessSubject{}, err
	}
	request, err := s.callSite(receipt, recipient, hops[0].At)
	if err != nil || !s.processReceiptDecode(receipt, request, peer) {
		return nameProcessSubject{}, nameProcessPeerError("помощник должен прочитать и сверить keepOpen и поля финала из ответа")
	}
	for _, hop := range hops[1:] {
		next, err := s.declaration(hop.Declaration)
		if err != nil {
			return nameProcessSubject{}, err
		}
		forward, err := s.callSite(recipient, next, hop.At)
		body := recipient.node.Body.List
		if err != nil || len(body) != 1 {
			return nameProcessSubject{}, nameProcessPeerError("переход к транспорту должен вернуть его результат")
		}
		ret, ok := body[0].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 || ret.Results[0] != forward {
			return nameProcessSubject{}, nameProcessPeerError("переход к транспорту должен вернуть его результат")
		}
		recipient = next
	}
	method, ok := ast.Unparen(request.Fun).(*ast.SelectorExpr)
	if !ok {
		return nameProcessSubject{}, nameProcessPeerError("укажите вызов метода экземпляра транспорта")
	}
	address, ok := ast.Unparen(method.X).(*ast.SelectorExpr)
	field := s.selection(method.X)
	if !ok || field == nil || field.Kind() != types.FieldVal || len(field.Index()) != 1 || s.parameter(receipt, 0) != s.object(address.X) {
		return nameProcessSubject{}, nameProcessPeerError("укажите поле транспорта параметра помощника")
	}
	if receipt.node == entry.node {
		return nameProcessSubject{field: field.Obj()}, nil
	}
	calls := s.processReceiptWrapper(entry, receipt)
	if calls == nil || nameRef(entry, s.fset.Position(calls.Pos()).Line) != wrapperAt {
		return nameProcessSubject{}, nameProcessPeerError("обёртка должна передавать исходный чат и проверять ошибку квитанции")
	}
	bound := s.processBoundFinal(entry, calls.Args[1], calls.Pos())
	if bound == nil {
		return nameProcessSubject{}, nameProcessPeerError("укажите значения финала, которые обёртка передаёт в запрос")
	}
	for i := range paramNames(entry.node.Type.Params) {
		if s.parameter(entry, i) == s.object(calls.Args[0]) {
			return nameProcessSubject{slot: i, field: field.Obj(), final: bound}, nil
		}
	}
	return nameProcessSubject{}, nameProcessPeerError("укажите исходный параметр чата")
}

func (s *nameStateSource) processReceiptWrapper(fn, receipt queryFunc) *ast.CallExpr {
	body := fn.node.Body.List
	if len(body) == 0 {
		return nil
	}
	guard, ok := body[len(body)-1].(*ast.IfStmt)
	if !ok || guard.Else != nil {
		return nil
	}
	assign, ok := guard.Init.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return nil
	}
	call, ok := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
	err := s.object(assign.Lhs[0])
	if !ok || len(call.Args) != 2 || !s.calls(receipt, call.Fun) || !s.reachable(fn, call) ||
		!s.processTestFailure(fn, guard, err) || !s.stable(fn.node.Body, fn.node.Body.Pos(), call.Pos(), call.Args[0]) {
		return nil
	}
	return call
}

func (s *nameStateSource) processTestFailure(fn queryFunc, guard *ast.IfStmt, failure types.Object) bool {
	if failure == nil || guard.Else != nil || len(guard.Body.List) != 1 {
		return false
	}
	cond := s.nilCondition(failure, false)
	failed, known := cond(guard.Cond)
	success, knownSuccess := s.nilCondition(failure, true)(guard.Cond)
	call := nameHTTPCallStatement(guard.Body.List[0])
	tester := s.nameProcessTestParameter(fn)
	return known && failed && knownSuccess && !success && call != nil && tester != nil &&
		nameTestingMethod(call, tester) == "Fatal" && len(call.Args) == 1 && s.object(call.Args[0]) == failure
}

func (s *nameStateSource) nameProcessTestParameter(fn queryFunc) *ast.Object {
	for _, p := range fn.node.Type.Params.List {
		pointer, ok := ast.Unparen(p.Type).(*ast.StarExpr)
		if ok && len(p.Names) == 1 && s.namePackageSelector(fn, pointer.X, "testing", "T") {
			return p.Names[0].Obj
		}
	}
	return nil
}

func (s *nameStateSource) processPeerLaunch(entry, reader queryFunc, peer *NameProcessInputPeer, subject nameProcessSubject, stdinField types.Object) (string, string, string, error) {
	test, err := s.declaration(peer.Test)
	if err != nil || test.base != entry.base || !s.nameSameGoPackage(entry, test.file) {
		return "", "", "", nameProcessPeerError("укажите сценарий в том же пакете")
	}
	run, parents, err := s.call(test, peer.CallAt, func(expr ast.Expr) bool { return s.calls(entry, expr) })
	if err != nil || subject.slot < 0 || subject.slot >= len(run.Args) {
		return "", "", "", nameProcessPeerError("сценарий должен вызвать проверяемый помощник")
	}
	if !s.nameTestCallbackReachable(test, run, parents) {
		return "", "", "", nameProcessPeerError("вызов помощника должен быть достижим в тестовом сценарии")
	}
	for _, parent := range parents {
		if literal, ok := parent.(*ast.FuncLit); ok {
			test = nameProofCallback(test, literal)
		}
	}
	launch, _, err := s.call(test, peer.CommandAt, func(expr ast.Expr) bool {
		return s.namePackageSelector(test, expr, "os/exec", "Command")
	})
	if err != nil || len(launch.Args) != 4 || !eqProcessArg(launch.Args[0], "python3") ||
		!eqProcessArg(launch.Args[1], "-u") || !eqProcessArg(launch.Args[2], "-c") || !s.reachable(test, launch) {
		return "", "", "", nameProcessPeerError("запустите Python прямо из установленной константы")
	}
	program, ok := s.object(launch.Args[3]).(*types.Const)
	cmd := s.processAssignedCall(test, launch)
	if !ok || program.Val().Kind() != constant.String || cmd == nil {
		return "", "", "", nameProcessPeerError("нужны локальный exec.Cmd и исходник Python из Go-константы")
	}
	input, openIn := s.processTestPipe(test, peer.StdinAt, cmd, "StdinPipe")
	output, openOut := s.processTestPipe(test, peer.StdoutAt, cmd, "StdoutPipe")
	start, err := s.processTestStart(test, peer.StartAt, cmd)
	if err != nil || input == nil || output == nil || !slices.ContainsFunc(test.node.Body.List, func(stmt ast.Stmt) bool {
		return stmt == openIn
	}) || openIn.Pos() <= launch.End() || openOut.Pos() <= launch.End() || start.Pos() <= openIn.End() || start.Pos() <= openOut.End() ||
		!s.stable(test.node.Body, launch.End(), start.Pos(), cmd) ||
		!s.processTestCommandConfig(test, cmd, launch, start) || s.processAlreadyStarted(test, cmd, openIn) ||
		s.processAlreadyStarted(test, cmd, openOut) {
		return "", "", "", nameProcessPeerError("обе трубы должны открываться на том же Cmd до Start")
	}
	read, stack, err := s.call(test, peer.ReadAt, func(expr ast.Expr) bool { return s.calls(reader, expr) })
	if err != nil || len(read.Args) != 1 || s.object(read.Args[0]) != s.object(output) || len(stack) < 2 {
		return "", "", "", nameProcessPeerError("readOut должен получать stdout того же Cmd")
	}
	startRead, async := stack[len(stack)-1].(*ast.GoStmt)
	fun, selected := ast.Unparen(read.Fun).(*ast.SelectorExpr)
	if !async || !selected || !s.reachable(test, startRead) || read.Pos() >= run.Pos() ||
		!s.stable(test.node.Body, openOut.End(), read.Pos(), output) {
		return "", "", "", nameProcessPeerError("чтение stdout должно начинаться до запроса")
	}
	chat := run.Args[subject.slot]
	process := s.processLocalField(test, chat, subject.field, run.Pos())
	if process == nil || !s.sameStorage(process, fun.X) || !s.stable(test.node.Body, read.End(), run.Pos(), process) {
		return "", "", "", nameProcessPeerError("чат должен получить тот же транспорт, который читает stdout")
	}
	wired := s.processLocalField(test, process, stdinField, read.Pos())
	if wired == nil || !s.sameStorage(wired, input) || !s.stable(test.node.Body, openIn.End(), run.Pos(), input) ||
		s.processLocalDefinition(test, process).Pos() <= start.End() {
		return "", "", "", nameProcessPeerError("поле записи должно получить stdin запущенного Cmd")
	}
	history, checkedFinal := s.processTestHistory(test, peer.HistoryAt, peer.HistoryCheckAt, cmd, run)
	if history == "" || checkedFinal == nil {
		return "", "", "", nameProcessPeerError("сценарий должен сравнить финал из истории того же Cmd")
	}
	sentFinal := subject.final
	if sentFinal == nil && len(run.Args) == 2 {
		sentFinal = s.processBoundFinal(test, run.Args[1], run.Pos())
	}
	if sentFinal == nil || !maps.Equal(sentFinal, checkedFinal) {
		return "", "", "", nameProcessPeerError("в запрос должен уйти тот же финал, который тест сверяет в истории")
	}
	mode, field := s.processTestMode(test, peer.ModeAt, cmd, run)
	if mode == "" || !s.processPositiveFixture(parents, run, field) {
		return "", "", "", nameProcessPeerError("укажите строку таблицы с обычным режимом тестового ребёнка")
	}
	return constant.StringVal(program.Val()), history, mode, nil
}

func eqProcessArg(expr ast.Expr, value string) bool {
	return nameString(ast.Unparen(expr)) == value
}

func (s *nameStateSource) processAssignedCall(fn queryFunc, call *ast.CallExpr) ast.Expr {
	for _, stmt := range fn.node.Body.List {
		if assign, ok := stmt.(*ast.AssignStmt); ok && assign.Tok == token.DEFINE &&
			len(assign.Rhs) == 1 && assign.Rhs[0] == call && len(assign.Lhs) == 1 {
			return assign.Lhs[0]
		}
	}
	return nil
}

func (s *nameStateSource) processTestPipe(fn queryFunc, at string, cmd ast.Expr, method string) (ast.Expr, *ast.AssignStmt) {
	call, parents, err := s.call(fn, at, func(expr ast.Expr) bool { return s.processCmdMethod(expr, cmd, method) })
	if err != nil || len(call.Args) != 0 || len(parents) < 2 || !s.reachable(fn, call) {
		return nil, nil
	}
	assignment, ok := parents[len(parents)-1].(*ast.AssignStmt)
	if !ok || assignment.Tok != token.DEFINE || len(assignment.Rhs) != 1 || len(assignment.Lhs) != 2 {
		return nil, nil
	}
	i := slices.Index(fn.node.Body.List, ast.Stmt(assignment))
	if i < 0 || i+1 >= len(fn.node.Body.List) {
		return nil, nil
	}
	guard, ok := fn.node.Body.List[i+1].(*ast.IfStmt)
	if !ok || guard.Init != nil || !s.processTestFailure(fn, guard, s.object(assignment.Lhs[1])) {
		return nil, nil
	}
	return assignment.Lhs[0], assignment
}

func (s *nameStateSource) processCmdMethod(expr, cmd ast.Expr, method string) bool {
	field, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	return ok && field.Sel.Name == method && s.sameStorage(field.X, cmd)
}

func (s *nameStateSource) processTestStart(fn queryFunc, at string, cmd ast.Expr) (*ast.IfStmt, error) {
	call, parents, err := s.call(fn, at, func(expr ast.Expr) bool { return s.processCmdMethod(expr, cmd, "Start") })
	if err != nil || len(call.Args) != 0 || len(parents) < 3 || !s.reachable(fn, call) {
		return nil, nameProcessPeerError("укажите запуск того же Cmd")
	}
	assignment, ok := parents[len(parents)-1].(*ast.AssignStmt)
	guard, guarded := parents[len(parents)-2].(*ast.IfStmt)
	if !ok || !guarded || guard.Init != assignment || len(assignment.Lhs) != 1 || !s.processTestFailure(fn, guard, s.object(assignment.Lhs[0])) {
		return nil, nameProcessPeerError("проверяйте ошибку запуска ребёнка")
	}
	return guard, nil
}

func (s *nameStateSource) processLocalDefinition(fn queryFunc, binding ast.Expr) *ast.AssignStmt {
	for _, stmt := range fn.node.Body.List {
		if assign, ok := stmt.(*ast.AssignStmt); ok && assign.Tok == token.DEFINE &&
			len(assign.Lhs) == 1 && len(assign.Rhs) == 1 && s.sameStorage(assign.Lhs[0], binding) {
			return assign
		}
	}
	return nil
}

func (s *nameStateSource) processLocalField(fn queryFunc, binding ast.Expr, field types.Object, until token.Pos) ast.Expr {
	definition := s.processLocalDefinition(fn, binding)
	if definition == nil || definition.End() >= until || !s.stable(fn.node.Body, definition.End(), until, binding) {
		return nil
	}
	pointer, ok := ast.Unparen(definition.Rhs[0]).(*ast.UnaryExpr)
	if !ok || pointer.Op != token.AND {
		return nil
	}
	object, ok := ast.Unparen(pointer.X).(*ast.CompositeLit)
	if !ok {
		return nil
	}
	for _, node := range object.Elts {
		if pair, ok := node.(*ast.KeyValueExpr); ok && s.object(pair.Key) == field && s.object(pair.Value) != nil {
			return pair.Value
		}
	}
	return nil
}

func (s *nameStateSource) processTestFile(fn queryFunc, expr, cmd ast.Expr) string {
	join, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok || len(join.Args) != 2 || !s.namePackageSelector(fn, join.Fun, "path/filepath", "Join") {
		return ""
	}
	folder, ok := ast.Unparen(join.Args[0]).(*ast.SelectorExpr)
	if !ok || folder.Sel.Name != "Dir" || !s.sameStorage(folder.X, cmd) {
		return ""
	}
	path := nameString(ast.Unparen(join.Args[1]))
	if strings.ContainsAny(path, "/\\") || path == "." || path == ".." {
		return ""
	}
	return path
}

func (s *nameStateSource) processTestCommandConfig(fn queryFunc, cmd ast.Expr, launch, start ast.Node) bool {
	directory := false
	tester := s.nameProcessTestParameter(fn)
	if !s.processTestCommandUses(fn, cmd, launch, start) {
		return false
	}
	for node := range ast.Preorder(fn.node.Body) {
		if node.Pos() <= launch.End() || node.Pos() >= start.Pos() {
			continue
		}
		set, ok := node.(*ast.AssignStmt)
		if !ok {
			continue
		}
		for _, target := range set.Lhs {
			field, ok := ast.Unparen(target).(*ast.SelectorExpr)
			if !ok || !s.sameStorage(field.X, cmd) {
				continue
			}
			if set.Tok != token.ASSIGN || len(set.Lhs) != 1 || len(set.Rhs) != 1 {
				return false
			}
			switch field.Sel.Name {
			case "Dir":
				temp, ok := ast.Unparen(set.Rhs[0]).(*ast.CallExpr)
				if !ok || tester == nil || directory || nameTestingMethod(temp, tester) != "TempDir" ||
					len(temp.Args) != 0 || !slices.Contains(fn.node.Body.List, ast.Stmt(set)) {
					return false
				}
				directory = true
			case "Env":
				env, ok := ast.Unparen(set.Rhs[0]).(*ast.CompositeLit)
				if !ok || !sameNameExpression(env.Type, "[]string") {
					return false
				}
				for _, item := range env.Elts {
					if value := nameString(ast.Unparen(item)); value != "PYTHONUTF8=1" && value != "PYTHONNOUSERSITE=1" {
						return false
					}
				}
			default:
				return false
			}
		}
	}
	return directory
}

func (s *nameStateSource) processTestCommandUses(fn queryFunc, cmd ast.Expr, launch, start ast.Node) bool {
	valid := true
	ast.PreorderStack(fn.node.Body, nil, func(node ast.Node, parents []ast.Node) bool {
		if !valid || node.Pos() >= start.Pos() {
			return false
		}
		id, ok := node.(*ast.Ident)
		if !ok || id.Pos() <= launch.End() || !s.sameStorage(id, cmd) {
			return true
		}
		selector, ok := parents[len(parents)-1].(*ast.SelectorExpr)
		if !ok || selector.X != id {
			valid = false
			return false
		}
		switch selector.Sel.Name {
		case "Dir", "Env", "StdinPipe", "StdoutPipe":
			return true
		}
		valid = false
		return false
	})
	return valid
}

func (s *nameStateSource) processTestMode(fn queryFunc, at string, cmd ast.Expr, request *ast.CallExpr) (string, *ast.SelectorExpr) {
	call, _, err := s.call(fn, at, func(expr ast.Expr) bool {
		return s.namePackageSelector(fn, expr, "os", "WriteFile")
	})
	if err != nil || len(call.Args) != 3 || call.End() >= request.Pos() || !s.reachable(fn, call) {
		return "", nil
	}
	data, ok := ast.Unparen(call.Args[1]).(*ast.CallExpr)
	if !ok || len(data.Args) != 1 || !sameNameExpression(data.Fun, "[]byte") {
		return "", nil
	}
	field, ok := ast.Unparen(data.Args[0]).(*ast.SelectorExpr)
	if !ok || s.selection(field) == nil {
		return "", nil
	}
	return s.processTestFile(fn, call.Args[0], cmd), field
}

func (s *nameStateSource) processPositiveFixture(parents []ast.Node, request ast.Node, mode *ast.SelectorExpr) bool {
	var selected types.Object
	for i := len(parents) - 1; i >= 0; i-- {
		switch node := parents[i].(type) {
		case *ast.IfStmt:
			cond, ok := ast.Unparen(node.Cond).(*ast.BinaryExpr)
			if !ok || !nameStateContains(node.Body, request) || cond.Op != token.EQL || !sameNameExpression(cond.Y, `""`) {
				continue
			}
			field, ok := ast.Unparen(cond.X).(*ast.SelectorExpr)
			if ok && s.sameStorage(field.X, mode.X) {
				if choice := s.selection(field); choice != nil {
					selected = choice.Obj()
				}
			}
		case *ast.RangeStmt:
			rows, ok := ast.Unparen(node.X).(*ast.CompositeLit)
			if !ok || selected == nil || !s.sameStorage(node.Value, mode.X) {
				continue
			}
			for _, row := range rows.Elts {
				if row, ok := ast.Unparen(row).(*ast.CompositeLit); ok && s.processOrdinaryRow(row, selected, s.selection(mode).Obj()) {
					return true
				}
			}
		}
	}
	return false
}

func (s *nameStateSource) processOrdinaryRow(row *ast.CompositeLit, positive, mode types.Object) bool {
	for _, field := range row.Elts {
		pair, ok := field.(*ast.KeyValueExpr)
		if !ok {
			return false
		}
		if binding := s.object(pair.Key); (binding == positive || binding == mode) && !sameNameExpression(pair.Value, `""`) {
			return false
		}
	}
	return true
}
