package reviewaudit

import (
	"fmt"
	"go/ast"
)

type NameSystemWrite struct {
	Kind   string            `json:"kind"`
	Remote string            `json:"remote,omitempty"`
	Status string            `json:"status,omitempty"`
	OpenAt string            `json:"open_at,omitempty"`
	Path   string            `json:"path,omitempty"`
	Stream *NameEventStream  `json:"stream,omitempty"`
	Stdin  *NameProcessInput `json:"stdin,omitempty"`
	Use    *NameCodeUse      `json:"use,omitempty"`
}

func (g *queryGoSource) checkNameSystemWrite(e Evidence, fn queryFunc) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	p := pair.Proof
	if pair.ActualAt != w.WriteAt {
		return fmt.Errorf("proof.effect: actual_at и write_at должны указывать на один вызов")
	}
	call, err := g.nameCallExpression(fn, w.WriteAt, p.Expression)
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
	}
	if (p.Effect.Use != nil) != (p.Effect.Kind == "atomic_bool") {
		return fmt.Errorf("proof.effect.use: укажите чтение для atomic_bool")
	}
	switch p.Effect.Kind {
	case "unsetenv":
		if !g.namePackageSelector(fn, call.Fun, "os", "Unsetenv") || len(call.Args) != 1 ||
			nameSettingKey(call.Args[0]) != w.Target || w.Target != pair.Actual || w.Value != "unset" {
			return fmt.Errorf("proof.effect: укажите вызов os.Unsetenv с буквальным ключом в actual и target и значением unset")
		}
	case "signal":
		if !g.namePackageSelector(fn, call.Fun, "syscall", "Kill") || len(call.Args) != 2 ||
			!sameNameExpression(call.Args[0], w.Target) || !sameNameExpression(call.Args[1], w.Value) {
			return fmt.Errorf("proof.effect: укажите вызов syscall.Kill и его точные аргументы PID и сигнала в target и value")
		}
		pid, ok := ast.Unparen(call.Args[0]).(*ast.SelectorExpr)
		if !ok || pid.Sel.Name != pair.Actual {
			return fmt.Errorf("proof.effect: в actual укажите последнее поле выражения PID")
		}
	case "atomic_bool":
		return g.checkNameAtomicBool(e, fn, call)
	case "flock":
		return g.checkNameFlock(e, fn, call)
	default:
		return fmt.Errorf("proof.effect.kind: укажите unsetenv, signal, flock, atomic_bool, http_json, http_html, http_redirect, http_sse, stdin_jsonl или git_tag")
	}
	if objects := nameProofObjects(pair); e.Result == "checked" && len(objects) != 0 && !sameObjectName(objects, identifierWords(pair.Actual)) {
		return fmt.Errorf("proof.effect: цель системного вызова не соответствует объекту в имени")
	}
	return checkNameWriteWordLinks(p.Words, nameWriteLines(e, map[string]bool{w.WriteAt: true}))
}
