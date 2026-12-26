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
	results map[nameWriteCall]map[int]bool
}

type nameWriteCall struct {
	body     *ast.BlockStmt
	inputs   string
	receiver bool
	spread   bool
}

type nameWriteBindings struct {
	input               map[types.Object]bool
	fresh               map[types.Object]*ast.BlockStmt
	callables           map[types.Object]nameWriteCallables
	localVariadicSlices map[types.Object]bool
	// Each invocation accumulates possible external references by result slot.
	results  *ast.FieldList
	returned map[int]bool
	calls    map[*ast.CallExpr]map[int]bool
}

type nameWriteCallables struct {
	block      *ast.BlockStmt
	candidates []nameWriteCallable
}

type nameWriteCallable struct {
	closure  *ast.FuncLit
	callee   types.Object
	unbound  bool
	receiver bool
}

type nameWriteDelayedClosure struct {
	closure   *ast.FuncLit
	arguments []bool
	parents   []ast.Node
	spread    bool
}

func newNameWriteBindings() nameWriteBindings {
	return nameWriteBindings{
		input:               make(map[types.Object]bool),
		fresh:               make(map[types.Object]*ast.BlockStmt),
		callables:           make(map[types.Object]nameWriteCallables),
		localVariadicSlices: make(map[types.Object]bool),
		returned:            make(map[int]bool),
		calls:               make(map[*ast.CallExpr]map[int]bool),
	}
}

func (b nameWriteBindings) clone() nameWriteBindings {
	return nameWriteBindings{
		input:               maps.Clone(b.input),
		fresh:               maps.Clone(b.fresh),
		callables:           maps.Clone(b.callables),
		localVariadicSlices: maps.Clone(b.localVariadicSlices),
		results:             b.results,
		returned:            b.returned,
		calls:               b.calls,
	}
}

// A loop can be skipped or entered again. Keep an external source or
// callable from either path and require freshness on both paths.
func (b nameWriteBindings) join(other nameWriteBindings) bool {
	changed := false
	for variable, external := range other.input {
		if external && !b.input[variable] {
			b.input[variable], changed = true, true
		}
	}
	for variable, block := range b.fresh {
		if block != other.fresh[variable] {
			delete(b.fresh, variable)
			changed = true
		}
	}
	for variable := range b.localVariadicSlices {
		if !other.localVariadicSlices[variable] {
			delete(b.localVariadicSlices, variable)
			changed = true
		}
	}
	for variable, callables := range other.callables {
		known := b.callables[variable]
		for _, candidate := range callables.candidates {
			if !slices.Contains(known.candidates, candidate) {
				if known.block == nil {
					known.block = callables.block
				}
				known.candidates = append(slices.Clone(known.candidates), candidate)
				changed = true
			}
		}
		b.callables[variable] = known
	}
	return changed
}

func (b nameWriteBindings) restore(entry nameWriteBindings) {
	clear(b.input)
	maps.Copy(b.input, entry.input)
	clear(b.fresh)
	maps.Copy(b.fresh, entry.fresh)
	clear(b.callables)
	maps.Copy(b.callables, entry.callables)
	clear(b.localVariadicSlices)
	maps.Copy(b.localVariadicSlices, entry.localVariadicSlices)
}

func (b nameWriteBindings) isLocalVariadicSlot(variable *types.Var, target ast.Expr) bool {
	if !b.localVariadicSlices[variable] {
		return false
	}
	index, ok := ast.Unparen(target).(*ast.IndexExpr)
	if !ok {
		return false
	}
	_, ok = ast.Unparen(index.X).(*ast.Ident)
	return ok
}

// A value parameter can contain a reference. Whether a particular assignment
// writes through it is decided from the full left-hand expression.
func checkNameExternalWrites(fn queryFunc, source *nameStateSource) error {
	scope := nameWriteScope{
		source:  source,
		funcs:   make(map[types.Object]queryFunc),
		active:  make(map[*ast.BlockStmt]bool),
		checked: make(map[nameWriteCall]bool),
		results: make(map[nameWriteCall]map[int]bool),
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
		scope.bindArguments(bindings, fields, nil, false)
	}
	bindings.results = fn.node.Type.Results
	return scope.check(fn, fn.node.Body, bindings, nil)
}

// A nil argument slice describes the inputs of the function under review.
// Unnamed parameters still occupy a slot in a call's argument list.
func (s *nameWriteScope) bindArguments(bindings nameWriteBindings, fields *ast.FieldList, args []bool, spread bool) {
	if fields == nil {
		return
	}
	slot := 0
	for _, field := range fields.List {
		_, variadic := field.Type.(*ast.Ellipsis)
		for _, name := range field.Names {
			if variable := s.source.Defs[name]; variable != nil {
				external := args == nil
				if slot < len(args) {
					external = args[slot]
					if variadic {
						external = slices.Contains(args[slot:], true)
					}
				}
				bindings.input[variable] = external
				if variadic {
					// The synthesized slice has local slots; its elements
					// can still refer to storage owned by the caller.
					if args != nil && !spread {
						bindings.localVariadicSlices[variable] = true
					} else {
						delete(bindings.localVariadicSlices, variable)
					}
				}
			}
			slot++
		}
		if len(field.Names) == 0 {
			slot++
		}
	}
}

// check scans a block for external writes and updates bindings as assignments
// and local closures change the provenance of its variables.
func (s *nameWriteScope) check(fn queryFunc, body *ast.BlockStmt, bindings nameWriteBindings, ancestors []ast.Node) error {
	if s.active[body] {
		return nil
	}
	s.active[body] = true
	defer delete(s.active, body)
	jumps := nameWriteJumps(body)
	var issue error
	var delayed []nameWriteDelayedClosure
	parents := slices.Clone(ancestors)
	checkTargets := func(targets []ast.Expr, called bool) {
		for _, target := range targets {
			variable := s.variable(target)
			if variable == nil || !called && bindings.isLocalVariadicSlot(variable, target) {
				continue
			}
			writesThroughPointer := called || s.writeThroughReference(target)
			if namePackageVariable(variable) || writesThroughPointer && nameWriteExternal(bindings, variable, parents) {
				at := nameRef(fn, s.source.fset.Position(target.Pos()).Line)
				issue = fmt.Errorf("not_applicable запрещён: изменение состояния %s в %s; заполните write_evidence", variable.Name(), at)
				return
			}
		}
	}
	var visit func(ast.Node) bool
	walk := func(node ast.Node) {
		if node != nil {
			ast.Inspect(node, visit)
		}
	}
	repeat := func(iteration func()) {
		entry := bindings.clone()
		for issue == nil {
			iteration()
			changed := entry.join(bindings)
			bindings.restore(entry)
			if !changed {
				break
			}
		}
	}
	visit = func(node ast.Node) bool {
		if _, closure := node.(*ast.FuncLit); closure || issue != nil {
			return false
		}
		if node == nil {
			last := parents[len(parents)-1]
			parents = parents[:len(parents)-1]
			// Go evaluates the locations of the left-hand operands and
			// the right-hand values before any rebinding takes effect.
			for _, target := range nameWriteTargets(last) {
				if target == nil || s.variable(target) != nil {
					continue
				}
				_, called := last.(*ast.CallExpr)
				if !called && !s.writeThroughReference(target) {
					continue
				}
			root:
				for {
					switch x := ast.Unparen(target).(type) {
					case *ast.StarExpr:
						target = x.X
					case *ast.SelectorExpr:
						target = x.X
					case *ast.IndexExpr:
						target = x.X
					default:
						break root
					}
				}
				if s.externalValue(bindings, target, parents) {
					issue = fmt.Errorf("not_applicable запрещён: изменение состояния через результат вызова в %s", nameRef(fn, s.source.fset.Position(target.Pos()).Line))
					return false
				}
			}
			switch assignment := last.(type) {
			case *ast.ReturnStmt:
				if len(assignment.Results) == 0 && bindings.results != nil {
					slot := 0
					for _, field := range bindings.results.List {
						for _, name := range field.Names {
							if s.externalValue(bindings, name, parents) {
								bindings.returned[slot] = true
							}
							slot++
						}
					}
				}
				for slot, value := range assignment.Results {
					if call, ok := ast.Unparen(value).(*ast.CallExpr); ok && len(assignment.Results) == 1 {
						maps.Copy(bindings.returned, bindings.calls[call])
					} else if s.externalValue(bindings, value, parents) {
						bindings.returned[slot] = true
					}
				}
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
				issue = s.checkCall(fn, assignment, bindings, parents, &delayed)
			}
			return true
		}
		if address, ok := node.(*ast.UnaryExpr); ok && address.Op == token.AND {
			if id, ok := ast.Unparen(address.X).(*ast.Ident); ok {
				// The slice variable can now be rebound through its address.
				delete(bindings.localVariadicSlices, s.source.ObjectOf(id))
			}
		}
		targets := nameWriteTargets(node)
		_, called := node.(*ast.CallExpr)
		if _, isRange := node.(*ast.RangeStmt); !isRange {
			checkTargets(targets, called)
		}
		if issue != nil {
			return false
		}
		parents = append(parents, node)
		switch loop := node.(type) {
		case *ast.ForStmt:
			walk(loop.Init)
			repeat(func() {
				walk(loop.Cond)
				walk(loop.Body)
				walk(loop.Post)
			})
		case *ast.RangeStmt:
			walk(loop.X)
			// Read the possible source of the range values before rebinding them.
			incoming := s.externalValue(bindings, loop.X, parents)
			repeat(func() {
				walk(loop.Key)
				walk(loop.Value)
				checkTargets(targets, false)
				ranged := []ast.Expr{loop.Key, loop.Value}
				s.bind(bindings, ranged, nil, parents, false)
				if incoming {
					for _, operand := range ranged {
						if id, ok := operand.(*ast.Ident); ok {
							variable := s.variable(id)
							if variable != nil && !nameWriteValueWithoutReferences(variable.Type()) {
								bindings.input[variable] = true
							}
						}
					}
				}
				walk(loop.Body)
			})
		default:
			return true
		}
		parents = parents[:len(parents)-1]
		return false
	}
	walk(body)
	if issue != nil {
		return issue
	}
	// Arguments to defer and go are evaluated at the call site. An outer
	// variable captured by a closure may be rebound before the body runs.
	for changed := true; changed; {
		changed = false
		for _, call := range slices.Backward(delayed) {
			captured := bindings.clone()
			captured.results = call.closure.Type.Results
			captured.returned = make(map[int]bool)
			s.bindArguments(captured, call.closure.Type.Params, call.arguments, call.spread)
			if err := s.check(fn, call.closure.Body, captured, call.parents); err != nil {
				return err
			}
			changed = bindings.join(captured) || changed
		}
	}
	return nil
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
		variable  types.Object
		external  bool
		local     *ast.BlockStmt
		callables []nameWriteCallable
	}
	var changes []binding
	var externalElements []*types.Var
	block := nameWriteBlock(parents)
	for i, target := range lhs {
		id, ok := ast.Unparen(target).(*ast.Ident)
		if !ok {
			variable := s.variable(target)
			if bindings.isLocalVariadicSlot(variable, target) &&
				(len(lhs) != len(rhs) || s.externalValue(bindings, rhs[i], parents)) {
				externalElements = append(externalElements, variable)
			}
			continue
		}
		variable := s.source.ObjectOf(id)
		if _, ok := variable.(*types.Var); !ok {
			continue
		}
		change := binding{variable: variable, external: bindings.input[variable]}
		if len(lhs) == len(rhs) {
			value := ast.Unparen(rhs[i])
			change.callables = s.callables(bindings, value, parents)
			// Keep possible incoming provenance if the new value is opaque.
			incoming := s.externalValue(bindings, value, parents)
			change.external = change.external || incoming
			if trackFresh && !incoming && s.freshValue(bindings, value, parents) {
				change.local = block
			}
		}
		if len(rhs) == 1 && len(lhs) > 1 {
			if call, ok := ast.Unparen(rhs[0]).(*ast.CallExpr); ok && bindings.calls[call][i] {
				change.external = true
			}
		}
		changes = append(changes, change)
	}
	for _, change := range changes {
		bindings.input[change.variable] = change.external
		bindings.fresh[change.variable] = change.local
		delete(bindings.localVariadicSlices, change.variable)
		known := bindings.callables[change.variable]
		if known.block == nil || trackFresh && block == known.block {
			known = nameWriteCallables{block: block}
		}
		for _, candidate := range change.callables {
			if !slices.Contains(known.candidates, candidate) {
				known.candidates = append(slices.Clone(known.candidates), candidate)
			}
		}
		bindings.callables[change.variable] = known
	}
	for _, variable := range externalElements {
		// Replacing a local slot can introduce a reference to caller storage.
		bindings.input[variable] = true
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

// checkCall checks callees in the current bindings and queues deferred
// closures for checking with their captured state.
func (s *nameWriteScope) checkCall(fn queryFunc, call *ast.CallExpr, bindings nameWriteBindings, parents []ast.Node, delayed *[]nameWriteDelayedClosure) error {
	argScope := parents
	if len(parents) > 0 && nameDelayedCall(parents[len(parents)-1]) {
		argScope = parents[:len(parents)-1]
	}
	args := make([]bool, len(call.Args))
	spread := call.Ellipsis.IsValid()
	for i, arg := range call.Args {
		args[i] = s.externalValue(bindings, arg, argScope)
	}
	callables := s.callables(bindings, call.Fun, argScope)
	outputs := make(map[int]bool)
	bindings.calls[call] = outputs
	if len(args) == 1 && s.source.Types[call.Fun].IsType() {
		if args[0] && !nameWriteValueWithoutReferences(s.source.TypeOf(call)) {
			outputs[0] = true
		}
		return nil
	}
	var entry nameWriteBindings
	if len(callables) > 1 && len(argScope) == len(parents) {
		entry = bindings.clone()
	}
	for _, callable := range callables {
		if callable.closure == nil {
			inputs := args
			if callable.unbound {
				if len(args) == 0 {
					continue
				}
				callable.receiver, inputs = args[0], args[1:]
			}
			if err := s.checkNamedCall(callable, inputs, spread, outputs); err != nil {
				return err
			}
			continue
		}
		if len(argScope) < len(parents) {
			*delayed = append(*delayed, nameWriteDelayedClosure{
				closure: callable.closure, arguments: args, parents: slices.Clone(parents), spread: spread,
			})
			continue
		}
		captured := bindings
		if len(callables) > 1 {
			// Each alternative starts before the call. Its effect can still
			// change a binding used after the call.
			captured = entry.clone()
		}
		captured.results = callable.closure.Type.Results
		captured.returned = outputs
		s.bindArguments(captured, callable.closure.Type.Params, args, spread)
		if err := s.check(fn, callable.closure.Body, captured, parents); err != nil {
			return err
		}
		if len(callables) > 1 {
			bindings.join(captured)
		}
	}
	return nil
}

func (s *nameWriteScope) callables(bindings nameWriteBindings, expr ast.Expr, parents []ast.Node) []nameWriteCallable {
	switch value := ast.Unparen(expr).(type) {
	case *ast.FuncLit:
		return []nameWriteCallable{{closure: value}}
	case *ast.Ident:
		object := s.source.ObjectOf(value)
		if _, known := s.funcs[object]; known {
			return []nameWriteCallable{{callee: object}}
		}
		return bindings.callables[object].candidates
	case *ast.SelectorExpr:
		if method := s.source.Selections[value]; method != nil && (method.Kind() == types.MethodVal || method.Kind() == types.MethodExpr) {
			if _, known := s.funcs[method.Obj()]; known {
				return []nameWriteCallable{{callee: method.Obj(), unbound: method.Kind() == types.MethodExpr, receiver: s.externalValue(bindings, value.X, parents)}}
			}
		}
	}
	return nil
}

func (s *nameWriteScope) checkNamedCall(callable nameWriteCallable, args []bool, spread bool, outputs map[int]bool) error {
	callee := s.funcs[callable.callee]
	key := nameWriteCall{body: callee.node.Body, inputs: fmt.Sprint(args), receiver: callable.receiver, spread: spread}
	if s.active[callee.node.Body] {
		// A recursive call may return any of its reference-bearing inputs.
		if callable.receiver || slices.Contains(args, true) {
			if signature, ok := callable.callee.Type().(*types.Signature); ok {
				for i := range signature.Results().Len() {
					if !nameWriteValueWithoutReferences(signature.Results().At(i).Type()) {
						outputs[i] = true
					}
				}
			}
		}
		return nil
	}
	if s.checked[key] {
		maps.Copy(outputs, s.results[key])
		return nil
	}
	s.checked[key] = true
	inputs := newNameWriteBindings()
	inputs.results = callee.node.Type.Results
	s.bindArguments(inputs, callee.node.Recv, []bool{callable.receiver}, false)
	s.bindArguments(inputs, callee.node.Type.Params, args, spread)
	if err := s.check(callee, callee.node.Body, inputs, nil); err != nil {
		return err
	}
	s.results[key] = inputs.returned
	maps.Copy(outputs, inputs.returned)
	return nil
}

func nameWriteValueWithoutReferences(kind types.Type) bool {
	if kind == nil {
		return false
	}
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

func nameWriteExternal(bindings nameWriteBindings, variable *types.Var, parents []ast.Node) bool {
	return namePackageVariable(variable) || variable != nil && bindings.input[variable] && !nameWriteFresh(bindings, variable, parents)
}

// A new aggregate can still carry references to storage supplied by a caller.
func (s *nameWriteScope) externalValue(bindings nameWriteBindings, expr ast.Expr, parents []ast.Node) bool {
	expr = ast.Unparen(expr)
	switch value := expr.(type) {
	case *ast.CallExpr:
		return bindings.calls[value][0]
	case *ast.SliceExpr:
		return s.externalValue(bindings, value.X, parents)
	case *ast.SelectorExpr:
		return !nameWriteValueWithoutReferences(s.source.TypeOf(expr)) && s.externalValue(bindings, value.X, parents)
	case *ast.IndexExpr:
		return !nameWriteValueWithoutReferences(s.source.TypeOf(expr)) && s.externalValue(bindings, value.X, parents)
	case *ast.StarExpr:
		return !nameWriteValueWithoutReferences(s.source.TypeOf(expr)) && s.externalValue(bindings, value.X, parents)
	case *ast.TypeAssertExpr:
		return !nameWriteValueWithoutReferences(s.source.TypeOf(expr)) && s.externalValue(bindings, value.X, parents)
	case *ast.UnaryExpr:
		if value.Op == token.AND {
			target := ast.Unparen(value.X)
			if _, literal := target.(*ast.CompositeLit); literal {
				return s.externalValue(bindings, target, parents)
			}
			variable := s.variable(target)
			if _, id := target.(*ast.Ident); id && variable != nil &&
				!namePackageVariable(variable) && nameWriteValueWithoutReferences(variable.Type()) {
				return false
			}
			return nameWriteExternal(bindings, variable, parents)
		}
	case *ast.CompositeLit:
		return slices.ContainsFunc(value.Elts, func(element ast.Expr) bool {
			if entry, keyed := element.(*ast.KeyValueExpr); keyed {
				return s.externalValue(bindings, entry.Key, parents) || s.externalValue(bindings, entry.Value, parents)
			}
			return s.externalValue(bindings, element, parents)
		})
	}
	kind := s.source.TypeOf(expr)
	return (kind == nil || !nameWriteValueWithoutReferences(kind)) && nameWriteExternal(bindings, s.variable(expr), parents)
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
		if selection := s.source.Selections[operand]; selection != nil && selection.Indirect() {
			return true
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
