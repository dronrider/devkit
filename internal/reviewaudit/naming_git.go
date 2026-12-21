package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const nameGitrunImport = "github.com/dronrider/devkit/internal/gitrun"

func (g *queryGoSource) checkNameGitTagWrite(e Evidence, entry queryFunc) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	p := pair.Proof
	if pair.Actual != "tag" || pair.ActualAt != w.WriteAt || p.Effect.OpenAt != "" || p.Effect.Path != "" ||
		p.Type != "" || len(p.Guards) != 0 {
		return fmt.Errorf("proof.effect: для git_tag укажите actual tag и одну строку вызова в actual_at и write_at")
	}
	if objects := nameProofObjects(pair); len(objects) != 0 && !sameObjectName(objects, []string{"tag"}) {
		return fmt.Errorf("proof.effect: цель Git push не соответствует объекту в имени")
	}
	typed, _ := g.nameStateSource(entry)
	path := nameGitPath{g: g, fn: entry, typed: typed}
	for i, hop := range w.Calls {
		next, err := path.follow(hop)
		if err != nil {
			return fmt.Errorf("write_evidence.calls[%d]: %w", i, err)
		}
		path = next
	}
	call, parents, err := g.call(path.fn, w.WriteAt, func(x ast.Expr) bool {
		return g.namePackageSelector(path.fn, x, nameGitrunImport, "Run")
	})
	if err != nil || !sameNameExpression(call, p.Expression) {
		return fmt.Errorf("proof.effect: укажите полный достижимый вызов internal/gitrun.Run")
	}
	if err := path.checkCallPath(call, parents); err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	args := g.nameGitArgs(path.fn, call, "Run")
	if len(args) < 4 || nameSettingKey(args[0]) != "push" || nameSettingKey(args[len(args)-3]) != "--" {
		return fmt.Errorf("proof.effect: нужен git push с разделителем --, одним remote и одним refspec")
	}
	remote, refspec := args[len(args)-2], args[len(args)-1]
	if !sameNameExpression(remote, p.Effect.Remote) {
		return fmt.Errorf("proof.effect.remote: укажите точное выражение удалённого репозитория")
	}
	if value, known := path.stringValue(remote); known && value == "" {
		return fmt.Errorf("proof.effect.remote: имя удалённого репозитория пусто")
	}
	commit, ref := nameGitRefspec(refspec)
	if commit == nil || !sameNameExpression(commit, w.Value) || !sameNameExpression(ref, w.Target) {
		return fmt.Errorf("proof.effect: refspec должен соединять значение commit и целевой ref через двоеточие")
	}
	value, known := path.stringValue(commit)
	if known && (value == "" || strings.HasPrefix(value, "+") || strings.ContainsAny(value, ":*")) {
		return fmt.Errorf("proof.effect: значение refspec должно обозначать коммит")
	}
	if !path.tagRef(ref) {
		return fmt.Errorf("proof.effect: целевая ссылка должна начинаться с refs/tags/")
	}
	seen := map[string]bool{}
	for _, arg := range args[1 : len(args)-3] {
		option := nameSettingKey(arg)
		switch option {
		case "--no-mirror", "--no-follow-tags", "--recurse-submodules=no":
		default:
			option = "--force-with-lease"
			prefix, leaseRef, suffix := nameGitConcat(arg)
			if leaseRef == nil || nameSettingKey(prefix) != "--force-with-lease=" || nameSettingKey(suffix) != ":" {
				return fmt.Errorf("proof.effect: неподтверждённый аргумент git push %s", nameExpression(arg))
			}
			if !sameNameExpression(leaseRef, w.Target) || !path.stableRef(ref) {
				return fmt.Errorf("proof.effect: укажите в lease ту же устойчивую ссылку, что и в refspec")
			}
		}
		if seen[option] {
			return fmt.Errorf("proof.effect: повтор аргумента git push %s", option)
		}
		seen[option] = true
	}
	if !known && !seen["--force-with-lease"] {
		return fmt.Errorf("proof.effect: для динамического коммита нужен --force-with-lease с пустым ожидаемым значением того же ref")
	}
	return checkNameWriteWordLinks(p.Words, nameWriteLines(e, map[string]bool{w.WriteAt: true}))
}

func (g *queryGoSource) nameGitArgs(fn queryFunc, call *ast.CallExpr, method string) []ast.Expr {
	if call == nil || len(call.Args) != 3 || call.Ellipsis.IsValid() || !g.namePackageSelector(fn, call.Fun, nameGitrunImport, method) {
		return nil
	}
	args, ok := ast.Unparen(call.Args[1]).(*ast.CompositeLit)
	if !ok || args.Type == nil || !sameNameExpression(args.Type, "[]string") {
		return nil
	}
	return args.Elts
}

func nameGitRefspec(expr ast.Expr) (ast.Expr, ast.Expr) {
	if value, literal := nameLiteralString(expr); literal {
		commit, ref, ok := strings.Cut(value, ":")
		if !ok {
			return nil, nil
		}
		return &ast.BasicLit{Kind: token.STRING, Value: strconv.Quote(commit)},
			&ast.BasicLit{Kind: token.STRING, Value: strconv.Quote(ref)}
	}
	commit, separator, ref := nameGitConcat(expr)
	if nameSettingKey(separator) != ":" {
		return nil, nil
	}
	return commit, ref
}

// Go parses a chain of three string operands as (first + second) + third.
func nameGitConcat(expr ast.Expr) (ast.Expr, ast.Expr, ast.Expr) {
	outer, ok := ast.Unparen(expr).(*ast.BinaryExpr)
	if !ok || outer.Op != token.ADD {
		return nil, nil, nil
	}
	inner, ok := ast.Unparen(outer.X).(*ast.BinaryExpr)
	if !ok || inner.Op != token.ADD {
		return nil, nil, nil
	}
	return ast.Unparen(inner.X), ast.Unparen(inner.Y), ast.Unparen(outer.Y)
}

func (p nameGitPath) stableRef(expr ast.Expr) bool {
	if _, known := p.stringValue(expr); known {
		return true
	}
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return p.stableLocal(e, e) != nil
	case *ast.SelectorExpr:
		return p.fieldInitializer(e) != nil
	}
	return false
}

func (p nameGitPath) tagRef(expr ast.Expr) bool {
	if value, ok := p.stringValue(expr); ok {
		return nameGitTagName(value, false)
	}
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		if initial := nameGitLocalInitializer(e, p.stableLocal(e, e)); initial != nil {
			expr = initial
		}
	case *ast.SelectorExpr:
		if initial := p.fieldInitializer(e); initial != nil {
			expr = initial
		}
	}
	// A dynamic suffix remains part of the quoted Go argument, immediately
	// after a literal namespace prefix from the same reference expression.
	for {
		sum, ok := ast.Unparen(expr).(*ast.BinaryExpr)
		if !ok || sum.Op != token.ADD {
			prefix, ok := nameLiteralString(expr)
			return ok && nameGitTagName(prefix, true)
		}
		expr = sum.X
	}
}

func (p nameGitPath) stringValue(expr ast.Expr) (string, bool) {
	if literal, ok := nameLiteralString(expr); ok {
		return literal, true
	}
	if value := p.value(expr); value != nil && value.Kind() == constant.String {
		return constant.StringVal(value), true
	}
	return "", false
}

func nameGitTagName(ref string, prefix bool) bool {
	if !strings.HasPrefix(ref, "refs/tags/") || strings.ContainsAny(ref, "~^:?*[\\") ||
		strings.Contains(ref, "..") || strings.Contains(ref, "@{") ||
		strings.ContainsFunc(ref, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return false
	}
	if prefix {
		ref = strings.TrimSuffix(ref, "/")
	}
	for _, component := range strings.Split(ref, "/") {
		if component == "" || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return !strings.HasSuffix(ref, ".")
}

func (p nameGitPath) fieldInitializer(expr *ast.SelectorExpr) ast.Expr {
	id, ok := ast.Unparen(expr.X).(*ast.Ident)
	if !ok || id.Obj == nil {
		return nil
	}
	decl, ok := id.Obj.Decl.(*ast.AssignStmt)
	if !ok || decl.Tok != token.DEFINE || len(decl.Lhs) != 1 || len(decl.Rhs) != 1 ||
		!slices.Contains(p.fn.node.Body.List, ast.Stmt(decl)) || !namePointerResultStable(p.fn.node.Body, decl, expr, id.Obj) {
		return nil
	}
	literal, ok := ast.Unparen(decl.Rhs[0]).(*ast.CompositeLit)
	if !ok {
		return nil
	}
	// The struct must keep this field from its initializer until the push.
	for node := range ast.Preorder(p.fn.node.Body) {
		if node.Pos() < decl.End() || node.Pos() >= expr.Pos() {
			continue
		}
		switch n := node.(type) {
		case *ast.AssignStmt:
			if slices.ContainsFunc(n.Lhs, func(x ast.Expr) bool {
				return nameUsesObject(x, id.Obj) || nameGitSelectedField(x, id.Obj, expr.Sel.Name)
			}) {
				return nil
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND && nameGitSelectedField(n.X, id.Obj, expr.Sel.Name) {
				return nil
			}
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && nameUsesObject(sel.X, id.Obj) {
				s := p.typed
				if s == nil {
					return nil
				}
				callee := s.localFunction(sel)
				if callee.node == nil || callee.node.Recv == nil {
					return nil
				}
				if _, pointer := callee.node.Recv.List[0].Type.(*ast.StarExpr); pointer {
					return nil
				}
			}
		}
	}
	for _, element := range literal.Elts {
		if kv, ok := element.(*ast.KeyValueExpr); ok && nameIdentifier(kv.Key) == expr.Sel.Name {
			return kv.Value
		}
	}
	return nil
}

func nameGitSelectedField(expr ast.Expr, obj *ast.Object, field string) bool {
	sel, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	return ok && nameUsesObject(sel.X, obj) && sel.Sel.Name == field
}
