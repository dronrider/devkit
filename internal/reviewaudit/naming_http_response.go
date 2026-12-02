package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
)

func (g *queryGoSource) checkNameHTTPHTMLWrite(e Evidence, entry, helper queryFunc) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	p := pair.Proof
	if len(w.Calls) != 1 || pair.ActualAt != w.Calls[0].At || p.Type != "" || !g.nameSameGoPackage(helper, entry.file) {
		return fmt.Errorf("proof.effect: укажите один переход к локальному методу рендеринга, actual_at ставится на его вызове")
	}
	files, err := g.nameHTTPGoPackage(entry)
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	if nameHTTPMethodDeclaration(files, helper.node.Name.Name, recvType(entry.node)) != helper {
		return fmt.Errorf("proof.effect: укажите единственное объявление вызываемого метода рендеринга")
	}
	method := func(expr ast.Expr) bool {
		return nameHTTPReceiverMethod(entry, expr, helper.node.Name.Name)
	}
	send, parents, err := g.call(entry, pair.ActualAt, method)
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	writer := g.nameHTTPResponseWriter(entry, send, parents)
	if writer == nil || len(send.Args) != 3 || pair.Actual == "" || nameString(send.Args[1]) != pair.Actual {
		return fmt.Errorf("proof.effect: покажите вызов с исходным http.ResponseWriter, буквальным именем шаблона и данными")
	}
	render, err := g.nameCallExpression(helper, w.WriteAt, p.Expression)
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	if !g.nameHTMLTemplateExecution(helper, files, render, w.Target, w.Value) {
		return fmt.Errorf("proof.effect: покажите html/template.ExecuteTemplate с теми же получателем, именем шаблона и данными")
	}
	if err := g.nameHTTPResponseUses(entry, files, send, writer, method); err != nil {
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
	method := func(expr ast.Expr) bool { return g.namePackageSelector(fn, expr, "net/http", "Redirect") }
	call, parents, err := g.call(fn, w.WriteAt, method)
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	writer := g.nameHTTPResponseWriter(fn, call, parents)
	if writer == nil || len(call.Args) != 4 || !g.nameHTTPRequest(fn, call.Args[1]) ||
		!sameNameExpression(call, p.Expression) || !sameNameExpression(call.Args[0], w.Target) ||
		!sameNameExpression(call.Args[2], w.Value) || !sameNameExpression(call.Args[3], p.Effect.Status) ||
		!g.nameHTTPRedirectStatus(fn, call.Args[3]) {
		return fmt.Errorf("proof.effect: укажите http.Redirect с исходными http.ResponseWriter и *http.Request, точным адресом и статусом перенаправления")
	}
	request := ast.Unparen(call.Args[1]).(*ast.Ident).Obj
	if !namePointerResultStable(fn.node.Body, request.Decl.(*ast.Field), call, request) {
		return fmt.Errorf("proof.effect: http.Redirect должен использовать исходный *http.Request")
	}
	if err := g.nameHTTPResponseUses(fn, nil, call, writer, method); err != nil {
		return err
	}
	return checkNameWriteWordLinks(p.Words, map[string]bool{w.WriteAt: true})
}

func nameHTTPReceiverMethod(fn queryFunc, expr ast.Expr, method string) bool {
	selected, ok := expr.(*ast.SelectorExpr)
	receiver := nameMethodReceiver(fn)
	return ok && receiver != nil && selected.Sel.Name == method && nameUsesObject(selected.X, receiver)
}

func (g *queryGoSource) nameHTMLTemplateExecution(fn queryFunc, files map[queryFunc]*ast.File, call *ast.CallExpr, writer, data string) bool {
	params := paramNames(fn.node.Type.Params)
	if len(params) != 3 || params[0] != writer || params[2] != data || len(call.Args) != 3 ||
		!g.nameParamUse(fn, call.Args[1], 1) || !g.nameParamUse(fn, call.Args[2], 2) {
		return false
	}
	w, ok := call.Args[0].(*ast.Ident)
	if !ok || !g.nameHTTPParam(fn, w, 0) {
		return false
	}
	execute, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || execute.Sel.Name != "ExecuteTemplate" {
		return false
	}
	field, ok := execute.X.(*ast.SelectorExpr)
	if !ok || !nameHTTPReceiverMethod(fn, field, field.Sel.Name) ||
		!g.nameHTMLTemplateField(fn, files, field.Sel.Name) {
		return false
	}
	body := fn.node.Body.List
	if len(body) == 0 {
		return false
	}
	for _, stmt := range body[:len(body)-1] {
		if !nameHTTPTemplateHeader(stmt, w.Obj) {
			return false
		}
	}
	last := body[len(body)-1]
	// A final expression or the initializer of the final if executes
	// unconditionally after the header setters.
	execution := nameHTTPCallStatement(last)
	if guard, ok := last.(*ast.IfStmt); ok {
		init, ok := guard.Init.(*ast.AssignStmt)
		if !ok || init.Tok != token.DEFINE || len(init.Lhs) != 1 || len(init.Rhs) != 1 {
			return false
		}
		execution, _ = init.Rhs[0].(*ast.CallExpr)
	}
	return execution == call && nameHTTPWriterUses(last, w.Obj, func(c *ast.CallExpr, _ []ast.Node) bool {
		return c == call
	})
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
	if !g.nameParamUse(fn, expr, 1) {
		return false
	}
	field, ok := expr.(*ast.Ident).Obj.Decl.(*ast.Field)
	if !ok {
		return false
	}
	pointer, ok := field.Type.(*ast.StarExpr)
	return ok && g.namePackageSelector(fn, pointer.X, "net/http", "Request")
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

func (g *queryGoSource) nameHTTPResponseWriter(fn queryFunc, call *ast.CallExpr, parents []ast.Node) *ast.Object {
	if len(call.Args) == 0 || !nameHTTPResponseTerminal(fn, call, parents) {
		return nil
	}
	for _, parent := range parents {
		if branch, ok := parent.(*ast.IfStmt); ok {
			if condition, certain := g.nameNestedFieldCondition(fn, branch.Cond); certain && condition != nameNodeContains(branch.Body, call) {
				return nil
			}
		}
		block, ok := parent.(*ast.BlockStmt)
		if !ok {
			continue
		}
		for _, stmt := range block.List {
			if nameNodeContains(stmt, call) {
				break
			}
			if ranged, ok := stmt.(*ast.RangeStmt); ok {
				if g.nameHTTPRangeExit(fn, ranged.Body) {
					return nil
				}
				continue
			}
			if g.namePointerStops(fn, stmt, nil) {
				return nil
			}
		}
	}
	w, ok := call.Args[0].(*ast.Ident)
	if !ok || !g.nameHTTPParam(fn, w, 0) {
		return nil
	}
	return w.Obj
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

func (g *queryGoSource) nameHTTPResponseUses(fn queryFunc, files map[queryFunc]*ast.File, effect *ast.CallExpr, writer *ast.Object, method func(ast.Expr) bool) error {
	for node := range ast.Preorder(fn.node.Body) {
		switch node := node.(type) {
		case *ast.CallExpr:
			if node != effect && method(node.Fun) {
				return fmt.Errorf("proof.effect: укажите функцию с одним подтверждённым успешным HTTP-ответом")
			}
		case *ast.BranchStmt:
			if node.Tok == token.GOTO {
				return fmt.Errorf("proof.effect: для функции с goto нужен проверяемый путь записи ответа")
			}
		}
	}
	if !nameHTTPWriterUses(fn.node.Body, writer, func(call *ast.CallExpr, parents []ast.Node) bool {
		if call == effect {
			return true
		}
		if call.Pos() >= effect.Pos() {
			return false
		}
		switch {
		case g.namePackageSelector(fn, call.Fun, "net/http", "Error"):
			if len(call.Args) != 3 || !g.nameHTTPErrorStatus(fn, call.Args[2]) {
				return false
			}
			return nameHTTPResponseTerminal(fn, call, parents)
		case g.namePackageSelector(fn, call.Fun, "net/http", "NotFound"):
			return nameHTTPResponseTerminal(fn, call, parents)
		case g.namePackageSelector(fn, call.Fun, "net/http", "SetCookie"):
			return true
		default:
			return g.nameHTTPCookieHelper(fn, files, call)
		}
	}) {
		return fmt.Errorf("proof.effect: http.ResponseWriter используется вне подтверждённой записи, завершённой ветки ошибки или установки куки")
	}
	return nil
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

// Some handlers obtain a CSRF token while assembling the template data. Follow
// that local method to distinguish setting a cookie from committing a response.
func (g *queryGoSource) nameHTTPCookieHelper(entry queryFunc, files map[queryFunc]*ast.File, call *ast.CallExpr) bool {
	method := calledName(call.Fun)
	if !nameHTTPReceiverMethod(entry, call.Fun, method) || len(call.Args) != 2 || !g.nameHTTPRequest(entry, call.Args[1]) {
		return false
	}
	fn := nameHTTPMethodDeclaration(files, method, recvType(entry.node))
	if fn.node == nil || len(paramNames(fn.node.Type.Params)) != 2 ||
		len(fn.node.Type.Params.List) == 0 || len(fn.node.Type.Params.List[0].Names) == 0 {
		return false
	}
	w := fn.node.Type.Params.List[0].Names[0]
	if !g.nameHTTPParam(fn, w, 0) {
		return false
	}
	return nameHTTPWriterUses(fn.node.Body, w.Obj, func(call *ast.CallExpr, _ []ast.Node) bool {
		return g.namePackageSelector(fn, call.Fun, "net/http", "SetCookie")
	})
}

func (g *queryGoSource) nameHTTPGoPackage(fn queryFunc) (map[queryFunc]*ast.File, error) {
	current, err := g.parseFile(fn.file, fn.base)
	if err != nil {
		return nil, err
	}
	dir := path.Dir(fn.file)
	names := g.source.names
	if fn.base {
		args := []string{"ls-tree", "-z", "--name-only", g.source.base}
		if dir != "." {
			args = append(args, "--", ":(literal)"+dir+"/")
		}
		paths, err := gitRaw(g.source.root, args...)
		if err != nil {
			return nil, err
		}
		names = pathSet(paths)
	}
	files := make(map[queryFunc]*ast.File)
	for file := range names {
		if path.Dir(file) != dir || path.Ext(file) != ".go" ||
			strings.HasSuffix(file, "_test.go") && !strings.HasSuffix(fn.file, "_test.go") {
			continue
		}
		tree, err := g.parseFile(file, fn.base)
		if err != nil {
			return nil, err
		}
		if tree.Name.Name == current.Name.Name {
			files[queryFunc{file: file, base: fn.base}] = tree
		}
	}
	return files, nil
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
