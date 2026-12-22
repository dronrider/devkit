package reviewaudit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAttestRuntimeRecordsBothVersions(t *testing.T) {
	root, path, key, commit, targets, packet := runtimeAttestationFixture(t)
	before := readRuntimeAudit(t, path)
	calls := 0
	result, err := AttestRuntime(root, "XR-1", commit, "independent-reviewer", targets, encodeRuntimePacket(t, packet), func(payload []byte) (string, error) {
		index := calls
		calls++
		if index >= len(packet) || string(payload) != packet[index].ObjectComparison.Proof.Runtime.Payload {
			t.Fatalf("подписывается другой payload: %q", payload)
		}
		if !bytes.Equal(readRuntimeAudit(t, path), before) {
			t.Fatal("отчёт изменён до проверки всего пакета")
		}
		return signRuntimePayload(t, key, payload), nil
	})
	if err != nil || !result.Saved || result.Submitted != len(packet) || calls != len(packet) {
		t.Fatalf("пакет не сохранён: %+v, подписи %d, ошибка %v", result, calls, err)
	}

	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := findTargetRule(t, &report, namingRule)
	for _, original := range packet {
		index := slices.IndexFunc(rule.Evidence, func(entry Evidence) bool {
			return entry.Object == original.Object && entry.Check == original.Check
		})
		if index < 0 {
			t.Fatalf("потеряна запись %q / %q", original.Object, original.Check)
		}
		proof := rule.Evidence[index].ObjectComparison.Proof.Runtime
		if proof.Runner != "independent-reviewer" || proof.Signature == "" ||
			proof.Payload != original.ObjectComparison.Proof.Runtime.Payload {
			t.Fatalf("записана другая квитанция: %+v", proof)
		}
	}
	if report.HeadSHA != commit {
		t.Fatalf("HEAD отчёта = %s, ожидался %s", report.HeadSHA, commit)
	}
	if _, remaining, err := RuntimeTargets(root, "XR-1"); err != nil || len(remaining) != 0 {
		t.Fatalf("закрытые проверки предлагаются снова: %v, %v", remaining, err)
	}
}

func TestAttestRuntimeRejectsBeforeSigning(t *testing.T) {
	root, path, _, commit, targets, packet := runtimeAttestationFixture(t)
	body := encodeRuntimePacket(t, packet)
	withPayload := func(edit func(string) string) []byte {
		var entries []Evidence
		if err := json.Unmarshal(body, &entries); err != nil {
			t.Fatal(err)
		}
		proof := entries[1].ObjectComparison.Proof.Runtime
		proof.Payload = edit(proof.Payload)
		return encodeRuntimePacket(t, entries)
	}
	before := readRuntimeAudit(t, path)
	for _, tc := range []struct {
		name, id, sha string
		targets       []RuntimeTarget
		body          []byte
	}{
		{"чужая задача", "XR-2", commit, targets, body},
		{"другая ревизия назначения", "XR-1", gitT(t, root, "rev-parse", "HEAD^"), targets, body},
		{"неполное назначение", "XR-1", commit, targets[:1], body},
		{"повтор в назначении", "XR-1", commit, []RuntimeTarget{targets[0], targets[0]}, body},
		{"неполный пакет", "XR-1", commit, targets, encodeRuntimePacket(t, packet[:1])},
		{"повтор строки", "XR-1", commit, targets, encodeRuntimePacket(t, []Evidence{packet[0], packet[0]})},
		{"лишняя строка", "XR-1", commit, targets, encodeRuntimePacket(t, append(slices.Clone(packet), packet[1]))},
		{"лишнее поле задачи", "XR-1", commit, targets, bytes.Replace(body, []byte(`[{`), []byte(`[{"task":"XR-1",`), 1)},
		{"лишняя проверка", "XR-1", commit, targets, bytes.Replace(body, []byte(`"check":"writes"`), []byte(`"check":"meaning"`), 1)},
		{"повтор поля", "XR-1", commit, targets, bytes.Replace(body, []byte(`"check":"writes"`), []byte(`"Check":"meaning","check":"writes"`), 1)},
		{"неоднозначная Unicode-подпись", "XR-1", commit, targets, bytes.Replace(body, []byte(`"signature":""`), []byte(`"\u017fignature":"external","signature":""`), 1)},
		{"чужой runner", "XR-1", commit, targets, bytes.Replace(body, []byte(`"runner":""`), []byte(`"runner":"other"`), 1)},
		{"готовая подпись", "XR-1", commit, targets, bytes.Replace(body, []byte(`"signature":""`), []byte(`"signature":"external"`), 1)},
		{"другая задача в payload", "XR-1", commit, targets, withPayload(func(payload string) string {
			return strings.Replace(payload, `"task":"XR-1"`, `"task":"XR-2"`, 1)
		})},
		{"другая ревизия в payload", "XR-1", commit, targets, withPayload(func(payload string) string {
			return strings.Replace(payload, commit, gitT(t, root, "rev-parse", "HEAD^"), 1)
		})},
		{"другая версия payload", "XR-1", commit, targets, withPayload(func(payload string) string {
			return strings.Replace(payload, `"version":2`, `"version":1`, 1)
		})},
		{"другая роль в payload", "XR-1", commit, targets, withPayload(func(payload string) string {
			return strings.Replace(payload, `"role":"source"`, `"role":"context"`, 1)
		})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := AttestRuntime(root, tc.id, tc.sha, "independent-reviewer", tc.targets, tc.body, func([]byte) (string, error) {
				t.Fatal("недопустимый пакет достиг подписанта")
				return "", nil
			})
			if err == nil || result.Saved || !bytes.Equal(readRuntimeAudit(t, path), before) {
				t.Fatalf("пакет не отклонён без записи: %+v, %v", result, err)
			}
		})
	}
}

func TestAttestRuntimeBatchVerificationIsAtomic(t *testing.T) {
	root, path, key, commit, targets, packet := runtimeAttestationFixture(t)
	body := encodeRuntimePacket(t, packet)
	before := readRuntimeAudit(t, path)
	t.Run("недействительная вторая подпись", func(t *testing.T) {
		calls := 0
		result, err := AttestRuntime(root, "XR-1", commit, "independent-reviewer", targets, body, func(payload []byte) (string, error) {
			calls++
			if calls == 2 {
				payload = append(payload, ' ')
			}
			return signRuntimePayload(t, key, payload), nil
		})
		if err != nil || result.Saved || len(result.Issues) != 1 || result.Issues[0].Row != 2 ||
			!strings.Contains(result.Issues[0].Message, "подпись не подтверждена") ||
			!bytes.Equal(readRuntimeAudit(t, path), before) {
			t.Fatalf("плохая подпись принята или отчёт изменён: %+v, %v", result, err)
		}
	})
	t.Run("HEAD изменился во время подписи", func(t *testing.T) {
		calls := 0
		result, err := AttestRuntime(root, "XR-1", commit, "independent-reviewer", targets, body, func(payload []byte) (string, error) {
			calls++
			if calls == 2 {
				gitT(t, root, "commit", "--allow-empty", "-qm", "advance HEAD")
			}
			return signRuntimePayload(t, key, payload), nil
		})
		if err == nil || result.Saved || !strings.Contains(err.Error(), "ревизия прогона") ||
			!bytes.Equal(readRuntimeAudit(t, path), before) {
			t.Fatalf("пакет для старого HEAD принят или отчёт изменён: %+v, %v", result, err)
		}
	})
}

func TestRuntimeTargetsRequiresCleanWorktree(t *testing.T) {
	root, _, _, _, _, _ := runtimeAttestationFixture(t)
	write(t, filepath.Join(root, "unexpected.txt"), "another path\n")
	if _, _, err := RuntimeTargets(root, "XR-1"); err == nil {
		t.Fatal("незакоммиченный файл не отклонён")
	}
}

func runtimeAttestationFixture(t *testing.T) (root, path, key, commit string, targets []RuntimeTarget, packet []Evidence) {
	t.Helper()
	source, key, run, makeWrite := nameRuntimeFixture(t)
	root, path = source.root, source.reportPath
	allowed := filepath.Join(t.TempDir(), "allowed_signers")
	writeNameRuntimeAllowed(t, allowed, key)
	t.Setenv(nameRuntimeSigners, allowed)

	write(t, filepath.Join(root, "result.mjs"), "function readRevision() {\n  return revision;\n}\nconsume(readRevision());\n")
	gitT(t, root, "add", "result.mjs")
	gitT(t, root, "commit", "-qm", "result example")
	if _, err := Create(root, path, "XR-1", "HEAD^^", false); err != nil {
		t.Fatal(err)
	}
	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := findTargetRule(t, &report, namingRule)
	index := slices.IndexFunc(rule.Targets, func(target Target) bool { return target.Symbol == "SetActivity" })
	if index < 0 {
		t.Fatalf("нет цели SetActivity: %+v", rule.Targets)
	}
	writeTarget := rule.Targets[index]
	const declaration = "result.mjs:1"
	const resultObject = declaration + "#readRevision"
	rule.Objects = append(rule.Objects, resultObject)
	rule.Applicability = "applicable"
	rule.Evidence = []Evidence{
		{Object: writeTarget.Object, Check: "writes", Result: "pending", Observation: "Открытая запись."},
		{Object: resultObject, Check: "meaning", Result: "pending", Symbol: "readRevision", Location: declaration, Observation: "Открытый смысл."},
		{Object: resultObject, Check: "result", Result: "pending", Observation: "Открытый результат."},
		{Object: writeTarget.Object, Check: "result", Result: "not_applicable", Observation: "Сеттер."},
	}
	save(t, path, report)
	gitT(t, root, "add", path)
	gitT(t, root, "commit", "-qm", "review metadata")
	commit = gitT(t, root, "rev-parse", "HEAD")
	if observed, actual, err := RuntimeTargets(root, "XR-1"); err != nil || observed != commit {
		t.Fatalf("назначение на HEAD с метаданными: %s, %v, %v", observed, actual, err)
	} else {
		targets = actual
	}
	want := []RuntimeTarget{{writeTarget.Object, "writes"}, {resultObject, "result"}}
	if !slices.Equal(targets, want) {
		t.Fatalf("назначение = %v, ожидалось %v", targets, want)
	}
	writeEvidence := makeWrite()
	writeEvidence.Object, writeEvidence.Location = writeTarget.Object, writeTarget.Location
	writeEvidence.Observation = "Наблюдались запись и чтение."
	run.Object, run.Declaration, run.Commit = writeTarget.Object, writeTarget.Location, commit
	writeEvidence.ObjectComparison.Proof.Runtime = unsignedRuntimePayload(t, run)

	result := runtimeResultForAttestation(t, commit, resultObject, declaration)
	return root, path, key, commit, targets, []Evidence{writeEvidence, result}
}

func runtimeResultForAttestation(t *testing.T, commit, object, declaration string) Evidence {
	t.Helper()
	label, program, positive, negative := "Revision", "observer", "read", "control"
	value, control := "17", "18"
	returned := nameRuntimeSite{At: "result.mjs:2", Quote: "return revision;", Expression: "revision", Identity: "revision"}
	read := nameRuntimeSite{At: "result.mjs:4", Quote: "consume(readRevision());", Expression: "readRevision()", Identity: "revision"}
	words := []NameProofWord{{Word: label, Role: "source", Fact: ReviewFact{
		Location: returned.At, Quote: "revision", Value: "revision", Text: "Возвращённая ревизия.",
	}}}
	run := nameRuntimeResultRecord{
		Version: 2, Task: "XR-1", Commit: commit, Object: object, Declaration: declaration,
		Actual: returned.Expression, Expected: []string{label}, Words: words,
		nameRuntimeResultRun: nameRuntimeResultRun{
			Command:  nameRuntimeCommand{&program, &positive},
			Returned: nameRuntimeObservation{nameRuntimeSite: returned, Value: &value},
			Read:     nameRuntimeObservation{nameRuntimeSite: read, Value: &value},
		},
		Negative: nameRuntimeResultRun{
			Command:  nameRuntimeCommand{&program, &negative},
			Returned: nameRuntimeObservation{nameRuntimeSite: returned, Value: &control},
			Read:     nameRuntimeObservation{nameRuntimeSite: read, Value: &control},
		},
	}
	return Evidence{
		Object: object, Check: "result", Result: "checked", Location: declaration, Observation: "Наблюдался результат.",
		ObjectComparison: &NameObjectComparison{Expected: run.Expected, Actual: returned.Expression, ActualAt: returned.At,
			Proof: &NameObjectProof{Expression: returned.Expression, Words: words, Runtime: unsignedRuntimePayload(t, run)}},
		ResultEvidence: &ResultEvidence{Word: &label, Returned: returned.Expression, ReturnAt: returned.At,
			Consumer: read.Expression, ConsumerAt: read.At},
	}
}

func unsignedRuntimePayload(t *testing.T, record any) *NameRuntimeProof {
	t.Helper()
	return &NameRuntimeProof{Payload: " \n" + string(encodeRuntimePacket(t, record)) + "\t\n"}
}

func encodeRuntimePacket(t *testing.T, records any) []byte {
	t.Helper()
	body, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func readRuntimeAudit(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func signRuntimePayload(t *testing.T, key string, payload []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "observed.json")
	write(t, path, string(payload))
	output, err := exec.Command("ssh-keygen", "-Y", "sign", "-f", key, "-n", nameRuntimeNamespace, path).CombinedOutput()
	if err != nil {
		t.Fatal(fmt.Errorf("ssh-keygen: %s: %w", output, err))
	}
	return string(readRuntimeAudit(t, path+".sig"))
}
