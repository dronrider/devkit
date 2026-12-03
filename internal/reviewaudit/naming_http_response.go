package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

func (g *queryGoSource) checkNameHTTPHTMLWrite(e Evidence, entry, helper queryFunc) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	p := pair.Proof
	if len(w.Calls) == 0 || pair.ActualAt != w.Calls[len(w.Calls)-1].At || p.Type != "" {
		return fmt.Errorf("proof.effect: укажите цепочку местных вызовов, actual_at ставится на вызове метода рендеринга")
	}
	files, err := g.nameGoPackage(entry)
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	current := entry
	var bindings map[*ast.Object]constant.Value
	visited := map[queryFunc]bool{entry: true}
	for i, hop := range w.Calls {
		next, err := g.declaration(hop.Declaration)
		if err != nil {
			return fmt.Errorf("proof.effect: %w", err)
		}
		if visited[next] || nameHTTPMethodDeclaration(files, next.node.Name.Name, recvType(current.node)) != next {
			return fmt.Errorf("proof.effect: укажите единственное объявление местного метода без цикла вызовов")
		}
		call, _, err := g.call(current, hop.At, func(expr ast.Expr) bool {
			return nameHTTPReceiverMethod(current, expr, next.node.Name.Name)
		})
		if err != nil {
			return fmt.Errorf("proof.effect: %w", err)
		}
		flow := g.nameHTTPFlow(current, files, bindings)
		flow.primary = call
		if flow.writer == nil || !g.nameHTTPParam(next, nameHTTPParameter(next, 0), 0) {
			return fmt.Errorf("proof.effect: передайте исходный http.ResponseWriter в местный метод")
		}
		if i < len(w.Calls)-1 &&
			(!g.nameHTTPRequest(next, nameHTTPParameter(next, 1)) || !g.nameHTTPOriginalRequest(current, call, 1)) {
			return fmt.Errorf("proof.effect: передайте исходный *http.Request вторым аргументом промежуточного метода")
		}
		if current != entry && i == len(w.Calls)-1 &&
			(len(call.Args) != 3 || !nameHTTPForwardedParameter(current, call.Args[2], call)) {
			return fmt.Errorf("proof.effect: передайте данные шаблона из параметра вызывающего метода")
		}
		if err := flow.check(current != entry); err != nil {
			return err
		}
		bindings = flow.bind(next, call)
		current = next
		visited[current] = true
	}
	template := nameHTTPParameter(helper, 1)
	if template == nil {
		return fmt.Errorf("proof.effect: укажите параметр имени HTML-шаблона")
	}
	name := bindings[template.Obj]
	if name == nil || name.Kind() != constant.String || constant.StringVal(name) == "" || constant.StringVal(name) != pair.Actual {
		return fmt.Errorf("proof.effect: покажите передачу заявленного имени HTML-шаблона")
	}
	render, err := g.nameCallExpression(helper, w.WriteAt, p.Expression)
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	if !g.nameHTMLTemplateExecution(helper, files, render, w.Target, w.Value) {
		return fmt.Errorf("proof.effect: покажите html/template.ExecuteTemplate с теми же получателем, именем шаблона и данными")
	}
	flow := g.nameHTTPFlow(helper, files, bindings)
	flow.primary, flow.template = render, true
	if err := flow.check(true); err != nil {
		return err
	}
	return checkNameWriteWordLinks(p.Words, nameWriteLines(e, map[string]bool{w.WriteAt: true}))
}

func (g *queryGoSource) checkNameHTTPRedirectWrite(e Evidence, fn queryFunc) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	p := pair.Proof
	if len(w.Calls) != 0 || p.Type != "" || pair.Actual != "Location" || pair.ActualAt != w.WriteAt {
		return fmt.Errorf("proof.effect: укажите Location и строку прямого http.Redirect в actual_at и write_at")
	}
	call, _, err := g.call(fn, w.WriteAt, func(expr ast.Expr) bool {
		return g.namePackageSelector(fn, expr, "net/http", "Redirect")
	})
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	if len(call.Args) != 4 || !sameNameExpression(call, p.Expression) || !sameNameExpression(call.Args[0], w.Target) ||
		!sameNameExpression(call.Args[2], w.Value) || !sameNameExpression(call.Args[3], p.Effect.Status) ||
		!g.nameHTTPRedirectStatus(fn, call.Args[3]) || !g.nameHTTPOriginalRequest(fn, call, 1) {
		return fmt.Errorf("proof.effect: укажите http.Redirect с исходными http.ResponseWriter и *http.Request, точным адресом и статусом перенаправления")
	}
	files, err := g.nameGoPackage(fn)
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	flow := g.nameHTTPFlow(fn, files, nil)
	flow.primary = call
	if err := flow.check(false); err != nil {
		return err
	}
	return checkNameWriteWordLinks(p.Words, map[string]bool{w.WriteAt: true})
}

func nameHTTPReceiverMethod(fn queryFunc, expr ast.Expr, method string) bool {
	selected, ok := expr.(*ast.SelectorExpr)
	receiver := nameMethodReceiver(fn)
	return ok && receiver != nil && selected.Sel.Name == method && nameUsesObject(selected.X, receiver) &&
		nameHTTPParameterStable(fn, receiver, selected)
}

func (g *queryGoSource) nameHTMLTemplateExecution(fn queryFunc, files map[queryFunc]*ast.File, call *ast.CallExpr, writer, data string) bool {
	params := paramNames(fn.node.Type.Params)
	if len(params) != 3 || params[0] != writer || params[2] != data || len(call.Args) != 3 {
		return false
	}
	for _, slot := range []int{1, 2} {
		if !g.nameParamUse(fn, call.Args[slot], slot) ||
			!nameHTTPParameterStable(fn, nameHTTPParameter(fn, slot).Obj, call) {
			return false
		}
	}
	execute, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || execute.Sel.Name != "ExecuteTemplate" {
		return false
	}
	field, ok := execute.X.(*ast.SelectorExpr)
	return ok && nameHTTPReceiverMethod(fn, field, field.Sel.Name) && g.nameHTMLTemplateField(fn, files, field.Sel.Name)
}

func (g *queryGoSource) nameHTMLTemplateField(fn queryFunc, files map[queryFunc]*ast.File, field string) bool {
	var typ *ast.TypeSpec
	var declared queryFunc
	for file, tree := range files {
		obj := tree.Scope.Lookup(recvType(fn.node))
		if obj == nil {
			continue
		}
		candidate, ok := obj.Decl.(*ast.TypeSpec)
		if !ok || candidate.Assign.IsValid() || typ != nil {
			return false
		}
		typ, declared = candidate, file
	}
	if typ == nil {
		return false
	}
	structure, ok := typ.Type.(*ast.StructType)
	if !ok {
		return false
	}
	return slices.ContainsFunc(structure.Fields.List, func(f *ast.Field) bool {
		ptr, ok := f.Type.(*ast.StarExpr)
		return ok && nameHasParameter(f, field) && g.namePackageSelector(declared, ptr.X, "html/template", "Template")
	})
}

func nameHTTPTemplateHeader(stmt ast.Stmt, receiver *ast.Object) bool {
	call := nameHTTPCallStatement(stmt)
	if call == nil || len(call.Args) != 2 {
		return false
	}
	key := http.CanonicalHeaderKey(nameString(call.Args[0]))
	value, ok := call.Args[1].(*ast.BasicLit)
	if key == "" || !ok || value.Kind != token.STRING || strings.HasPrefix(strings.ToLower(key), "trailer:") {
		return false
	}
	switch key {
	case "Content-Length", "Content-Encoding", "Transfer-Encoding", "Trailer":
		return false
	case "Content-Type":
		mediaType, _, err := mime.ParseMediaType(nameString(value))
		if err != nil || mediaType != "text/html" {
			return false
		}
	}
	set, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || set.Sel.Name != "Set" {
		return false
	}
	header, ok := set.X.(*ast.CallExpr)
	if !ok || len(header.Args) != 0 {
		return false
	}
	selected, ok := header.Fun.(*ast.SelectorExpr)
	return ok && selected.Sel.Name == "Header" && nameUsesObject(selected.X, receiver)
}

func (g *queryGoSource) nameHTTPRequest(fn queryFunc, expr ast.Expr) bool {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok || id == nil || !g.nameParamUse(fn, id, 1) {
		return false
	}
	field, ok := id.Obj.Decl.(*ast.Field)
	if !ok {
		return false
	}
	pointer, ok := field.Type.(*ast.StarExpr)
	return ok && g.namePackageSelector(fn, pointer.X, "net/http", "Request")
}

func (g *queryGoSource) nameHTTPOriginalRequest(fn queryFunc, call *ast.CallExpr, slot int) bool {
	return slot < len(call.Args) && g.nameHTTPRequest(fn, call.Args[slot]) &&
		nameHTTPParameterStable(fn, ast.Unparen(call.Args[slot]).(*ast.Ident).Obj, call)
}

func nameHTTPParameter(fn queryFunc, slot int) *ast.Ident {
	for _, field := range fn.node.Type.Params.List {
		if slot < len(field.Names) {
			return field.Names[slot]
		}
		slot -= len(field.Names)
	}
	return nil
}

func nameHTTPParameterStable(fn queryFunc, obj *ast.Object, at ast.Node) bool {
	if obj == nil {
		return false
	}
	decl, ok := obj.Decl.(*ast.Field)
	return ok && namePointerResultStable(fn.node.Body, decl, at, obj)
}

func (g *queryGoSource) nameHTTPRedirectStatus(fn queryFunc, expr ast.Expr) bool {
	status := ast.Unparen(expr)
	if code := nameHTTPStatusLiteral(status); code != 0 {
		return slices.Contains([]int64{
			http.StatusMultipleChoices, http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
			http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
		}, code)
	}
	word := calledName(status)
	return slices.Contains([]string{
		"StatusMultipleChoices", "StatusMovedPermanently", "StatusFound", "StatusSeeOther",
		"StatusTemporaryRedirect", "StatusPermanentRedirect",
	}, word) && g.namePackageSelector(fn, status, "net/http", word)
}

func nameHTTPStatusLiteral(expr ast.Expr) int64 {
	lit, ok := ast.Unparen(expr).(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0
	}
	code, err := strconv.ParseInt(lit.Value, 0, 32)
	if err != nil {
		return 0
	}
	return code
}

func (g *queryGoSource) nameHTTPErrorStatus(fn queryFunc, expr ast.Expr) bool {
	if code := nameHTTPStatusLiteral(expr); code != 0 {
		return code >= 400 && code < 600
	}
	status := ast.Unparen(expr)
	word := calledName(status)
	return slices.Contains([]string{
		"StatusBadRequest", "StatusUnauthorized", "StatusPaymentRequired", "StatusForbidden", "StatusNotFound",
		"StatusMethodNotAllowed", "StatusNotAcceptable", "StatusProxyAuthRequired", "StatusRequestTimeout",
		"StatusConflict", "StatusGone", "StatusLengthRequired", "StatusPreconditionFailed", "StatusRequestEntityTooLarge",
		"StatusRequestURITooLong", "StatusUnsupportedMediaType", "StatusRequestedRangeNotSatisfiable", "StatusExpectationFailed",
		"StatusTeapot", "StatusMisdirectedRequest", "StatusUnprocessableEntity", "StatusLocked", "StatusFailedDependency",
		"StatusTooEarly", "StatusUpgradeRequired", "StatusPreconditionRequired", "StatusTooManyRequests",
		"StatusRequestHeaderFieldsTooLarge", "StatusUnavailableForLegalReasons",
		"StatusInternalServerError", "StatusNotImplemented", "StatusBadGateway", "StatusServiceUnavailable",
		"StatusGatewayTimeout", "StatusHTTPVersionNotSupported", "StatusVariantAlsoNegotiates", "StatusInsufficientStorage",
		"StatusLoopDetected", "StatusNotExtended", "StatusNetworkAuthenticationRequired",
	}, word) && g.namePackageSelector(fn, status, "net/http", word)
}

func (g *queryGoSource) nameHTTPRangeExit(fn queryFunc, body *ast.BlockStmt) bool {
	exits := false
	ast.Inspect(body, func(node ast.Node) bool {
		if exits {
			return false
		}
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			exits = true
		case *ast.ForStmt:
			exits = node.Cond == nil
		case *ast.ExprStmt:
			exits = g.nameNestedFieldExit(fn, node)
		}
		return !exits
	})
	return exits
}

func nameHTTPResponseTerminal(fn queryFunc, call *ast.CallExpr, parents []ast.Node) bool {
	if len(parents) < 2 {
		return false
	}
	stmt, ok := parents[len(parents)-1].(*ast.ExprStmt)
	block, inBlock := parents[len(parents)-2].(*ast.BlockStmt)
	if !ok || !inBlock || stmt.X != call {
		return false
	}
	for _, node := range parents[:len(parents)-1] {
		switch node.(type) {
		case *ast.BlockStmt, *ast.IfStmt:
		default:
			return false
		}
	}
	last := len(block.List) - 1
	if block == fn.node.Body && block.List[last] == stmt {
		return true
	}
	ret, ok := block.List[last].(*ast.ReturnStmt)
	return ok && len(ret.Results) == 0 && last > 0 && block.List[last-1] == stmt
}

func nameHTTPWriterUses(body ast.Node, writer *ast.Object, allow func(*ast.CallExpr, []ast.Node) bool) bool {
	valid := true
	ast.PreorderStack(body, nil, func(node ast.Node, parents []ast.Node) bool {
		if !valid {
			return false
		}
		id, ok := node.(*ast.Ident)
		if !ok || id.Obj != writer {
			return true
		}
		if len(parents) == 0 {
			valid = false
			return false
		}
		call, ok := parents[len(parents)-1].(*ast.CallExpr)
		valid = ok && len(call.Args) > 0 && call.Args[0] == id && !slices.ContainsFunc(parents, func(n ast.Node) bool {
			switch n.(type) {
			case *ast.FuncLit, *ast.GoStmt, *ast.DeferStmt:
				return true
			}
			return false
		}) && allow(call, parents[:len(parents)-1])
		return false
	})
	return valid
}

// A second declaration for a build target would make the source-only proof ambiguous.
func nameHTTPMethodDeclaration(files map[queryFunc]*ast.File, method, receiver string) queryFunc {
	var found queryFunc
	if receiver == "" {
		return found
	}
	for file, tree := range files {
		for _, declaration := range tree.Decls {
			decl, ok := declaration.(*ast.FuncDecl)
			if !ok || decl.Name.Name != method || recvType(decl) != receiver {
				continue
			}
			if found.node != nil || decl.Body == nil {
				return queryFunc{}
			}
			found = queryFunc{file: file.file, base: file.base, node: decl}
		}
	}
	return found
}
