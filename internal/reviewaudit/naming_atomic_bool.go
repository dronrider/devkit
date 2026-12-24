package reviewaudit

import (
	"fmt"
	"go/ast"
)

func (g *queryGoSource) checkNameAtomicBool(e Evidence, writer queryFunc, store *ast.CallExpr) error {
	pair, write := e.ObjectComparison, e.WriteEvidence
	effect := pair.Proof.Effect
	if effect.OpenAt != "" || effect.Path != "" || effect.Status != "" {
		return fmt.Errorf("proof.effect: atomic_bool требует только вызовы Store и Load")
	}
	receiver := nameAtomicBoolReceiver(store, "Store", 1)
	if receiver == nil || receiver.Obj == nil || write.Target != receiver.Name || pair.Actual != receiver.Name ||
		!sameNameExpression(store.Args[0], write.Value) || !g.nameOperationReachable(writer, store) {
		return fmt.Errorf("proof.effect: укажите достижимый Store, его переменную в target и передаваемое значение в value")
	}
	flag, ok := ast.Unparen(store.Args[0]).(*ast.Ident)
	if !ok || flag.Obj != nil || (flag.Name != "true" && flag.Name != "false") || !g.nameUniverseIdentifier(writer, flag.Name) {
		return fmt.Errorf("proof.effect: для atomic_bool укажите логический литерал")
	}
	if !g.nameAtomicBoolVariable(writer, receiver) {
		return fmt.Errorf("proof.effect: Store должен менять объявленную в этом файле переменную пакета типа sync/atomic.Bool")
	}
	use := effect.Use
	reader, err := g.declaration(use.Declaration)
	if err != nil || reader.file != writer.file || reader.base != writer.base {
		return fmt.Errorf("proof.effect.use: укажите объявление потребителя в том же файле и ревизии")
	}
	load, err := g.nameCallExpression(reader, use.At, use.Expression)
	if err != nil {
		return fmt.Errorf("proof.effect.use: %w", err)
	}
	readReceiver := nameAtomicBoolReceiver(load, "Load", 0)
	if readReceiver == nil || readReceiver.Obj != receiver.Obj || !g.nameOperationReachable(reader, load) {
		return fmt.Errorf("proof.effect.use: укажите достижимый Load той же переменной пакета")
	}
	for _, stmt := range reader.node.Body.List {
		assign, ok := stmt.(*ast.AssignStmt)
		if ok && len(assign.Lhs) == 1 && nameIdentifier(assign.Lhs[0]) != "_" &&
			len(assign.Rhs) == 1 && assign.Rhs[0] == load {
			objects := nameProofObjects(pair)
			if e.Result == "checked" && len(objects) != 0 && !sameObjectName(objects, identifierWords(pair.Actual)) {
				return fmt.Errorf("proof.effect: переменная пакета не соответствует объекту в имени")
			}
			return checkNameWriteWordLinks(pair.Proof.Words, nameWriteLines(e, map[string]bool{
				write.WriteAt: true,
				use.At:        true,
			}))
		}
	}
	return fmt.Errorf("proof.effect.use: покажите получение результата Load в присваивании")
}

func nameAtomicBoolReceiver(call *ast.CallExpr, method string, arity int) *ast.Ident {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method || len(call.Args) != arity || call.Ellipsis.IsValid() {
		return nil
	}
	id, _ := ast.Unparen(sel.X).(*ast.Ident)
	return id
}

func (g *queryGoSource) nameAtomicBoolVariable(fn queryFunc, id *ast.Ident) bool {
	if id == nil || id.Obj == nil {
		return false
	}
	decl, ok := id.Obj.Decl.(*ast.ValueSpec)
	if !ok || !g.namePackageSelector(fn, decl.Type, "sync/atomic", "Bool") {
		return false
	}
	tree, err := g.parseFile(fn.file, fn.base)
	return err == nil && tree.Scope.Lookup(id.Name) == id.Obj
}
