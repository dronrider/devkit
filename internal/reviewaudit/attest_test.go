package reviewaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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

func TestRecordRuntimeAttestationRejectsTamperingAtomically(t *testing.T) {
	root, path, key, commit, targets, packet := runtimeAttestationFixture(t)
	before := readRuntimeAudit(t, path)
	const runner = "independent-reviewer"
	for i := range packet {
		proof := packet[i].ObjectComparison.Proof.Runtime
		proof.Runner = runner
		proof.Signature = signRuntimePayload(t, key, []byte(proof.Payload))
	}
	last := packet[len(packet)-1].ObjectComparison.Proof.Runtime
	payload := last.Payload
	last.Payload += " "
	result, err := RecordRuntimeAttestation(root, "XR-1", commit, runner, targets, encodeRuntimePacket(t, packet))
	if err != nil || result.Saved || len(result.Issues) != 1 || !bytes.Equal(readRuntimeAudit(t, path), before) {
		t.Fatalf("подменённый пакет: %+v, %v", result, err)
	}
	last.Payload = payload
	if result, err := RecordRuntimeAttestation(root, "XR-1", commit, runner, targets, encodeRuntimePacket(t, packet[:1])); err == nil || result.Saved {
		t.Fatalf("неполный пакет: %+v, %v", result, err)
	}
	if result, err := RecordRuntimeAttestation(root, "XR-1", commit, "other-runner", targets, encodeRuntimePacket(t, packet)); err == nil || result.Saved {
		t.Fatalf("подписант вне назначения: %+v, %v", result, err)
	}
	result, err = RecordRuntimeAttestation(root, "XR-1", commit, runner, targets, encodeRuntimePacket(t, packet))
	if err != nil || !result.Saved || result.Submitted != len(packet) {
		t.Fatalf("полный пакет: %+v, %v", result, err)
	}
	if result, err := RecordRuntimeAttestation(root, "XR-1", commit, runner, targets, encodeRuntimePacket(t, packet)); err == nil || result.Saved {
		t.Fatalf("повтор пакета: %+v, %v", result, err)
	}
}

func TestAgentctlAttestRecordsIndependentObservation(t *testing.T) {
	root, path, key, previous, targets, packet := runtimeAttestationFixture(t)
	write(t, filepath.Join(root, "docs", "TASKS.md"), `## In progress

| ID | Задача | Тип | P | R | Цена | Ссылка |
|---|---|---|---|---|---|---|
| XR-1 | Наблюдение | task | P3 | 5 (0+3+0+0+2) | S | [tasks/XR-1.md](tasks/XR-1.md) |
`)
	gitT(t, root, "add", "docs/TASKS.md")
	gitT(t, root, "commit", "-qm", "board")
	commit := gitT(t, root, "rev-parse", "HEAD")
	for _, entry := range packet {
		proof := entry.ObjectComparison.Proof.Runtime
		proof.Payload = strings.Replace(proof.Payload, previous, commit, 1)
	}
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	observer := filepath.Join(dir, "observer")
	write(t, filepath.Join(dir, "evidence.json"), string(encodeRuntimePacket(t, packet)))
	write(t, observer, `#!/bin/sh
set -eu
test -z "${SSH_AUTH_SOCK-}${HOME-}${DEVKIT_STYLE_RUN_ALLOWED_SIGNERS-}"
cat > request.json
assignment=$(sed -n 's/^.*"assignment":"\([^"]*\)".*$/\1/p' request.json)
test -n "$assignment"
printf '{"assignment":"%s","role":"review","session":"independent-fixture","evidence":' "$assignment"
cat evidence.json
printf '}'
`)
	if err := os.Chmod(observer, 0700); err != nil {
		t.Fatal(err)
	}

	home, devkit := os.Getenv("HOME"), os.Getenv("DEVKIT_HOME")
	write(t, filepath.Join(home, ".devkit", "style-runtime.json"), string(encodeRuntimePacket(t, map[string]string{
		"root": canonicalRoot, "observer": observer, "runner": "independent-reviewer", "public_key": key + ".pub",
	})))
	write(t, filepath.Join(home, ".devkit", "harness.local"), `default = "claude-code"
enabled = ["claude-code"]

[claude-code]
mini = "fixture-mini"
base = "fixture-review"
pro = "fixture-pro"
max = "fixture-max"
`)
	profile := filepath.Join("..", "..", "kit", "harness", "claude-code.toml")
	write(t, filepath.Join(devkit, "kit", "harness", "claude-code.toml"), string(readRuntimeAudit(t, profile)))

	bin := filepath.Join(dir, "agentctl")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, ".")
	build.Dir = filepath.Join("..", "..", "tools", "agentctl")
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка agentctl: %v\n%s", err, out)
	}
	socket := startRuntimeFixtureAgent(t, key)
	cmd := exec.CommandContext(ctx, bin, "attest", "XR-1")
	cmd.Dir = root
	cmd.Env = []string{
		"HOME=" + home, "DEVKIT_HOME=" + devkit, "DEVKIT_HARNESS=claude-code", "PATH=/usr/bin:/bin",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "SSH_AUTH_SOCK=" + socket,
		nameRuntimeSigners + "=" + os.Getenv(nameRuntimeSigners),
	}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), commit) {
		t.Fatalf("agentctl attest: %v\n%s", err, out)
	}

	var request struct {
		Assignment string          `json:"assignment"`
		Role       string          `json:"role"`
		Task       string          `json:"task"`
		Commit     string          `json:"commit"`
		Model      string          `json:"model"`
		Harness    string          `json:"harness"`
		Targets    []RuntimeTarget `json:"targets"`
	}
	if err := json.Unmarshal(readRuntimeAudit(t, filepath.Join(dir, "request.json")), &request); err != nil {
		t.Fatal(err)
	}
	if request.Assignment == "" || request.Role != "review" || request.Task != "XR-1" || request.Commit != commit ||
		request.Model != "fixture-review" || request.Harness != "claude-code" || !slices.Equal(request.Targets, targets) {
		t.Fatalf("неверное назначение наблюдателю: %+v", request)
	}

	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	if report.HeadSHA != commit {
		t.Fatalf("квитанции записаны для %s вместо %s", report.HeadSHA, commit)
	}
	rule := findTargetRule(t, &report, namingRule)
	for _, original := range packet {
		index := slices.IndexFunc(rule.Evidence, func(entry Evidence) bool {
			return entry.Object == original.Object && entry.Check == original.Check
		})
		if index < 0 || rule.Evidence[index].Result != "checked" || rule.Evidence[index].ObjectComparison == nil ||
			rule.Evidence[index].ObjectComparison.Proof == nil || rule.Evidence[index].ObjectComparison.Proof.Runtime == nil {
			t.Fatalf("нет сохранённого прогона для %s / %s", original.Object, original.Check)
		}
		proof := rule.Evidence[index].ObjectComparison.Proof.Runtime
		if proof.Runner != "independent-reviewer" || proof.Payload != original.ObjectComparison.Proof.Runtime.Payload {
			t.Fatalf("записана другая квитанция: %+v", proof)
		}
		if err := checkNameRuntimeSignature(proof, root); err != nil {
			t.Fatal(err)
		}
	}
}

func startRuntimeFixtureAgent(t *testing.T, key string) string {
	t.Helper()
	// The short directory avoids the platform limit for Unix socket addresses.
	dir, err := os.MkdirTemp("/tmp", "dk-attest-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "agent")
	agent := exec.Command("ssh-agent", "-D", "-a", socket)
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { agent.Process.Kill(); agent.Wait() })
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("тестовый ssh-agent не создал сокет")
		}
	}
	add := exec.Command("ssh-add", key)
	add.Env = append(os.Environ(), "SSH_AUTH_SOCK="+socket)
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("ssh-add: %v\n%s", err, out)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	return socket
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

func TestRuntimeTargetsAfterAuditRefresh(t *testing.T) {
	root, path, _, _, want, _ := runtimeAttestationFixture(t)
	previous, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(root, path, "XR-1", previous.BaseSHA, true); err != nil {
		t.Fatal(err)
	}
	backups, err := filepath.Glob(path + ".previous-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("резервные копии обновления: %v, %v", backups, err)
	}
	refreshed, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	*findTargetRule(t, &refreshed, namingRule) = *findTargetRule(t, &previous, namingRule)
	save(t, path, refreshed)
	gitT(t, root, "add", path)
	gitT(t, root, "commit", "-qm", "refresh audit metadata")
	head := gitT(t, root, "rev-parse", "HEAD")
	commit, targets, err := RuntimeTargets(root, "XR-1")
	if err != nil || commit != head || !slices.Equal(targets, want) {
		t.Fatalf("назначение после audit --refresh: %s, %v, %v", commit, targets, err)
	}
	gitT(t, root, "add", backups[0])
	if _, _, err := RuntimeTargets(root, "XR-1"); err == nil || !strings.Contains(err.Error(), filepath.Base(backups[0])) {
		t.Fatalf("копия в индексе должна блокировать назначение: %v", err)
	}
	gitT(t, root, "reset", "-q", "--", backups[0])
	archive := filepath.Join(t.TempDir(), "backup.json")
	if err := os.Rename(backups[0], archive); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(archive, backups[0]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RuntimeTargets(root, "XR-1"); err == nil || !strings.Contains(err.Error(), filepath.Base(backups[0])) {
		t.Fatalf("символическая ссылка должна блокировать назначение: %v", err)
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
