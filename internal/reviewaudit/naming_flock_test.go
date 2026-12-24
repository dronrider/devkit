package reviewaudit

import (
	"strings"
	"testing"
)

func TestNameSystemFlock(t *testing.T) {
	const scalarOpen = `fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR, 0600)`
	const wrappedOpen = `fd, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)`
	const sink = `syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)`
	const wrappedSink = `syscall.Flock(int(fd.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)`
	for _, tc := range []struct {
		name, opening, beforeOpen, beforeFlock, flock, target, path, want string
	}{
		{"integer", scalarOpen, "", "", sink, "fd", "path", ""},
		{"file_object", wrappedOpen, "", "", wrappedSink, "int(fd.Fd())", "path", ""},
		{"one_file_wrapper", scalarOpen, "", "file := os.NewFile(uintptr(fd), path)", sink, "fd", "path", ""},
		{"reversed_comparison", scalarOpen, "", "", sink, "fd", "path", ""},
		{"only_on_open_error", scalarOpen, "", "", sink, "fd", "path", "при ошибке открытия"},
		{"open_error_ignored", scalarOpen, "", "", sink, "fd", "path", "при ошибке открытия"},
		{"open_error_overwritten", scalarOpen, "", "", sink, "fd", "path", "при ошибке открытия"},
		{"other_path", scalarOpen, "", "", sink, "fd", "other", "фактический путь"},
		{"different_fd", scalarOpen, "", "", strings.Replace(sink, "fd,", "other,", 1), "other", "path", "open_at"},
		{"read_only", strings.Replace(scalarOpen, "O_RDWR", "O_RDONLY", 1), "", "", sink, "fd", "path", "путь должен открываться"},
		{"descriptor_rebound", scalarOpen, "", "fd = other", sink, "fd", "path", "путь должен открываться"},
		{"descriptor_escaped", scalarOpen, "", "leak(fd)", sink, "fd", "path", "путь должен открываться"},
		{"descriptor_closed", scalarOpen, "", "file := os.NewFile(uintptr(fd), path); file.Close()", sink, "fd", "path", "путь должен открываться"},
		{"file_closed", wrappedOpen, "", "fd.Close()", wrappedSink, "int(fd.Fd())", "path", "путь должен открываться"},
		{"file_deferred_close", wrappedOpen, "", "defer fd.Close()", wrappedSink, "int(fd.Fd())", "path", ""},
		{"file_deferred_then_closed", wrappedOpen, "", "defer fd.Close(); fd.Close()", wrappedSink, "int(fd.Fd())", "path", "путь должен открываться"},
		{"file_deferred_then_rebound", wrappedOpen, "", "defer fd.Close(); fd = nil", wrappedSink, "int(fd.Fd())", "path", "путь должен открываться"},
		{"file_closed_by_nested_defer", wrappedOpen, "", "func() { defer fd.Close() }()", wrappedSink, "int(fd.Fd())", "path", "путь должен открываться"},
		{"unlock", scalarOpen, "", "", strings.Replace(sink, "LOCK_EX", "LOCK_UN", 1), "fd", "path", "точными аргументами"},
		{"unreachable_open", scalarOpen, "return", "", sink, "fd", "path", "нужен достижимый"},
		{"unreachable_flock", scalarOpen, "", "return", sink, "fd", "path", "нужен достижимый"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actual, after, guard := "fd", "", "if err != nil { return }"
			switch tc.name {
			case "different_fd":
				actual, after = "other", "_ = fd;"
			case "one_file_wrapper":
				after = "defer file.Close();"
			case "reversed_comparison":
				guard = "if nil != err { return }"
			case "only_on_open_error":
				guard = "if err == nil { return }"
			case "open_error_ignored":
				guard = "_ = err"
			case "open_error_overwritten":
				guard = "err = nil; if err != nil { return }"
			}
			code := "package sample\nimport \"os\"\nimport \"syscall\"\nvar _ = os.O_CREATE\nfunc leak(int) {}\n" +
				"func launchLock(path string, other int) {\n" + tc.beforeOpen + "\n" +
				tc.opening + "\n" + guard + "\n" + tc.beforeFlock +
				"\nfor {\nif err := " + tc.flock + "; err == nil { " + after + " return }\n}\n}\n"
			source, at := nameCurrentProofFixture(t, code)
			const flags = "syscall.LOCK_EX|syscall.LOCK_NB"
			e := namingWire(t, `{"check":"writes","result":"checked","object_comparison":{
				"expected":["launch","Lock"],"actual":`+strconvQuote(actual)+`,"actual_at":`+strconvQuote("@"+tc.flock)+`,
				"proof":{"expression":`+strconvQuote(tc.flock)+`,"effect":{
					"kind":"flock","open_at":`+strconvQuote("@"+tc.opening)+`,"path":`+strconvQuote(tc.path)+`},
				"words":[{"word":"launch","role":"context","fact":{"location":`+strconvQuote("@"+tc.opening)+`,
					"quote":`+strconvQuote(tc.opening)+`,"value":"path","text":"Открывается файл для проверки."}},
				{"word":"Lock","role":"object","fact":{"location":`+strconvQuote("@"+tc.flock)+`,
					"quote":`+strconvQuote(tc.flock)+`,"value":"syscall.Flock","text":"Блокировка берётся на том же дескрипторе."}}]}},
				"write_evidence":{"word":"Lock","target":`+strconvQuote(tc.target)+`,"value":`+strconvQuote(flags)+`,"write_at":`+strconvQuote("@"+tc.flock)+`}}`, at)
			assertTargetCheck(t, checkNameEntry(e, at("func launchLock"), identifierWords("launchLock"), source), tc.want)
		})
	}
}

func TestNameFlockAcquire(t *testing.T) {
	const opening = `fd, err := syscall.Open(path+".lock", syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)`
	const flags = "syscall.LOCK_EX|syscall.LOCK_NB"
	const flock = "syscall.Flock(fd, " + flags + ")"
	const success = "if err == nil { break }"
	const guardBinding = "g := &Guard{lock: lock}\n"
	for _, tc := range []struct {
		name, beforeLoop, before, guard, after, tail, want string
		guardResult, wrapped                               bool
	}{
		{name: "checked_retry", guard: success},
		{name: "wrapped_lock_cannot_close_on_return", guard: success, wrapped: true, beforeLoop: "defer lock.Close()", want: "путь должен открываться"},
		{name: "checked_init", guard: "if err := " + flock + "; nil == err { break } else { lock.Close(); return nil, err }"},
		{name: "unrelated_error", guard: "if other == nil { break }", want: "результат этого Flock"},
		{name: "break_on_error", guard: "if err != nil { break }", want: "результат этого Flock"},
		{name: "result_overwritten", before: "err = nil", guard: success, want: "результат этого Flock"},
		{name: "failure_returns_unlocked_file", guard: success, after: "return lock, nil", want: "в обход успеха Flock"},
		{name: "failure_clears_error", guard: success, after: "err = nil; return nil, err", want: "в обход успеха Flock"},
		{name: "error_before_flock", beforeLoop: "if other != nil { return nil, other }", guard: success},
		{name: "success_before_flock", beforeLoop: "if other == nil { return nil, nil }", guard: success, want: "в обход успеха Flock"},
		{name: "loop_rebinds_descriptor", guard: success, after: "fd = 0", want: "тот же открытый дескриптор"},
		{name: "loop_closes_descriptor", guard: success, after: "lock.Close()", want: "тот же открытый дескриптор"},
		{name: "success_then_closes_descriptor", guard: success, tail: "lock.Close(); return lock, nil", want: "дескриптора под замком"},
		{name: "success_then_releases_lock", guard: success, tail: "syscall.Flock(fd, syscall.LOCK_UN); return lock, nil", want: "дескриптора под замком"},
		{name: "success_returns_nothing", guard: success, tail: "return nil, nil", want: "дескриптора под замком"},
		{name: "success_returns_guard", guard: success, guardResult: true, tail: guardBinding + "if other != nil { g.Close(); return nil, other }; if g.State.Task != path { g.State = State{Task: path} }; return g, nil"},
		{name: "success_then_closes_guard", guard: success, guardResult: true, tail: guardBinding + "g.Close(); return g, nil", want: "дескриптора под замком"},
		{name: "success_then_defers_close", guard: success, guardResult: true, tail: guardBinding + "defer g.Close(); return g, nil", want: "дескриптора под замком"},
		{name: "success_replaces_guard_lock", guard: success, guardResult: true, tail: guardBinding + "g.lock = nil; return g, nil", want: "дескриптора под замком"},
		{name: "success_replaces_guard", guard: success, guardResult: true, tail: guardBinding + "g = nil; return g, nil", want: "дескриптора под замком"},
		{name: "cleanup_without_error", guard: success, guardResult: true, tail: guardBinding + "if other == nil { g.Close(); return nil, other }; return g, nil", want: "дескриптора под замком"},
		{name: "failure_leaves_loop", guard: success, after: "if other != nil { break }", want: "нельзя обойти ветвь успеха Flock"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opening, flock := opening, flock
			actual, target := "fd", "fd"
			lockBinding := `lock := os.NewFile(uintptr(fd), path+".lock")`
			if tc.wrapped {
				opening = `lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)`
				actual, target = "lock", "int(lock.Fd())"
				flock = "syscall.Flock(" + target + ", " + flags + ")"
				lockBinding = ""
			}
			attempt := "err = " + flock
			retry := "if err != syscall.EAGAIN { lock.Close(); return nil, err }"
			if tc.name == "checked_init" {
				attempt, retry = "", ""
			}
			resultType, tail := "*os.File", tc.tail
			if tail == "" {
				tail = "return lock, nil"
			}
			if tc.guardResult {
				resultType = "*Guard"
			}
			source, at := nameCurrentProofFixture(t, `package sample
import "os"
import "syscall"
type State struct { Task string }
type Guard struct { lock *os.File; State State }
func (g *Guard) Close() { g.lock.Close() }
func acquire(path string, other error) (`+resultType+`, error) {
 `+opening+`
 if err != nil { return nil, err }
 `+lockBinding+`
 `+tc.beforeLoop+`
 for {
   `+attempt+`
   `+tc.before+`
   `+tc.guard+`
   `+tc.after+`
   `+retry+`
 }
 `+tail+`
}
`)
			word := "acquire"
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: actual, ActualAt: at(flock),
					Proof: &NameObjectProof{Expression: flock, Effect: &NameSystemWrite{Kind: "flock", OpenAt: at(opening), Path: `path+".lock"`},
						Words: []NameProofWord{{Word: word, Role: "object", Fact: ReviewFact{Location: at(flock), Quote: flock, Value: "syscall.Flock", Text: "Замок берётся на открытом дескрипторе."}}}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: target, Value: flags, WriteAt: at(flock)},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func acquire"), []string{word}, source), tc.want)
		})
	}
}
