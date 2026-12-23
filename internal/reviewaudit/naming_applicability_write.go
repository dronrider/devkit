package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
)

type nameWriteScope struct {
	source  *nameStateSource
	funcs   map[types.Object]queryFunc
	active  map[*ast.BlockStmt]bool
	checked map[nameWriteCall]bool
}

type nameWriteCall struct {
	body     *ast.BlockStmt
	inputs   string
	receiver bool
}

type nameWriteBindings struct {
	input    map[types.Object]bool
	fresh    map[types.Object]*ast.BlockStmt
	closures map[types.Object]nameWriteClosures
}

type nameWriteClosures struct {
	block      *ast.BlockStmt
	candidates []*ast.FuncLit
}

func newNameWriteBindings() nameWriteBindings {
	return nameWriteBindings{
		input:    make(map[types.Object]bool),
		fresh:    make(map[types.Object]*ast.BlockStmt),
		closures: make(map[types.Object]nameWriteClosures),
	}
}

// A value parameter can contain a reference. Whether a particular assignment
// writes through it is decided from the full left-hand expression.
func checkNameExternalWrites(fn queryFunc, source *nameStateSource) error {
	scope := nameWriteScope{
		source:  source,
		funcs:   make(map[types.Object]queryFunc),
		active:  make(map[*ast.BlockStmt]bool),
		checked: make(map[nameWriteCall]bool),
	}
	for file, tree := range source.files {
		for _, declaration := range tree.Decls {
			if defined, ok := declaration.(*ast.FuncDecl); ok && defined.Body != nil {
				if object := source.Defs[defined.Name]; object != nil {
					scope.funcs[object] = queryFunc{file: file.file, base: file.base, node: defined}
				}
			}
		}
	}
	bindings := newNameWriteBindings()
	for _, fields := range []*ast.FieldList{fn.node.Recv, fn.node.Type.Params} {
		scope.bindArguments(bindings, fields, nil)
	}
	return scope.check(fn, fn.node.Body, bindings, nil)
}

// With no arguments, fields describe the inputs of the function under review.
// Unnamed parameters still occupy a slot in a call's argument list.
func (s *nameWriteScope) bindArguments(bindings nameWriteBindings, fields *ast.FieldList, args []bool) {
	if fields == nil {
		return
	}
	slot := 0
	for _, field := range fields.List {
		for _, name := range field.Names {
			if variable := s.source.Defs[name]; variable != nil {
				bindings.input[variable] = args == nil || slot < len(args) && args[slot]
			}
			slot++
		}
		if len(field.Names) == 0 {
			slot++
		}
	}
}

func (s *nameWriteScope) check(fn queryFunc, body *ast.BlockStmt, bindings nameWriteBindings, ancestors []ast.Node) error {
	if s.active[body] {
		return nil
	}
	s.active[body] = true
	defer delete(s.active, body)
	jumps := nameWriteJumps(body)
	var issue error
	parents := slices.Clone(ancestors)
	ast.Inspect(body, func(node ast.Node) bool {
		if _, closure := node.(*ast.FuncLit); closure || issue != nil {
			return false
		}
		if node == nil {
			last := parents[len(parents)-1]
			parents = parents[:len(parents)-1]
			// Go evaluates the locations of the left-hand operands and
			// the right-hand values before any rebinding takes effect.
			switch assignment := last.(type) {
			case *ast.AssignStmt:
				fresh := !nameWriteJumpBypasses(jumps, assignment) && nameWriteDirectStatement(assignment, parents)
				s.bind(bindings, assignment.Lhs, assignment.Rhs, parents, fresh)
			case *ast.ValueSpec:
				var names []ast.Expr
				for _, name := range assignment.Names {
					names = append(names, name)
				}
				s.bind(bindings, names, assignment.Values, parents, !nameWriteJumpBypasses(jumps, assignment))
			case *ast.CallExpr:
				issue = s.checkCall(fn, assignment, bindings, parents)
			}
			return true
		}
		targets := nameWriteTargets(node)
		_, called := node.(*ast.CallExpr)
		for _, target := range targets {
			variable := s.variable(target)
			if variable == nil {
				continue
			}
			writesThroughPointer := called || s.writeThroughReference(target)
			if namePackageVariable(variable) || writesThroughPointer && s.external(bindings, variable, parents) {
				at := nameRef(fn, s.source.fset.Position(target.Pos()).Line)
				issue = fmt.Errorf("not_applicable запрещён: изменение состояния %s в %s; заполните write_evidence", variable.Name(), at)
				return false
			}
		}
		if _, loop := node.(*ast.RangeStmt); loop {
			s.bind(bindings, targets, nil, parents, false)
		}
		parents = append(parents, node)
		return true
	})
	return issue
}

type nameWriteJump struct {
	from, to token.Pos
}

func nameWriteJumps(body *ast.BlockStmt) []nameWriteJump {
	labels := make(map[string]token.Pos)
	var branches []*ast.BranchStmt
	ast.Inspect(body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.LabeledStmt:
			labels[node.Label.Name] = node.Pos()
		case *ast.BranchStmt:
			if node.Tok == token.GOTO && node.Label != nil {
				branches = append(branches, node)
			}
		}
		return true
	})
	var jumps []nameWriteJump
	for _, branch := range branches {
		jumps = append(jumps, nameWriteJump{from: branch.Pos(), to: labels[branch.Label.Name]})
	}
	return jumps
}

func nameWriteJumpBypasses(jumps []nameWriteJump, assignment ast.Node) bool {
	return slices.ContainsFunc(jumps, func(jump nameWriteJump) bool {
		return jump.from < assignment.Pos() && jump.to >= assignment.End()
	})
}

func nameWriteBlock(parents []ast.Node) *ast.BlockStmt {
	for i := len(parents) - 1; i >= 0; i-- {
		if block, ok := parents[i].(*ast.BlockStmt); ok {
			return block
		}
	}
	return nil
}

func nameWriteDirectStatement(statement ast.Stmt, parents []ast.Node) bool {
	if len(parents) == 0 {
		return false
	}
	block, ok := parents[len(parents)-1].(*ast.BlockStmt)
	return ok && slices.Contains(block.List, statement)
}

func (s *nameWriteScope) bind(bindings nameWriteBindings, lhs, rhs []ast.Expr, parents []ast.Node, trackFresh bool) {
	type binding struct {
		variable types.Object
		external bool
		local    *ast.BlockStmt
		closure  *ast.FuncLit
	}
	var changes []binding
	block := nameWriteBlock(parents)
	for i, target := range lhs {
		id, ok := ast.Unparen(target).(*ast.Ident)
		if !ok {
			continue
		}
		variable := s.source.ObjectOf(id)
		if _, ok := variable.(*types.Var); !ok {
			continue
		}
		change := binding{variable: variable, external: bindings.input[variable]}
		if len(lhs) == len(rhs) {
			value := ast.Unparen(rhs[i])
			change.closure, _ = value.(*ast.FuncLit)
			// Keep possible incoming provenance if the new value is opaque.
			change.external = change.external || s.external(bindings, s.variable(value), parents)
			if trackFresh && s.freshValue(bindings, value, parents) {
				change.local = block
			}
		}
		changes = append(changes, change)
	}
	for _, change := range changes {
		bindings.input[change.variable] = change.external
		bindings.fresh[change.variable] = change.local
		known := bindings.closures[change.variable]
		if known.block == nil || trackFresh && block == known.block {
			known = nameWriteClosures{block: block}
		}
		if change.closure != nil && !slices.Contains(known.candidates, change.closure) {
			known.candidates = append(slices.Clone(known.candidates), change.closure)
		}
		bindings.closures[change.variable] = known
	}
}

func (s *nameWriteScope) freshValue(bindings nameWriteBindings, expr ast.Expr, parents []ast.Node) bool {
	switch value := expr.(type) {
	case *ast.UnaryExpr:
		if value.Op == token.AND {
			switch address := ast.Unparen(value.X).(type) {
			case *ast.CompositeLit:
				return true
			case *ast.Ident:
				variable := s.variable(address)
				return variable != nil && !namePackageVariable(variable) && nameWriteValueWithoutReferences(variable.Type())
			}
		}
	case *ast.CallExpr:
		if name, ok := value.Fun.(*ast.Ident); ok && (name.Name == "new" || name.Name == "make") {
			_, builtin := s.source.ObjectOf(name).(*types.Builtin)
			return builtin
		}
	case *ast.Ident:
		return nameWriteFresh(bindings, s.variable(value), parents)
	}
	return false
}

func (s *nameWriteScope) checkCall(fn queryFunc, call *ast.CallExpr, bindings nameWriteBindings, parents []ast.Node) error {
	argScope := parents
	if len(parents) > 0 && nameDelayedCall(parents[len(parents)-1]) {
		argScope = parents[:len(parents)-1]
	}
	args := make([]bool, len(call.Args))
	for i, arg := range call.Args {
		variable := s.variable(arg)
		if address, ok := ast.Unparen(arg).(*ast.UnaryExpr); ok && address.Op == token.AND {
			if _, id := ast.Unparen(address.X).(*ast.Ident); id &&
				variable != nil && !namePackageVariable(variable) && nameWriteValueWithoutReferences(variable.Type()) {
				continue
			}
		}
		args[i] = s.external(bindings, variable, argScope)
	}
	var object types.Object
	var receiver bool
	var closures []*ast.FuncLit
	switch called := ast.Unparen(call.Fun).(type) {
	case *ast.FuncLit:
		closures = []*ast.FuncLit{called}
	case *ast.Ident:
		object = s.source.ObjectOf(called)
		closures = bindings.closures[object].candidates
	case *ast.SelectorExpr:
		if method := s.source.Selections[called]; method != nil && method.Kind() == types.MethodVal {
			object = method.Obj()
			receiver = s.external(bindings, s.variable(called.X), argScope)
		}
	}
	for _, closure := range closures {
		captured := bindings
		if len(argScope) < len(parents) || len(closures) > 1 {
			// A delayed or conditional call cannot establish the caller's
			// binding on the current control-flow path.
			captured = nameWriteBindings{input: maps.Clone(bindings.input), fresh: maps.Clone(bindings.fresh), closures: maps.Clone(bindings.closures)}
		}
		s.bindArguments(captured, closure.Type.Params, args)
		if err := s.check(fn, closure.Body, captured, parents); err != nil {
			return err
		}
	}
	if callee, known := s.funcs[object]; known {
		key := nameWriteCall{body: callee.node.Body, inputs: fmt.Sprint(args), receiver: receiver}
		if s.checked[key] {
			return nil
		}
		s.checked[key] = true
		inputs := newNameWriteBindings()
		s.bindArguments(inputs, callee.node.Recv, []bool{receiver})
		s.bindArguments(inputs, callee.node.Type.Params, args)
		return s.check(callee, callee.node.Body, inputs, nil)
	}
	return nil
}

func nameWriteValueWithoutReferences(kind types.Type) bool {
	switch value := kind.Underlying().(type) {
	case *types.Basic:
		return value.Kind() != types.Invalid && value.Kind() != types.UnsafePointer
	case *types.Array:
		return nameWriteValueWithoutReferences(value.Elem())
	case *types.Struct:
		for field := range value.Fields() {
			if !nameWriteValueWithoutReferences(field.Type()) {
				return false
			}
		}
		return true
	}
	return false
}

func nameDelayedCall(node ast.Node) bool {
	switch node.(type) {
	case *ast.DeferStmt, *ast.GoStmt:
		return true
	}
	return false
}

func (s *nameWriteScope) variable(expr ast.Expr) *types.Var {
	if address, ok := ast.Unparen(expr).(*ast.UnaryExpr); ok && address.Op == token.AND {
		expr = address.X
	}
	if id := nameWriteRoot(expr); id != nil {
		variable, _ := s.source.ObjectOf(id).(*types.Var)
		return variable
	}
	return nil
}

func namePackageVariable(variable *types.Var) bool {
	return variable != nil && variable.Pkg() != nil && variable.Parent() == variable.Pkg().Scope()
}

func (s *nameWriteScope) external(bindings nameWriteBindings, variable *types.Var, parents []ast.Node) bool {
	return namePackageVariable(variable) || variable != nil && bindings.input[variable] && !nameWriteFresh(bindings, variable, parents)
}

func nameWriteFresh(bindings nameWriteBindings, variable *types.Var, parents []ast.Node) bool {
	block := bindings.fresh[variable]
	return block != nil && slices.Contains(parents, ast.Node(block)) && !slices.ContainsFunc(parents, nameDelayedCall)
}

func (s *nameWriteScope) writeThroughReference(expr ast.Expr) bool {
	switch operand := ast.Unparen(expr).(type) {
	case *ast.StarExpr:
		return true
	case *ast.SelectorExpr:
		if kind := s.source.TypeOf(operand.X); kind != nil {
			if _, pointer := kind.Underlying().(*types.Pointer); pointer {
				return true
			}
		}
		return s.writeThroughReference(operand.X)
	case *ast.IndexExpr:
		if kind := s.source.TypeOf(operand.X); kind != nil {
			switch kind.Underlying().(type) {
			case *types.Pointer, *types.Map, *types.Slice:
				return true
			}
		}
		return s.writeThroughReference(operand.X)
	}
	return false
}
