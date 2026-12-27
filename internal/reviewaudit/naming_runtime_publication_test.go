package reviewaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const publicationFixtureSource = `package sample
import "os"
func writePath(temp, path string) error {
	defer os.Remove(temp)
	return os.Link(temp, path)
}
`

// The test observer runs the exact source from the audited commit together
// with a separately supplied driver on temporary files.
const publicationFixtureObserver = `package sample
import ("crypto/sha256"; "encoding/json"; "errors"; "fmt"; "os"; "path/filepath"; "testing")

func TestObservedPublication(t *testing.T) {
	type run struct {
		Attempted bool ` + "`" + `json:"attempted"` + "`" + `
		TemporaryPath string ` + "`" + `json:"temporary_path"` + "`" + `
		DestinationPath string ` + "`" + `json:"destination_path"` + "`" + `
		ReadPath string ` + "`" + `json:"read_path"` + "`" + `
		InputSHA256 string ` + "`" + `json:"input_sha256"` + "`" + `
		PriorSHA256 string ` + "`" + `json:"prior_sha256"` + "`" + `
		ReadSHA256 string ` + "`" + `json:"read_sha256"` + "`" + `
		Outcome string ` + "`" + `json:"outcome"` + "`" + `
		TemporaryGone bool ` + "`" + `json:"temporary_gone_at_read"` + "`" + `
	}
	input, prior := []byte("candidate"), []byte("existing")
	var runs []run
	for _, occupied := range []bool{false, true} {
		root := t.TempDir()
		temp, final := filepath.Join(root, "temp"), filepath.Join(root, "final")
		if err := os.WriteFile(temp, input, 0600); err != nil { t.Fatal(err) }
		r := run{Attempted: true, TemporaryPath: "temp", DestinationPath: "final", ReadPath: "final", InputSHA256: fmt.Sprintf("%x", sha256.Sum256(input))}
		if occupied {
			if err := os.WriteFile(final, prior, 0600); err != nil { t.Fatal(err) }
			r.PriorSHA256 = fmt.Sprintf("%x", sha256.Sum256(prior))
		}
		err := writePath(temp, final)
		switch {
		case errors.Is(err, os.ErrExist):
			r.Outcome = "destination_exists"
		case err == nil:
			r.Outcome = "published"
		default:
			t.Fatal(err)
		}
		_, err = os.Lstat(temp)
		r.TemporaryGone = errors.Is(err, os.ErrNotExist)
		read, err := os.ReadFile(final)
		if err != nil { t.Fatal(err) }
		r.ReadSHA256 = fmt.Sprintf("%x", sha256.Sum256(read))
		runs = append(runs, r)
	}
	body, err := json.Marshal(runs)
	if err != nil { t.Fatal(err) }
	if err := os.WriteFile("runs.json", body, 0600); err != nil { t.Fatal(err) }
}
`

func observePublicationFixture(t *testing.T, root, commit, cache string) []namePublicationRun {
	t.Helper()
	_, source, err := nameRuntimeBlob(root, commit, "publication.go")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "publication.go"), source)
	write(t, filepath.Join(dir, "observer_test.go"), publicationFixtureObserver)
	cmd := exec.Command("go", "test", "-count=1", "publication.go", "observer_test.go")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOCACHE="+cache, "GOWORK=off", "GOFLAGS=")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("наблюдатель: %v\n%s", err, output)
	}
	var runs []namePublicationRun
	data := readRuntimeAudit(t, filepath.Join(dir, "runs.json"))
	if err := json.Unmarshal(data, &runs); err != nil || len(runs) != 2 {
		t.Fatalf("ожидались результаты двух прогонов: %v", err)
	}
	return runs
}

func publicationAuditFixture(t *testing.T) (string, string, string, Evidence) {
	t.Helper()
	root, path := fixture(t)
	standards := filepath.Join(os.Getenv("DEVKIT_HOME"), "RULES.architecture.md")
	write(t, standards, string(readRuntimeAudit(t, standards))+"- **ARCH-013.** Ограничение времени проверки.\n")
	baseline := completed(t, root, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "publication.go"), publicationFixtureSource)
	gitT(t, root, "add", "publication.go")
	gitT(t, root, "commit", "-qm", "fix: XR-1 publish fixture file")
	if _, err := Create(root, path, "XR-1", "HEAD^", false); err != nil {
		t.Fatal(err)
	}
	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	report.Architecture = baseline.Architecture
	for i := range report.Rules {
		rule := &report.Rules[i]
		if rule.ID == namingRule {
			continue
		}
		for _, old := range baseline.Rules {
			if rule.ID == old.ID {
				rule.Applicability, rule.Result, rule.Reason, rule.Evidence = old.Applicability, old.Result, old.Reason, old.Evidence
			}
		}
	}
	rule := findTargetRule(t, &report, namingRule)
	target := rule.Targets[0]
	if target.Symbol != "writePath" {
		t.Fatalf("другая цель: %+v", target)
	}
	word := "Path"
	at := "publication.go:5"
	candidate := Evidence{Object: target.Object, Check: "writes", Result: "checked", Location: at,
		Observation:      "Файл опубликован по конечному пути.",
		ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: "path", ActualAt: at},
		WriteEvidence: &WriteEvidence{Word: &word, Target: "path", Value: "os.Link(temp, path)", WriteAt: at,
			File: &NameFileWrite{Path: "path", Role: "destination"}}}
	rule.Applicability, rule.Result, rule.Reason = "applicable", "checked", "Имя обещает изменение файла."
	rule.Evidence = []Evidence{
		{Object: target.Object, Check: "meaning", Result: "checked", Symbol: target.Symbol, Location: target.Location,
			Observation: "Имя описывает публикацию файла.",
			WordChecks: []WordCheck{
				{Word: "write", Meaning: "пишет", Fact: "вызывает Link", Location: at, Result: "checked"},
				{Word: "Path", Meaning: "путь", Fact: "передаёт path в Link", Location: at, Result: "checked"},
			}},
		{Object: target.Object, Check: "result", Result: "not_applicable", Location: target.Location,
			Observation: "Имя обещает файловый эффект."},
		candidate,
	}
	save(t, path, report)
	return root, path, report.HeadSHA, candidate
}

func TestRuntimePublicationUsesObservedFileAndOccupiedControl(t *testing.T) {
	cache := publicationGoCache(t)
	root, path, commit, entry := publicationAuditFixture(t)
	assertTargetCheck(t, Validate(root, path, "XR-1"), "os.Link")
	resume, resumeErr := ResumeCheck(root, path, "XR-1", "")
	if resumeErr == nil || !resume.OnlyObserver || len(resume.Observations) != 1 {
		t.Fatalf("причина до наблюдения: %+v, %v", resume, resumeErr)
	}
	assignedCommit, targets, err := RuntimeTargets(root, "XR-1")
	if err != nil || assignedCommit != commit || len(targets) != 1 ||
		targets[0] != (RuntimeTarget{Object: entry.Object, Check: "writes", Observation: runtimeHardLinkObservation, Location: entry.Location}) {
		t.Fatalf("назначение публикации: %s %v, %v", assignedCommit, targets, err)
	}
	entry, run := publicationFixturePacket(t, root, commit, entry, cache)
	key := publicationFixtureKey(t)
	before := readRuntimeAudit(t, path)

	for _, tc := range []struct {
		name string
		edit func(*nameRuntimePublicationRecord)
		want string
	}{
		{"wrong destination read", func(r *nameRuntimePublicationRecord) { r.Published.ReadPath = "another" }, "после удаления"},
		{"invalid temporary path", func(r *nameRuntimePublicationRecord) { r.Published.TemporaryPath = "../temp" }, "после удаления"},
		{"invalid destination path", func(r *nameRuntimePublicationRecord) {
			r.Published.DestinationPath = "../final"
			r.Published.ReadPath = r.Published.DestinationPath
		}, "после удаления"},
		{"wrong argument", func(r *nameRuntimePublicationRecord) { r.Source = "path" }, "исходным и конечным"},
		{"wrong bytes", func(r *nameRuntimePublicationRecord) { r.Published.ReadSHA256 = r.Occupied.PriorSHA256 }, "исходные байты"},
		{"temporary remains", func(r *nameRuntimePublicationRecord) { r.Published.TemporaryGoneAtRead = false }, "после удаления"},
		{"control exits before publication", func(r *nameRuntimePublicationRecord) { r.Occupied.Attempted = false }, "os.ErrExist"},
		{"control overwrites", func(r *nameRuntimePublicationRecord) { r.Occupied.ReadSHA256 = r.Occupied.InputSHA256 }, "прежние байты"},
		{"other commit", func(r *nameRuntimePublicationRecord) { r.Commit = gitT(t, root, "rev-parse", "HEAD^") }, "другой ревизии"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edited := run
			tc.edit(&edited)
			setPublicationPayload(t, entry, edited)
			result, err := AttestRuntime(root, "XR-1", commit, "independent-reviewer", targets, encodeRuntimePacket(t, []Evidence{entry}), func([]byte) (string, error) {
				t.Fatal("неверная квитанция достигла подписанта")
				return "", nil
			})
			assertTargetCheck(t, err, tc.want)
			if result.Saved || !bytes.Equal(before, readRuntimeAudit(t, path)) {
				t.Fatal("недопустимая квитанция изменила отчёт")
			}
		})
	}
	changed := run
	changed.Call = "os.Rename(temp, path)"
	entry.ObjectComparison.Proof.Expression = changed.Call
	setPublicationPayload(t, entry, changed)
	_, err = AttestRuntime(root, "XR-1", commit, "independent-reviewer", targets, encodeRuntimePacket(t, []Evidence{entry}), func([]byte) (string, error) {
		t.Fatal("подмена вызова достигла подписанта")
		return "", nil
	})
	assertTargetCheck(t, err, "точный вызов os.Link")
	entry.ObjectComparison.Proof.Expression = run.Call

	setPublicationPayload(t, entry, run)
	foreignKey := nameRuntimeTestKey(t)
	packet := encodeRuntimePacket(t, []Evidence{entry})
	result, err := AttestRuntime(root, "XR-1", commit, "independent-reviewer", targets, packet, func(payload []byte) (string, error) {
		return signRuntimePayload(t, foreignKey, payload), nil
	})
	if err != nil || result.Saved || len(result.Issues) != 1 || !bytes.Equal(before, readRuntimeAudit(t, path)) {
		t.Fatalf("чужая подпись: %+v, %v", result, err)
	}
	result, err = AttestRuntime(root, "XR-1", commit, "independent-reviewer", targets, packet, func(payload []byte) (string, error) {
		return signRuntimePayload(t, key, payload), nil
	})
	if err != nil || !result.Saved || result.Submitted != 1 {
		t.Fatalf("квитанция не записана: %+v, %v", result, err)
	}
	assertTargetCheck(t, Validate(root, path, "XR-1"), "")
	resume, resumeErr = ResumeCheck(root, path, "XR-1", "")
	if resumeErr != nil || resume.OnlyObserver || len(resume.Observations) != 0 {
		t.Fatalf("прежняя причина после принятия квитанции: %+v, %v", resume, resumeErr)
	}
	if _, remaining, err := RuntimeTargets(root, "XR-1"); err != nil || len(remaining) != 0 {
		t.Fatalf("назначение осталось открытым: %v, %v", remaining, err)
	}
}

func TestRuntimePublicationUsesPendingCallAndOwnBatch(t *testing.T) {
	root, path, commit, candidate := publicationAuditFixture(t)
	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := findTargetRule(t, &report, namingRule)
	rule.Result = "pending"
	rule.Evidence[1].Result, rule.Evidence[1].Kind = "pending", "contract"
	rule.Evidence[1].Facts = map[string][]ReviewFact{
		"question": {{Location: rule.Evidence[1].Location, Text: "Как потребитель проверяет результат?"}},
	}
	rule.Evidence[2].Result, rule.Evidence[2].Kind = "pending", "contract"
	rule.Evidence[2].ObjectComparison, rule.Evidence[2].WriteEvidence = nil, nil
	rule.Evidence[2].Facts = map[string][]ReviewFact{
		"question": {{Location: candidate.Location, Text: "Как прочитать файл после публикации?"}},
	}
	save(t, path, report)
	resume, resumeErr := ResumeCheck(root, path, "XR-1", "")
	if resumeErr == nil || resume.OnlyObserver || len(resume.Observations) != 1 ||
		len(resume.Observations[0].Targets) != 1 || resume.Observations[0].Targets[0].Object != candidate.Object {
		t.Fatalf("результат функции должен остаться отдельной работой: %+v, %v", resume, resumeErr)
	}
	sha, targets, err := RuntimeTargets(root, "XR-1")
	batches := RuntimeBatches(targets)
	if err != nil || sha != commit || len(batches) != 2 || len(batches[0]) != 1 || len(batches[1]) != 1 {
		t.Fatalf("проверки должны идти отдельными партиями: %v, %v", batches, err)
	}
	if batches[0][0] != (RuntimeTarget{Object: candidate.Object, Check: "result"}) ||
		batches[1][0] != (RuntimeTarget{Object: candidate.Object, Check: "writes", Observation: runtimeHardLinkObservation, Location: candidate.Location}) {
		t.Fatalf("партии не совпадают с открытыми проверками: %v", batches)
	}
	scope := runtimeScope{head: sha, targets: targets}
	assertTargetCheck(t, matchRuntimeAssignment(scope, sha, targets), "партией")
	for _, batch := range batches {
		assertTargetCheck(t, matchRuntimeAssignment(scope, sha, batch), "")
	}
	incorrect := batches[1][0]
	incorrect.Location = "publication.go:4"
	assertTargetCheck(t, matchRuntimeAssignment(scope, sha, []RuntimeTarget{incorrect}), "партией")
}

func TestAgentctlAttestRecordsPublication(t *testing.T) {
	cache := publicationGoCache(t)
	root, path, commit, candidate := publicationAuditFixture(t)
	_, targets, err := RuntimeTargets(root, "XR-1")
	if err != nil || len(targets) != 1 || targets[0].Observation != runtimeHardLinkObservation {
		t.Fatalf("нет назначения публикации: %v, %v", targets, err)
	}
	original := encodeRuntimePacket(t, []Evidence{candidate})
	entry, run := publicationFixturePacket(t, root, commit, candidate, cache)
	if after := encodeRuntimePacket(t, []Evidence{candidate}); !bytes.Equal(original, after) {
		t.Fatal("подготовка квитанции изменила исходную запись")
	}
	setPublicationPayload(t, entry, run)
	runRuntimeFixtureCLI(t, root, path, publicationFixtureKey(t), commit, targets, []Evidence{entry}, false, "--required", "--object", entry.Object)
	assertTargetCheck(t, Validate(root, path, "XR-1"), "")

	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	card := filepath.Join(root, "docs", "tasks", "XR-1.md")
	head := gitT(t, root, "rev-parse", "HEAD")
	write(t, card, string(readRuntimeAudit(t, card))+"\n## Ревью\n\nУровень 2 до "+head[:12]+": проверена публикация.\n")
	gitT(t, root, "checkout", "-qb", "xr-1")
	gitT(t, root, "add", "--", path, card)
	gitT(t, root, "commit", "-qm", "docs: XR-1 record publication receipt")

	gate := buildPublicationGate(t)
	checkPublicationGate(t, gate, root, report.BaseSHA, "")
	architecture := findTargetRule(t, &report, "common-architecture:ARCH-013")
	architecture.Result = "pending"
	architecture.Reason = "Ограничение времени ещё не подтверждено."
	save(t, path, report)
	gitT(t, root, "add", "--", path)
	gitT(t, root, "commit", "-qm", "docs: XR-1 leave architecture open")
	checkPublicationGate(t, gate, root, report.BaseSHA, "ARCH-013")
}

func TestAgentctlAttestRecordsPublicationFailures(t *testing.T) {
	root, path, commit, candidate := publicationAuditFixture(t)
	_, targets, err := RuntimeTargets(root, "XR-1")
	if err != nil || len(targets) != 1 {
		t.Fatalf("нет назначения публикации: %v, %v", targets, err)
	}
	entry, run := publicationFixturePacket(t, root, commit, candidate, publicationGoCache(t))
	setPublicationPayload(t, entry, run)
	runRuntimeFixtureCLI(t, root, path, publicationFixtureKey(t), commit, targets, []Evidence{entry}, true, "--required")
}

func buildPublicationGate(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "shipctl")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, ".")
	cmd.Dir = filepath.Join("..", "..", "tools", "shipctl")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("сборка shipctl: %v\n%s", err, out)
	}
	return bin
}

func checkPublicationGate(t *testing.T, bin, root, base, want string) {
	t.Helper()
	release := gitT(t, root, "rev-parse", "HEAD")
	main := gitT(t, root, "rev-parse", "refs/heads/main")
	cmd := exec.CommandContext(t.Context(), bin, "-C", root, "push", "--check-only", base, release, "refs/heads/main")
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(string(out), want)) {
		t.Fatalf("решение shipctl для %s: %v\n%s", release, err, out)
	}
	if current := gitT(t, root, "rev-parse", "refs/heads/main"); current != main {
		t.Fatalf("проверка изменила основную ветку: %s / %s", current, main)
	}
	t.Logf("shipctl --check-only %s: %s", release, out)
}

func publicationFixturePacket(t *testing.T, root, commit string, entry Evidence, cache string) (Evidence, nameRuntimePublicationRecord) {
	t.Helper()
	runs := observePublicationFixture(t, root, commit, cache)
	words := []NameProofWord{{Word: "Path", Role: "object",
		Fact: ReviewFact{Location: entry.Location, Quote: "os.Link(temp, path)", Value: "path", Text: "Назначение публикации."}}}
	run := nameRuntimePublicationRecord{Version: runtimePublicationVersion, Task: "XR-1", Commit: commit,
		Object: entry.Object, Declaration: "publication.go:3", At: entry.Location,
		Call: "os.Link(temp, path)", Source: "temp", Destination: "path", Published: runs[0], Occupied: runs[1],
		Expected: []string{"Path"}, Words: words}
	write := *entry.WriteEvidence
	write.Value, write.File = run.Source, nil
	comparison := *entry.ObjectComparison
	comparison.Proof = &NameObjectProof{Expression: run.Call, Words: words, Runtime: &NameRuntimeProof{}}
	entry.WriteEvidence, entry.ObjectComparison = &write, &comparison
	return entry, run
}

func publicationFixtureKey(t *testing.T) string {
	t.Helper()
	key := nameRuntimeTestKey(t)
	allowed := filepath.Join(t.TempDir(), "allowed")
	writeNameRuntimeAllowed(t, allowed, key)
	t.Setenv(nameRuntimeSigners, allowed)
	return key
}

func publicationGoCache(t *testing.T) string {
	t.Helper()
	data, err := exec.Command("go", "env", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(bytes.TrimSpace(data))
}

func setPublicationPayload(t *testing.T, entry Evidence, run nameRuntimePublicationRecord) {
	t.Helper()
	data, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	entry.ObjectComparison.Proof.Runtime.Payload = string(data)
}
