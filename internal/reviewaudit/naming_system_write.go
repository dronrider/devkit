package reviewaudit

import (
	"fmt"
	"go/ast"
)

type NameSystemWrite struct {
	Kind        string            `json:"kind"`
	Remote      string            `json:"remote,omitempty"`
	Status      string            `json:"status,omitempty"`
	OpenAt      string            `json:"open_at,omitempty"`
	Path        string            `json:"path,omitempty"`
	Stream      *NameEventStream  `json:"stream,omitempty"`
	Stdin       *NameProcessInput `json:"stdin,omitempty"`
	StdinAt     string            `json:"stdin_at,omitempty"`
	Use         *NameCodeUse      `json:"use,omitempty"`
	Group       *NameSignalGroup  `json:"group,omitempty"`
	FastForward *NameFastForward  `json:"fast_forward,omitempty"`
}

func (g *queryGoSource) checkNameSystemWrite(e Evidence, fn queryFunc) error {
	pair, w := e.ObjectComparison, e.WriteEvidence
	p := pair.Proof
	if p.Effect.Kind == "process_stdin" {
		if pair.ActualAt != p.Effect.StdinAt {
			return fmt.Errorf("proof.effect: actual_at должен указывать на присваивание Stdin")
		}
	} else if pair.ActualAt != w.WriteAt {
		return fmt.Errorf("proof.effect: actual_at и write_at должны указывать на один вызов")
	}
	needsUse := p.Effect.Kind == "atomic_bool" || p.Effect.Kind == "unix_socket_write" || p.Effect.Kind == "git_bare_init"
	if (p.Effect.Use != nil) != needsUse {
		return fmt.Errorf("proof.effect.use: укажите чтение, если его требует форма доказательства")
	}
	if (p.Effect.Group != nil) != (p.Effect.Kind == "signal_group") {
		return fmt.Errorf("proof.effect.group: укажите замыкание и вызовы для signal_group")
	}
	if p.Effect.Kind == "signal_group" {
		return g.checkNameSignalGroup(e, fn)
	}
	call, err := g.nameCallExpression(fn, w.WriteAt, p.Expression)
	if err != nil {
		return fmt.Errorf("proof.effect: %w", err)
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
	case "unix_socket_write":
		return g.checkNameUnixSocketWrite(e, fn, call)
	case "json_stream":
		return g.checkNameJSONStream(e, fn, call)
	case "process_stdin":
		return g.checkNameProcessStdin(e, fn, call)
	case "flock":
		return g.checkNameFlock(e, fn, call)
	case "git_bare_init":
		return g.checkNameBareGitInit(e, fn, call)
	default:
		return fmt.Errorf("proof.effect.kind: укажите unsetenv, signal, signal_group, flock, atomic_bool, unix_socket_write, json_stream, process_stdin, git_fast_forward, http_json, http_html, http_redirect, http_sse, stdin_jsonl или git_tag")
	}
	if objects := nameProofObjects(pair); e.Result == "checked" && len(objects) != 0 && !sameObjectName(objects, identifierWords(pair.Actual)) {
		return fmt.Errorf("proof.effect: цель системного вызова не соответствует объекту в имени")
	}
	return checkNameWriteWordLinks(p.Words, nameWriteLines(e, map[string]bool{w.WriteAt: true}))
}
