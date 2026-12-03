package reviewaudit

import (
	"errors"
	"go/ast"
	"go/token"
)

// NameEventStreamHandler identifies the registration of a real test HTTP
// handler and its call to the audited function.
type NameEventStreamHandler struct {
	Declaration string `json:"declaration"`
	RegisterAt  string `json:"register_at"`
	CallAt      string `json:"call_at"`
	Input       string `json:"input"`
	InputValue  string `json:"input_value"`
}

func (g *queryGoSource) checkNameStreamHandler(sender queryFunc, proof *NameEventStreamHandler) error {
	owner, err := g.nameStreamHandlerOwner(sender, proof)
	if err != nil {
		return err
	}
	s, err := g.nameStateSource(owner)
	if err != nil {
		return err
	}
	register, parents, err := s.call(owner, proof.RegisterAt, func(expr ast.Expr) bool {
		return s.namePackageSelector(owner, expr, "net/http/httptest", "NewServer")
	})
	if err != nil || len(register.Args) != 1 || !s.nameTestCallbackReachable(owner, register, parents) {
		return nameStreamHandlerError("покажите достижимую регистрацию httptest.NewServer")
	}
	handler, ok := ast.Unparen(register.Args[0]).(*ast.CallExpr)
	if !ok || len(handler.Args) != 1 || !s.namePackageSelector(owner, handler.Fun, "net/http", "HandlerFunc") {
		return nameStreamHandlerError("передайте обработчик в NewServer через http.HandlerFunc")
	}
	literal, ok := ast.Unparen(handler.Args[0]).(*ast.FuncLit)
	if !ok {
		return nameStreamHandlerError("укажите тело обработчика в регистрации HTTP")
	}
	callback := nameProofCallback(owner, literal)
	send, _, err := s.call(callback, proof.CallAt, func(expr ast.Expr) bool { return s.calls(sender, expr) })
	if err != nil || len(send.Args) != 2 || !s.reachable(callback, send) {
		return nameStreamHandlerError("укажите достижимый вызов отправителя в HTTP-обработчике")
	}
	input, local := ast.Unparen(send.Args[1]).(*ast.Ident)
	if !local || input.Obj == nil || !sameNameExpression(send.Args[1], proof.Input) {
		return nameStreamHandlerError("укажите исходную локальную переменную финала обработчика")
	}
	definition, local := input.Obj.Decl.(*ast.AssignStmt)
	if !local || definition.Tok != token.DEFINE || len(definition.Lhs) != 1 || len(definition.Rhs) != 1 ||
		!sameNameExpression(definition.Rhs[0], proof.InputValue) || definition.Pos() < callback.node.Body.Pos() ||
		definition.End() >= send.Pos() || !s.stable(callback.node.Body, definition.End(), send.Pos(), input) {
		return nameStreamHandlerError("финал должен передаваться из обработчика без подмены")
	}
	writer, ok := ast.Unparen(send.Args[0]).(*ast.Ident)
	if !ok || !g.nameHTTPParam(callback, writer, 0) ||
		!s.stable(callback.node.Body, callback.node.Body.Pos(), send.Pos(), writer) ||
		!nameHTTPWriterUses(callback.node.Body, writer.Obj, func(call *ast.CallExpr, parents []ast.Node) bool {
			return call == send || (call.Pos() < send.Pos() && g.namePackageSelector(callback, call.Fun, "net/http", "NotFound") &&
				nameHTTPResponseTerminal(callback, call, parents))
		}) {
		return nameStreamHandlerError("HTTP-обработчик должен передавать свой http.ResponseWriter отправителю без подмены")
	}
	return nil
}

func nameStreamHandlerError(message string) error {
	return errors.New("proof.effect.stream.handler: " + message)
}

func (g *queryGoSource) nameStreamHandlerOwner(sender queryFunc, proof *NameEventStreamHandler) (queryFunc, error) {
	if proof == nil {
		return queryFunc{}, nameStreamHandlerError("укажите регистрацию HTTP-обработчика и вызов отправителя")
	}
	owner, err := g.declaration(proof.Declaration)
	if err != nil || owner.base != sender.base || !g.nameSameGoPackage(sender, owner.file) {
		return queryFunc{}, nameStreamHandlerError("укажите объявление в том же пакете и ревизии")
	}
	return owner, nil
}

func nameProofCallback(owner queryFunc, literal *ast.FuncLit) queryFunc {
	owner.node = &ast.FuncDecl{Name: ast.NewIdent("callback"), Type: literal.Type, Body: literal.Body}
	return owner
}

func (s *nameStateSource) nameTestCallbackReachable(fn queryFunc, register *ast.CallExpr, parents []ast.Node) bool {
	for i, node := range parents {
		literal, ok := node.(*ast.FuncLit)
		if !ok {
			continue
		}
		if i == 0 {
			return false
		}
		subtest, ok := parents[i-1].(*ast.CallExpr)
		tester := s.nameStreamTestParam(fn)
		if !ok || tester == nil || len(subtest.Args) != 2 || subtest.Args[1] != literal ||
			nameTestingMethod(subtest, tester) != "Run" || !s.reachable(fn, subtest) {
			return false
		}
		fn = nameProofCallback(fn, literal)
	}
	return s.reachable(fn, register)
}

func (g *queryGoSource) nameStreamTestParam(fn queryFunc) *ast.Object {
	params := fn.node.Type.Params.List
	if len(params) != 1 || len(params[0].Names) != 1 {
		return nil
	}
	pointer, ok := ast.Unparen(params[0].Type).(*ast.StarExpr)
	if !ok || !g.namePackageSelector(fn, pointer.X, "testing", "T") {
		return nil
	}
	return params[0].Names[0].Obj
}
