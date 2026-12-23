package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

func checkNameObjectNoResult(e Evidence, declaration string, source *evidenceSource) error {
	g := newQueryGoSource(source)
	symbol := nameObjectSymbol(e.Object)
	fn, err := g.nameProofFunction(declaration, symbol)
	if err != nil || symbol != "" && fn.node.Name.Name != symbol || fn.node.Type.Results == nil {
		return nil
	}
	typed, err := g.nameStateSource(fn)
	if err != nil {
		return err
	}
	errorContract := types.Universe.Lookup("error").Type().Underlying().(*types.Interface)
	for _, field := range fn.node.Type.Results.List {
		result := typed.TypeOf(field.Type)
		if result == nil || !types.Implements(result, errorContract) {
			return fmt.Errorf("not_applicable запрещён: %s объявляет возвращаемое значение на %s; сопоставьте его с использованием",
				fn.node.Name.Name, declaration)
		}
	}
	return nil
}

// Check writes through incoming references and package variables. Local
// construction and rebinding a parameter leave the caller's storage intact.
func checkNameExternalWrites(fn queryFunc, source *nameStateSource) error {
	freshInputs := make(map[types.Object]bool)
	for _, fields := range []*ast.FieldList{fn.node.Recv, fn.node.Type.Params} {
		if fields == nil {
			continue
		}
		for _, field := range fields.List {
			for _, name := range field.Names {
				input := source.Defs[name]
				if input == nil {
					continue
				}
				switch input.Type().Underlying().(type) {
				case *types.Pointer, *types.Map, *types.Slice:
					freshInputs[input] = false
				}
			}
		}
	}
	var issue error
	ast.Inspect(fn.node.Body, func(node ast.Node) bool {
		if _, closure := node.(*ast.FuncLit); closure || issue != nil {
			return false
		}
		for _, target := range nameWriteTargets(node) {
			root := nameWriteRoot(target)
			if root == nil {
				continue
			}
			variable, ok := source.ObjectOf(root).(*types.Var)
			if !ok {
				continue
			}
			global := variable.Pkg() != nil && variable.Parent() == variable.Pkg().Scope()
			_, direct := ast.Unparen(target).(*ast.Ident)
			_, builtin := node.(*ast.CallExpr)
			fresh, incoming := freshInputs[variable]
			if global || incoming && !fresh && (!direct || builtin) {
				at := nameRef(fn, source.fset.Position(target.Pos()).Line)
				issue = fmt.Errorf("not_applicable запрещён: изменение состояния %s в %s; заполните write_evidence", root.Name, at)
				return false
			}
			if incoming && direct && !builtin {
				freshInputs[variable] = nameReplacesWithFreshPointer(fn.node.Body, node, target)
			}
		}
		return true
	})
	return issue
}

func nameReplacesWithFreshPointer(body *ast.BlockStmt, node ast.Node, target ast.Expr) bool {
	assign, ok := node.(*ast.AssignStmt)
	if !ok || len(assign.Lhs) != len(assign.Rhs) || !slices.Contains(body.List, ast.Stmt(assign)) {
		return false
	}
	value := assign.Rhs[slices.Index(assign.Lhs, target)]
	address, ok := ast.Unparen(value).(*ast.UnaryExpr)
	if !ok || address.Op != token.AND {
		return false
	}
	_, literal := ast.Unparen(address.X).(*ast.CompositeLit)
	return literal
}

func checkNameObjectNoWrites(e Evidence, declaration string, words []string, source *evidenceSource) error {
	g := newQueryGoSource(source)
	symbol := nameObjectSymbol(e.Object)
	if parameter, err := g.checkNameParameter(declaration, symbol); parameter || err != nil {
		if err == nil && e.ObjectComparison != nil && !slices.Equal(e.ObjectComparison.Expected, expectedNameWords(words)) {
			return fmt.Errorf("expected: сохраните полный список %q", strings.Join(expectedNameWords(words), " "))
		}
		return err
	}
	fn, err := g.nameProofFunction(declaration, symbol)
	if err != nil || symbol != "" && fn.node.Name.Name != symbol {
		return nil
	}
	if _, err := g.declaration(declaration); err != nil && namesResultOrWrite("writes", identifierWords(symbol)) {
		return fmt.Errorf("not_applicable запрещён: имя замыкания %s обещает запись; сопоставьте её с кодом", symbol)
	}
	entries, err := os.ReadDir(filepath.Join(source.root, path.Dir(fn.file)))
	if err != nil {
		return err
	}
	rootTree, err := g.parseFile(fn.file, fn.base)
	if err != nil {
		return err
	}
	functions := map[string][]queryFunc{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		file := path.Join(path.Dir(fn.file), entry.Name())
		tree, err := g.parseFile(file, fn.base)
		if err != nil || tree.Name.Name != rootTree.Name.Name {
			continue
		}
		for _, d := range tree.Decls {
			if f, ok := d.(*ast.FuncDecl); ok && f.Body != nil {
				functions[f.Name.Name] = append(functions[f.Name.Name], queryFunc{file: file, base: fn.base, node: f})
			}
		}
	}
	type visitKey struct {
		node        *ast.FuncDecl
		stop        token.Pos
		gitBindings string
	}
	visited := map[visitKey]bool{}
	active := map[*ast.FuncDecl]int{}
	var visit func(nameGitPath, token.Pos) error
	visit = func(git nameGitPath, stop token.Pos) error {
		current := git.fn
		if active[current.node] != 0 {
			// Recursion may change an argument on every call. Check its
			// effects once with unknown arguments instead of enumerating them.
			git.bindings = nil
		}
		key := visitKey{current.node, stop, fmt.Sprint(git.bindings)}
		if visited[key] {
			return nil
		}
		visited[key] = true
		active[current.node]++
		defer func() { active[current.node]-- }()
		var issue error
		ast.PreorderStack(current.node.Body, nil, func(n ast.Node, parents []ast.Node) bool {
			if issue != nil {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok || stop.IsValid() && n.Pos() >= stop {
				return true
			}
			sel, selected := call.Fun.(*ast.SelectorExpr)
			if selected && (g.importPath(current, nameIdentifier(sel.X)) == "os" &&
				slices.Contains([]string{"WriteFile", "Create", "CreateTemp", "Mkdir", "MkdirAll", "Remove", "RemoveAll", "Rename"}, sel.Sel.Name) ||
				g.namePackageSelector(current, call.Fun, "os", "Link") ||
				g.namePossibleFileWrite(current, call, sel)) {
				operation := "достижимая запись"
				if sel.Sel.Name == "WriteString" {
					operation = "возможная запись"
				}
				issue = fmt.Errorf("not_applicable запрещён: %s %s в %s; заполните write_evidence и calls", operation, sel.Sel.Name, nameRef(current, g.fset.Position(call.Pos()).Line))
				return false
			}
			if g.namePackageSelector(current, call.Fun, "github.com/spf13/viper", "Set") {
				issue = fmt.Errorf("not_applicable запрещён: запись настройки в %s; укажите вызов и чтение ключа", nameRef(current, g.fset.Position(call.Pos()).Line))
				return false
			}
			if git.pushCommand(call) && !git.excluded(call, parents) {
				issue = fmt.Errorf("not_applicable запрещён: возможная запись git push в %s; заполните write_evidence и calls", nameRef(current, g.fset.Position(call.Pos()).Line))
				return false
			}
			for _, next := range functions[calledName(call.Fun)] {
				if (next.node.Recv != nil) != selected || g.receiver(current, next, call, "") != nil ||
					selected && git.otherMethod(sel, next) {
					continue
				}
				var cutoff token.Pos
				callback := nameCallbackGuard(next, call)
				if write := callback.argumentWrite(); write != nil {
					issue = fmt.Errorf("not_applicable запрещён: callback меняет переданное значение в %s",
						nameRef(current, g.fset.Position(write.Pos()).Line))
					return false
				}
				if callback.alwaysFalse() {
					cutoff = callback.guard.End()
				}
				child := git
				child.fn = next
				child.bindings = nil
				if git.resolves(call, next) {
					child = git.bind(next, call)
				}
				if issue = visit(child, cutoff); issue != nil {
					return false
				}
			}
			return true
		})
		return issue
	}
	typed, _ := g.nameStateSource(fn)
	if typed != nil {
		if err := checkNameExternalWrites(fn, typed); err != nil {
			return err
		}
	}
	return visit(nameGitPath{g: g, fn: fn, typed: typed}, token.NoPos)
}

func checkNameImplementation(contract, implementation string, source *evidenceSource) (string, error) {
	g := newQueryGoSource(source)
	fn, err := g.declaration(implementation)
	if err != nil {
		return "", err
	}
	file, line, base, err := evidenceLocation(contract)
	if err != nil {
		return "", err
	}
	tree, err := g.parseFile(file, base)
	if err != nil {
		return "", err
	}
	for n := range ast.Preorder(tree) {
		iface, ok := n.(*ast.InterfaceType)
		if !ok {
			continue
		}
		for _, field := range iface.Methods.List {
			signature, ok := field.Type.(*ast.FuncType)
			if !ok || len(field.Names) != 1 || g.fset.Position(field.Pos()).Line != line {
				continue
			}
			if base != fn.base || field.Names[0].Name != fn.node.Name.Name || fn.node.Recv == nil || !sameSignature(signature, fn.node.Type) {
				return "", fmt.Errorf("implementation: имя и сигнатура реализации должны соответствовать методу интерфейса той же ревизии")
			}
			return implementation, nil
		}
	}
	return "", fmt.Errorf("implementation: укажите объявление метода интерфейса")
}

func sameSignature(a, b *ast.FuncType) bool {
	types := func(fields *ast.FieldList) []string {
		var out []string
		if fields != nil {
			for _, field := range fields.List {
				for range max(1, len(field.Names)) {
					out = append(out, nameExpression(field.Type))
				}
			}
		}
		return out
	}
	return slices.Equal(types(a.Params), types(b.Params)) && slices.Equal(types(a.Results), types(b.Results))
}

func (g *queryGoSource) checkNameGuard(e Evidence, fn queryFunc, needed map[string]bool, before token.Pos, fact ReviewFact) error {
	for _, guard := range e.ObjectComparison.Proof.Guards {
		if guard.At != fact.Location {
			continue
		}
		call, err := g.nameCallExpression(fn, guard.At, guard.Expression)
		if err != nil {
			return err
		}
		direct := slices.ContainsFunc(fn.node.Body.List, func(stmt ast.Stmt) bool {
			expr, ok := stmt.(*ast.ExprStmt)
			return ok && expr.X == call && call.End() < before
		})
		if !direct {
			return fmt.Errorf("guards: проверка должна безусловно выполняться до возврата")
		}
		selector, selected := call.Fun.(*ast.SelectorExpr)
		if !selected || g.importPath(fn, nameIdentifier(selector.X)) != "github.com/stretchr/testify/require" || !slices.Contains([]string{"True", "Equal"}, selector.Sel.Name) {
			return fmt.Errorf("guards: требуется проверка, останавливающая тест при невыполнении условия")
		}
		if !nameExprIn(call, fact.Value) {
			return fmt.Errorf("guards: факт отсутствует в проверке")
		}
		for _, arg := range call.Args[1:] {
			dependencies := nameDependencies(fn, arg, call.Pos())
			for id := range dependencies {
				if needed[id] && id != "t" && g.importPath(fn, id) == "" {
					for n := range ast.Preorder(fn.node.Body) {
						if ret, ok := n.(*ast.ReturnStmt); ok && ret.End() == before && nameValueUnchangedWithin(fn.node.Body, call, ret, id) {
							return nil
						}
					}
				}
			}
		}
	}
	return fmt.Errorf("guards: нет связанной обязательной проверки")
}

// When a receiver is known, methods on unrelated types are not call edges.
// Unknown receivers still go through the existing conservative search.
func (p nameGitPath) otherMethod(sel *ast.SelectorExpr, next queryFunc) bool {
	if sel.Sel.Name == "Close" && p.g.nameOSFileReceiver(p.fn, sel.X) {
		return true
	}
	s := p.typed
	if s == nil {
		return false
	}
	resolved := s.localFunction(sel)
	return resolved.node != nil && resolved.node != next.node
}

func (g *queryGoSource) nameOSFileReceiver(fn queryFunc, expr ast.Expr) bool {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok || id.Obj == nil {
		return false
	}
	switch binding := id.Obj.Decl.(type) {
	case *ast.Field:
		return g.nameOSFileType(fn, binding.Type)
	case *ast.ValueSpec:
		return binding.Type != nil && g.nameOSFileType(fn, binding.Type)
	case *ast.AssignStmt:
		if binding.Tok != token.DEFINE || len(binding.Lhs) != 2 || !nameUsesObject(binding.Lhs[0], id.Obj) || len(binding.Rhs) != 1 {
			return false
		}
		if g.nameOpenFileBinding(fn, binding) != nil {
			return true
		}
		open, ok := ast.Unparen(binding.Rhs[0]).(*ast.CallExpr)
		return ok && len(open.Args) == 1 && g.namePackageSelector(fn, open.Fun, "os", "Open")
	}
	return false
}
