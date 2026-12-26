package reviewaudit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRefreshRetainsAwaitingPublication(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		pending, shiftDeclaration bool
	}{
		{name: "unsigned proposal"},
		{name: "pending question", pending: true},
		{name: "moved declaration", pending: true, shiftDeclaration: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path, previous, candidate := publicationAuditFixture(t)
			if tc.pending {
				report, err := readReport(path)
				if err != nil {
					t.Fatal(err)
				}
				rule := findTargetRule(t, &report, namingRule)
				rule.Evidence[len(rule.Evidence)-1] = Evidence{
					Object: candidate.Object, Check: "writes", Result: "pending", Kind: "contract",
					Location: candidate.Location, Observation: "Нужно наблюдение публикации.",
					Facts: map[string][]ReviewFact{"question": {{Location: candidate.Location, Text: "Как файл читается по конечному пути?"}}},
				}
				save(t, path, report)
			}
			_, targets, err := RuntimeTargets(root, "XR-1")
			if err != nil || len(targets) != 1 || targets[0].Observation != runtimeHardLinkObservation {
				t.Fatalf("исходное наблюдение: %v, %v", targets, err)
			}
			write(t, filepath.Join(root, "extra.go"), "package sample\nfunc unrelated() {}\n")
			gitT(t, root, "add", "extra.go")
			if tc.shiftDeclaration {
				write(t, filepath.Join(root, "publication.go"), strings.Replace(publicationFixtureSource, "\nfunc writePath", "\n\nfunc writePath", 1))
				gitT(t, root, "add", "publication.go")
			}
			gitT(t, root, "commit", "-qm", "add independent function during observer wait")
			if _, err := Create(root, path, "XR-1", "", true); err != nil {
				t.Fatal(err)
			}
			sha, updated, err := RuntimeTargets(root, "XR-1")
			if err != nil || sha == previous || len(updated) != 1 || updated[0].Observation != runtimeHardLinkObservation {
				t.Fatalf("ожидавшее наблюдение на новой ревизии: %s %v, %v", sha, updated, err)
			}
			if tc.shiftDeclaration {
				if updated[0].Object != "publication.go:4#writePath" || updated[0].Location != "publication.go:6" {
					t.Fatalf("ожидание не привязано к сдвинувшемуся объявлению: %v", updated)
				}
			} else if !slices.Equal(updated, targets) {
				t.Fatalf("независимое изменение сместило прежнее наблюдение: %v / %v", updated, targets)
			}
		})
	}
}

func TestRefreshRequestsPublicationForCurrentSHAAndKey(t *testing.T) {
	cache := publicationGoCache(t)
	root, path, commit, template := publicationAuditFixture(t)
	_, targets, err := RuntimeTargets(root, "XR-1")
	if err != nil {
		t.Fatal(err)
	}
	previous, run := publicationFixturePacket(t, root, commit, template, cache)
	setPublicationPayload(t, previous, run)
	oldKey := publicationFixtureKey(t)
	signer := func(key string) func([]byte) (string, error) {
		return func(payload []byte) (string, error) { return signRuntimePayload(t, key, payload), nil }
	}
	recorded, err := AttestRuntime(root, "XR-1", commit, "independent-reviewer", targets,
		encodeRuntimePacket(t, []Evidence{previous}), signer(oldKey))
	if err != nil || !recorded.Saved {
		t.Fatalf("прежняя квитанция: %+v, %v", recorded, err)
	}
	callFile := filepath.Join(root, "publication.go")
	body, err := os.ReadFile(callFile)
	if err != nil {
		t.Fatal(err)
	}
	relocated := strings.Replace(string(body), "\n\treturn os.Link", "\n\n\treturn os.Link", 1)
	if relocated == string(body) {
		t.Fatal("контроль не переместил вызов os.Link")
	}
	write(t, callFile, relocated)
	gitT(t, root, "add", "publication.go")
	gitT(t, root, "commit", "-qm", "new source revision")
	currentKey := publicationFixtureKey(t)
	if _, err := Create(root, path, "XR-1", "", true); err != nil {
		t.Fatal(err)
	}
	updated, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	if containsRuntimeProof(updated) {
		t.Fatal("в новый снимок попала прежняя подпись")
	}
	sha, targets, err := RuntimeTargets(root, "XR-1")
	if err != nil || sha == commit || len(targets) != 1 || targets[0].Object != template.Object ||
		targets[0].Observation != runtimeHardLinkObservation || targets[0].Location == template.Location {
		t.Fatalf("нет назначения на текущую ревизию и место вызова: %s %v, %v", sha, targets, err)
	}
	if !slices.ContainsFunc(updated.Refresh.Checks, func(check AuditRefreshCheck) bool {
		return check.Object == template.Object && check.Check == "writes" && check.Result == "observe"
	}) {
		t.Fatalf("перезапрос потерял причину: %+v", updated.Refresh)
	}
	stale, err := AttestRuntime(root, "XR-1", commit, "independent-reviewer", targets,
		encodeRuntimePacket(t, []Evidence{previous}), func([]byte) (string, error) {
			t.Fatal("прежняя ревизия дошла до подписанта")
			return "", nil
		})
	if err == nil || stale.Saved || !strings.Contains(err.Error(), "отличается от HEAD") {
		t.Fatalf("пакет прежней ревизии не отклонён: %+v, %v", stale, err)
	}

	// Another refresh before the observer returns still leaves the same
	// open target for the coordinator and carries no approval.
	if _, err := Create(root, path, "XR-1", "", true); err != nil {
		t.Fatal(err)
	}
	if _, retry, err := RuntimeTargets(root, "XR-1"); err != nil || !slices.Equal(retry, targets) {
		t.Fatalf("повтор потерял открытое наблюдение: %v, %v", retry, err)
	}
	dirty := filepath.Join(root, "dirty.go")
	write(t, dirty, "package sample\n")
	if _, invalid, err := RuntimeTargets(root, "XR-1"); err == nil || len(invalid) != 0 {
		t.Fatalf("наблюдатель получил доступ к незакоммиченному снимку: %v, %v", invalid, err)
	}
	if err := os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	freshTemplate := template
	freshTemplate.Location = targets[0].Location
	freshTemplate.WriteEvidence.WriteAt = targets[0].Location
	freshTemplate.ObjectComparison.ActualAt = targets[0].Location
	fresh, freshRun := publicationFixturePacket(t, root, sha, freshTemplate, cache)
	setPublicationPayload(t, fresh, freshRun)
	packet := encodeRuntimePacket(t, []Evidence{fresh})
	rejected, err := AttestRuntime(root, "XR-1", sha, "independent-reviewer", targets, packet, signer(oldKey))
	if err != nil || rejected.Saved || len(rejected.Issues) != 1 {
		t.Fatalf("старый ключ принят на новом снимке: %+v, %v", rejected, err)
	}
	recorded, err = AttestRuntime(root, "XR-1", sha, "independent-reviewer", targets, packet, signer(currentKey))
	if err != nil || !recorded.Saved {
		t.Fatalf("новая квитанция отклонена: %+v, %v", recorded, err)
	}
	if _, remaining, err := RuntimeTargets(root, "XR-1"); err != nil || len(remaining) != 0 {
		t.Fatalf("после новой подписи осталось назначение: %v, %v", remaining, err)
	}
	if _, err := RefreshAudit(root, path, "XR-1", "", ""); err != nil {
		t.Fatal(err)
	}
	refreshed, err := readReport(path)
	if err != nil || containsRuntimeProof(refreshed) {
		t.Fatalf("обновление на том же HEAD сохранило подпись: %v", err)
	}
	if current, pending, err := RuntimeTargets(root, "XR-1"); err != nil || current != sha || !slices.Equal(pending, targets) {
		t.Fatalf("после обновления нет запроса на тот же HEAD: %s %v, %v", current, pending, err)
	}
	write(t, callFile, strings.Replace(relocated, "os.Link", "os.Rename", 1))
	gitT(t, root, "add", "publication.go")
	gitT(t, root, "commit", "-qm", "replace publication operation")
	if _, err := Create(root, path, "XR-1", "", true); err != nil {
		t.Fatal(err)
	}
	if _, remaining, err := RuntimeTargets(root, "XR-1"); err != nil || len(remaining) != 0 {
		t.Fatalf("устаревший вызов породил новое назначение: %v, %v", remaining, err)
	}
}

func TestRefreshKeepsVerifiedStaticEvidenceAcrossIndependentGoChange(t *testing.T) {
	root, path, entry := refreshAssignmentFixture(t)
	write(t, filepath.Join(root, "other", "value.go"), "package other\nfunc total() int { return 3 }\n")
	gitT(t, root, "add", "other")
	gitT(t, root, "commit", "-qm", "independent change")

	begin := time.Now()
	out, err := Create(root, path, "XR-1", "", true)
	refreshTime := time.Since(begin)
	if err != nil {
		t.Fatal(err)
	}
	r, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := findTargetRule(t, &r, namingRule)
	if len(rule.Evidence) != 1 || rule.Evidence[0].Object != entry.Object || rule.Evidence[0].Check != "writes" {
		t.Fatalf("доказательство независимой цели исчезло: %+v\n%s", rule.Evidence, out)
	}
	if rule.Result != "pending" || r.Architecture.Result != "pending" || !strings.Contains(out, entry.Object) {
		t.Fatalf("обновление засчитало итог или скрыло перенос: %+v\n%s", rule, out)
	}
	progress, err := NameProgress(root, path, "XR-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if progress.Refresh == nil || len(progress.Refresh.Checks) != 1 || progress.Refresh.Checks[0].Result != "reused" {
		t.Fatalf("нет причины переноса в audit-progress: %+v", progress.Refresh)
	}
	cleanRoot, cleanPath := cleanRefreshFixture(t, root)
	begin = time.Now()
	if _, err := Create(cleanRoot, cleanPath, "XR-1", r.BaseSHA, false); err != nil {
		t.Fatal(err)
	}
	recorded := recordRefreshEvidence(t, cleanRoot, cleanPath, entry)
	logRefreshComparison(t, progress, recorded.Progress, refreshTime, time.Since(begin), 1)
	cleanReport, err := readReport(cleanPath)
	if err != nil {
		t.Fatal(err)
	}
	if clean := findTargetRule(t, &cleanReport, namingRule); !reflect.DeepEqual(clean.Evidence, rule.Evidence) {
		t.Fatalf("перенос и чистый прогон расходятся: %+v / %+v", rule.Evidence, clean.Evidence)
	}
	for _, f := range progress.OpenFiles {
		for _, goal := range f.Goals {
			if goal.Object == entry.Object {
				if slices.Contains(goal.MissingChecks, "writes") || slices.Contains(goal.RejectedChecks, "writes") {
					t.Fatalf("перенесённая запись не подтверждена: %+v", goal)
				}
				return
			}
		}
	}
	t.Fatal("цель пропала из перечня обязательного аудита")
}

func TestRefreshReopensEvidenceWhenItsInputsChange(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(t *testing.T, root, path string)
	}{
		{"indirect helper", func(t *testing.T, root, _ string) {
			write(t, filepath.Join(root, "stable/policy.go"), "package sample\nfunc clamp(n int) int { return sanitize(n) }\nfunc sanitize(n int) int { return n + 1 }\n")
			gitT(t, root, "add", "stable")
			gitT(t, root, "commit", "-qm", "new helper behavior")
		}},
		{"consumer", func(t *testing.T, root, _ string) {
			file := filepath.Join(root, "stable/store.go")
			body, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			write(t, file, strings.Replace(string(body), "return chosen.value", "return chosen.value + 1", 1))
			gitT(t, root, "add", "stable")
			gitT(t, root, "commit", "-qm", "new consumer")
		}},
		{"rename", func(t *testing.T, root, _ string) {
			gitT(t, root, "mv", "stable/store.go", "stable/constructor.go")
			gitT(t, root, "commit", "-qm", "rename producer")
		}},
		{"removal", func(t *testing.T, root, _ string) {
			gitT(t, root, "rm", "stable/store.go")
			gitT(t, root, "commit", "-qm", "remove producer")
		}},
		{"rule", func(t *testing.T, _, _ string) {
			write(t, filepath.Join(os.Getenv("DEVKIT_HOME"), "RULES.style.md"), "- **STYLE-001.** Смысл символа определяется контрактом.\n")
		}},
		{"ignored config", func(t *testing.T, root, _ string) {
			write(t, filepath.Join(root, ".git", "info", "exclude"), ".devkit/review.conf\n")
			write(t, filepath.Join(root, ".devkit", "review.conf"), "# new review settings\n")
		}},
		{"dirty checkout", func(t *testing.T, root, _ string) {
			write(t, filepath.Join(root, "other.go"), "package sample\nfunc work() {}\n")
		}},
		{"changed package with unresolved dependencies", func(t *testing.T, root, _ string) {
			write(t, filepath.Join(root, "other/value.go"), "package other\nimport \"fmt\"\nfunc value() string { return fmt.Sprint(2) }\n")
			gitT(t, root, "add", "other")
			gitT(t, root, "commit", "-qm", "change with an import")
		}},
		{"verified by another executable", func(t *testing.T, _, path string) {
			report, err := readReport(path)
			if err != nil {
				t.Fatal(err)
			}
			report.StaticReview.Checker = "different checker"
			save(t, path, report)
		}},
		{"report from before reuse", func(t *testing.T, _, path string) {
			report, err := readReport(path)
			if err != nil {
				t.Fatal(err)
			}
			report.StaticReview = nil
			save(t, path, report)
		}},
		{"evidence rejected on recheck", func(t *testing.T, _, path string) {
			report, err := readReport(path)
			if err != nil {
				t.Fatal(err)
			}
			findTargetRule(t, &report, namingRule).Evidence[0].WriteEvidence.Value = "other.value"
			save(t, path, report)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path, entry := refreshAssignmentFixture(t)
			tc.edit(t, root, path)
			begin := time.Now()
			out, err := Create(root, path, "XR-1", "", true)
			refreshTime := time.Since(begin)
			if err != nil {
				t.Fatal(err)
			}
			report, err := readReport(path)
			if err != nil {
				t.Fatal(err)
			}
			rule := findTargetRule(t, &report, namingRule)
			if len(rule.Evidence) != 0 || !strings.Contains(out, "STYLE-001") {
				t.Fatalf("проверка должна открыться: %+v\n%s", rule.Evidence, out)
			}
			want := "recheck"
			if tc.name == "rename" || tc.name == "removal" {
				want = "removed"
			}
			if report.Refresh == nil || len(report.Refresh.Checks) != 1 ||
				report.Refresh.Checks[0].Result != want || report.Refresh.Checks[0].Reason == "" {
				t.Fatalf("потеряна причина перепроверки: %+v", report.Refresh)
			}
			if tc.name == "indirect helper" {
				progress, err := NameProgress(root, path, "XR-1", "", "")
				if err != nil {
					t.Fatal(err)
				}
				cleanRoot, cleanPath := cleanRefreshFixture(t, root)
				begin = time.Now()
				if _, err := Create(cleanRoot, cleanPath, "XR-1", report.BaseSHA, false); err != nil {
					t.Fatal(err)
				}
				cleanTime := time.Since(begin)
				clean, err := NameProgress(cleanRoot, cleanPath, "XR-1", "", "")
				if err != nil {
					t.Fatal(err)
				}
				logRefreshComparison(t, progress, &clean, refreshTime, cleanTime, 0)
				if !reflect.DeepEqual(progress.OpenFiles, clean.OpenFiles) {
					t.Fatalf("списки открытых подпроверок расходятся: %+v / %+v", progress.OpenFiles, clean.OpenFiles)
				}
				entry.Observation = "New присваивает результат clamp, который теперь увеличивает вход через sanitize. Потребитель читает поле того же экземпляра."
				updated := recordRefreshEvidence(t, root, path, entry)
				recreated := recordRefreshEvidence(t, cleanRoot, cleanPath, entry)
				if !reflect.DeepEqual(updated.Progress.OpenFiles, recreated.Progress.OpenFiles) {
					t.Fatalf("после новой записи открытые подпроверки расходятся: %+v / %+v",
						updated.Progress.OpenFiles, recreated.Progress.OpenFiles)
				}
				currentReport, err := readReport(path)
				if err != nil {
					t.Fatal(err)
				}
				freshReport, err := readReport(cleanPath)
				if err != nil {
					t.Fatal(err)
				}
				currentRule, freshRule := findTargetRule(t, &currentReport, namingRule), findTargetRule(t, &freshReport, namingRule)
				if !reflect.DeepEqual(currentRule.Evidence, freshRule.Evidence) {
					t.Fatalf("новые доказательства не совпадают: %+v / %+v", currentRule.Evidence, freshRule.Evidence)
				}
			}
		})
	}
}

func cleanRefreshFixture(t *testing.T, root string) (string, string) {
	t.Helper()
	cleanRoot := filepath.Join(t.TempDir(), "project")
	gitT(t, root, "clone", "--quiet", "--shared", "--", root, cleanRoot)
	cleanPath, err := Path(cleanRoot, "XR-1", true)
	if err != nil {
		t.Fatal(err)
	}
	return cleanRoot, cleanPath
}

func logRefreshComparison(t *testing.T, refresh NameProgressState, clean *NameProgressState, refreshTime, cleanTime time.Duration, records int) {
	t.Helper()
	if clean == nil || clean.TargetsTotal != refresh.TargetsTotal || clean.Closed != refresh.Closed ||
		clean.Missing != refresh.Missing || clean.Rejected != refresh.Rejected || clean.Pending != refresh.Pending {
		t.Fatalf("счётчики обновления и чистого аудита расходятся: %+v / %+v", refresh, clean)
	}
	t.Logf("обновление %s, чистый снимок с %d новыми записями %s; закрыто %d из %d, незаполнено %d",
		refreshTime, records, cleanTime, refresh.Closed, refresh.TargetsTotal, refresh.Missing)
	for _, check := range refresh.Refresh.Checks {
		t.Logf("%s / %s: %s (%s)", check.Object, check.Check, check.Result, check.Reason)
	}
}

func recordRefreshEvidence(t *testing.T, root, path string, entry Evidence) NameEvidenceBatchResult {
	t.Helper()
	body, err := json.Marshal([]Evidence{entry})
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "evidence.json")
	write(t, input, string(body))
	result, err := RecordNameEvidenceBatch(root, path, "XR-1", input, "", "")
	if err != nil || !result.Saved || len(result.Issues) != 0 || result.Progress == nil {
		t.Fatalf("запись доказательства на стенде обновления: %+v, %v", result, err)
	}
	return result
}

func refreshAssignmentFixture(t *testing.T) (string, string, Evidence) {
	t.Helper()
	root, path := fixture(t)
	const file = "stable/store.go"
	code := strings.Replace(nameNewFixture, " store := &Store{}", " value = clamp(value)\n store := &Store{}", 1)
	write(t, filepath.Join(root, file), code)
	write(t, filepath.Join(root, "stable", "policy.go"), "package sample\nfunc clamp(n int) int { return sanitize(n) }\nfunc sanitize(n int) int { return n }\n")
	gitT(t, root, "add", "stable")
	gitT(t, root, "commit", "-qm", "constructor")
	if _, err := Create(root, path, "XR-1", "HEAD^", false); err != nil {
		t.Fatal(err)
	}
	ref := func(snippet string) string {
		t.Helper()
		for i, line := range strings.Split(code, "\n") {
			if strings.Contains(line, snippet) {
				return fmt.Sprintf("%s:%d", file, i+1)
			}
		}
		t.Fatalf("не найдена строка %q", snippet)
		return ""
	}
	entry := nameNewEntry(ref, "chosen.value")
	recordRefreshEvidence(t, root, path, entry)
	return root, path, entry
}
