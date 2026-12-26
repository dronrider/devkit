package reviewaudit

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func incrementalFixture(t *testing.T) (root, path, base string, report Report) {
	t.Helper()
	root, path = fixture(t)
	write(t, filepath.Join(root, "dep.go"), "package sample\n\nconst value = 1\n")
	gitT(t, root, "add", "dep.go")
	gitT(t, root, "commit", "-qm", "add dependency to base")
	base = gitT(t, root, "rev-parse", "HEAD")
	write(t, filepath.Join(root, "code.go"), "package sample\n\nfunc inspect() int {\n\treturn value\n}\n")
	write(t, filepath.Join(root, "quiet.go"), "package sample\n\nfunc quiet() bool { return true }\n")
	write(t, filepath.Join(root, "legacy.go"), "package sample\n\nfunc legacy() bool { return true }\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "add review targets")
	if _, err := Create(root, path, "XR-1", base, false); err != nil {
		t.Fatal(err)
	}
	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := indexAuditRules(report.Rules)[namingRule]
	n := 0
	for _, target := range rule.Targets {
		var deps []string
		switch target.Symbol {
		case "inspect":
			deps = []string{"code.go", "dep.go"}
		case "quiet":
			deps = []string{"quiet.go"}
		case "legacy":
		default:
			continue
		}
		n++
		location := target.Location
		if target.Symbol == "inspect" {
			location = "code.go:4"
		}
		rule.Evidence = append(rule.Evidence, Evidence{
			Object: target.Object, Location: target.Location, Check: "meaning", Symbol: target.Symbol,
			Result: "checked", Observation: "Имя соответствует результату.",
			WordChecks:   []WordCheck{{Word: target.Symbol, Meaning: "Проверка", Fact: "Место возврата", Location: location, Result: "checked"}},
			Dependencies: deps,
		})
	}
	if n != 3 {
		t.Fatalf("targets: %+v", rule.Targets)
	}
	rule.Applicability, rule.Result, rule.Reason = "applicable", "pending", "Проверены отдельные имена."
	save(t, path, report)
	return root, path, base, report
}

func TestRefreshTransferPreservesCheckedEvidenceAndRelocatesReferences(t *testing.T) {
	root, path, _, old := incrementalFixture(t)
	write(t, filepath.Join(root, "code.go"), "\n\npackage sample\n\nfunc inspect() int {\n\treturn value\n}\n")
	write(t, filepath.Join(root, "new.go"), "package sample\n\nfunc newTarget() bool { return true }\n")
	gitT(t, root, "add", "code.go", "new.go")
	gitT(t, root, "commit", "-qm", "shift and add a target")
	out, err := RefreshAudit(root, path, "XR-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.PreviousHeadSHA != old.HeadSHA || out.BaseSHA != old.BaseSHA || out.HeadSHA == old.HeadSHA {
		t.Fatalf("неверные ревизии переноса: %+v", out)
	}
	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := indexAuditRules(report.Rules)[namingRule]
	if len(rule.Evidence) != 2 || rule.Result != "pending" {
		t.Fatalf("утрачены или ошибочно закрыты подпроверки: %+v", rule)
	}
	at := slices.IndexFunc(rule.Evidence, func(e Evidence) bool { return e.Symbol == "inspect" })
	if at == -1 {
		t.Fatalf("нет перенесённого имени: %+v", out)
	}
	e := rule.Evidence[at]
	if e.Object != "code.go:5#inspect" || e.Location != "code.go:5" || e.WordChecks[0].Location != "code.go:6" {
		t.Fatalf("не пересчитаны ссылки: %+v", e)
	}
	assertAuditRefreshGoal(t, out.Retained, "#inspect", "meaning", "прошло сверку")
	assertAuditRefreshGoal(t, out.Open, "#newTarget", "meaning", "новая цель")
	assertAuditRefreshGoal(t, out.Open, "#legacy", "meaning", "граница зависимостей")
	assertAuditRefreshGoal(t, out.Open, "#inspect", "writes", "не сохранённое")
	if err := Validate(root, path, "XR-1"); err == nil {
		t.Fatal("готовые подпроверки пропустили незавершённое ревью")
	}
	previous, err := readReport(out.PreviousPath)
	if err != nil || previous.HeadSHA != old.HeadSHA {
		t.Fatalf("прежний отчёт не сохранён: %+v, %v", previous, err)
	}
	body, err := os.ReadFile(path)
	if err != nil || digest(string(body)) != out.AuditSHA {
		t.Fatalf("неверная контрольная сумма отчёта: %v", err)
	}
}

func TestRefreshReopenedMovedTargetCarriesReason(t *testing.T) {
	root, path, _, _ := incrementalFixture(t)
	write(t, filepath.Join(root, "code.go"), "\n\npackage sample\n\nfunc inspect() int {\n\treturn value\n}\n")
	write(t, filepath.Join(root, "dep.go"), "package sample\n\nconst value = 5\n")
	gitT(t, root, "add", "code.go", "dep.go")
	gitT(t, root, "commit", "-qm", "shift target and change dependency")
	out, err := RefreshAudit(root, path, "XR-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	const oldObject, object = "code.go:3#inspect", "code.go:5#inspect"
	if !slices.ContainsFunc(out.Checks, func(check AuditRefreshCheck) bool {
		return check.Object == object && check.PreviousObject == oldObject && check.Check == "meaning" &&
			check.Result == "recheck" && strings.Contains(check.Reason, "изменилась зависимость dep.go")
	}) {
		t.Fatalf("нет решения по сместившейся цели: %+v", out.Checks)
	}
	if !slices.ContainsFunc(out.Open, func(goal AuditRefreshGoal) bool {
		return goal.Object == object && goal.PreviousObject == oldObject && goal.Check == "meaning" &&
			strings.Contains(goal.Reason, "изменилась зависимость dep.go")
	}) {
		t.Fatalf("в остатке потеряна причина перепроверки: %+v", out.Open)
	}
}

func TestRefreshTransferReopensDependencyOnHeadOrRebasedBase(t *testing.T) {
	for _, changeBase := range []bool{false, true} {
		name := "head"
		if changeBase {
			name = "base"
		}
		t.Run(name, func(t *testing.T) {
			root, path, base, old := incrementalFixture(t)
			if changeBase {
				gitT(t, root, "switch", "--detach", base)
			}
			write(t, filepath.Join(root, "dep.go"), "package sample\n\nconst value = 2\n")
			gitT(t, root, "add", "dep.go")
			gitT(t, root, "commit", "-qm", "change only the dependency")
			currentBase := base
			if changeBase {
				currentBase = gitT(t, root, "rev-parse", "HEAD")
				gitT(t, root, "cherry-pick", old.HeadSHA)
				write(t, filepath.Join(root, "dep.go"), "package sample\n\nconst value = 1\n")
				gitT(t, root, "add", "dep.go")
				gitT(t, root, "commit", "-qm", "restore HEAD content across the new base")
				if diff := gitT(t, root, "diff", "--name-only", old.HeadSHA); diff != "" {
					t.Fatalf("контроль требует совпадения дерева HEAD: %s", diff)
				}
			}
			out, err := RefreshAudit(root, path, "XR-1", currentBase, "")
			if err != nil {
				t.Fatal(err)
			}
			reason := "изменилась зависимость dep.go (код)"
			if changeBase {
				reason = "изменилась зависимость dep.go (база)"
			}
			assertAuditRefreshGoal(t, out.Open, "#inspect", "meaning", reason)
			assertAuditRefreshGoal(t, out.Retained, "#quiet", "meaning", "прошло сверку")
		})
	}
}

func TestRefreshTransferRequiresFullReviewAfterTaskOrRuleChange(t *testing.T) {
	for _, name := range []string{"task", "rules"} {
		t.Run(name, func(t *testing.T) {
			root, path, _, _ := incrementalFixture(t)
			var reason string
			if name == "task" {
				write(t, filepath.Join(root, "docs", "tasks", "XR-1.md"), "# Задача\n\n## DoD\n\nДругая проверка.\n")
				reason = "изменилась постановка"
			} else {
				write(t, filepath.Join(os.Getenv("DEVKIT_HOME"), "RULES.style.md"), "# Стиль\n\n- **STYLE-001.** Имя уточняется по назначению.\n")
				reason = "изменились источники правил"
			}
			out, err := RefreshAudit(root, path, "XR-1", "", "")
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Retained) != 0 {
				t.Fatalf("перенос после изменения требований: %+v", out.Retained)
			}
			assertAuditRefreshGoal(t, out.Open, "#inspect", "meaning", reason)
		})
	}
}

func TestRefreshRejectsInvalidOldEvidence(t *testing.T) {
	root, path, _, old := incrementalFixture(t)
	rule := indexAuditRules(old.Rules)[namingRule]
	for i := range rule.Evidence {
		if rule.Evidence[i].Symbol == "inspect" {
			rule.Evidence[i].WordChecks[0].Location = "code.go:99"
		}
	}
	save(t, path, old)
	write(t, filepath.Join(root, "new.go"), "package sample\n")
	gitT(t, root, "add", "new.go")
	gitT(t, root, "commit", "-qm", "unrelated change")
	out, err := RefreshAudit(root, path, "XR-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	assertAuditRefreshGoal(t, out.Open, "#inspect", "meaning", "проверка прежнего свидетельства")
	assertAuditRefreshGoal(t, out.Retained, "#quiet", "meaning", "прошло сверку")
}

func TestRefreshArchivesDirtySnapshotWithoutTransferringEvidence(t *testing.T) {
	root, path, _, old := incrementalFixture(t)
	write(t, filepath.Join(root, "new.go"), "package sample\n")
	out, err := RefreshAudit(root, path, "XR-1", "", "")
	if err != nil || len(out.Retained) != 0 || out.HeadSHA != old.HeadSHA || out.CodeHash == old.CodeHash {
		t.Fatalf("незакоммиченный снимок: %+v, %v", out, err)
	}
	assertAuditRefreshGoal(t, out.Open, "#quiet", "meaning", "код не подтверждён в HEAD")
	previous, err := readReport(out.PreviousPath)
	if err != nil || previous.CodeHash != old.CodeHash {
		t.Fatalf("прежние доказательства потерялись: %+v, %v", previous, err)
	}
}

func TestRefreshTransferKeepsCompleteVerdictOnMetadataCommit(t *testing.T) {
	root, path := fixture(t)
	old := completed(t, root, path)
	gitT(t, root, "add", path)
	gitT(t, root, "commit", "-qm", "save only audit")
	out, err := RefreshAudit(root, path, "XR-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.HeadSHA == old.HeadSHA || len(out.Open) != 0 {
		t.Fatalf("служебный коммит открыл прежние проверки: %+v", out)
	}
	if err := Validate(root, path, "XR-1"); err != nil {
		t.Fatal(err)
	}
}

func assertAuditRefreshGoal(t *testing.T, goals []AuditRefreshGoal, object, check, reason string) {
	t.Helper()
	if !slices.ContainsFunc(goals, func(goal AuditRefreshGoal) bool {
		return goal.Rule == namingRule && strings.HasSuffix(goal.Object, object) &&
			goal.Check == check && strings.Contains(goal.Reason, reason)
	}) {
		var relevant []AuditRefreshGoal
		for _, goal := range goals {
			if goal.Rule == "architecture" || strings.HasSuffix(goal.Object, object) {
				relevant = append(relevant, goal)
			}
		}
		t.Fatalf("нет цели %q, проверка %q, причина %q. Найдено %d целей, связанные: %+v", object, check, reason, len(goals), relevant)
	}
}

func TestRefreshTransferDK1843History(t *testing.T) {
	if os.Getenv("DEVKIT_DK1843_CONTROL") != "1" {
		t.Skip("контроль на полном Git-графе DK-1843 включается через DEVKIT_DK1843_CONTROL=1")
	}
	project := gitT(t, ".", "rev-parse", "--show-toplevel")
	standards, cleanup, err := auditCheckout(project, "344dfc363")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	t.Setenv("DEVKIT_HOME", standards)
	const id = "DK-1843"
	const rel = "docs/tasks/DK-1843.review-audit.json"
	for _, tc := range []struct {
		name, previous, next, base, symbol string
		dependencies                       []string
	}{
		{"resume", "3ffefbf1c", "f4a7417ca", "", "preparedBasis", nil},
		{"rework", "3ffefbf1c", "bbba1505d9", "fdbbf046c", "preparedBasis",
			[]string{"tools/taskctl/preparedsnapshot.go", "internal/draftproposal/"}},
		{"rebase", "631bca276", "e108ad4f6", "fdbbf046c", "hangErr",
			[]string{"internal/gitrun/gitrun.go", "internal/go.mod"}},
		{"signal", "64aa10042", "15a4deee1", "", "hangErr",
			[]string{"internal/gitrun/gitrun.go", "internal/go.mod"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sha := gitT(t, project, "rev-parse", "--verify", tc.next+"^{commit}")
			tree, cleanup, err := auditCheckout(project, sha)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			raw, err := gitRaw(project, "show", tc.previous+":"+rel)
			if err != nil {
				t.Fatal(err)
			}
			report, err := decodeReport(strings.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			prior := indexAuditRules(report.Rules)[namingRule]
			index := slices.IndexFunc(prior.Evidence, func(ev Evidence) bool {
				return ev.Symbol == tc.symbol && ev.Check == "meaning" && ev.Result == "checked"
			})
			if index == -1 {
				t.Fatalf("нет подтверждённого смысла имени %s в историческом отчёте", tc.symbol)
			}
			prior.Evidence[index].Dependencies = tc.dependencies
			path := filepath.Join(tree, rel)
			save(t, path, report)
			out, err := RefreshAudit(tree, path, id, tc.base, "")
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("retained=%d open=%d", len(out.Retained), len(out.Open))
			if len(out.Retained) == 0 && len(out.Open) != 0 {
				t.Logf("архитектурная оценка: %s", out.Open[0].Reason)
			}
			assertAuditRefreshGoal(t, out.Retained, "#"+tc.symbol, "meaning", "прошло сверку")
			if tc.name == "signal" {
				assertAuditRefreshGoal(t, out.Open, "#worker", "meaning", "новая цель")
				fresh, err := readReport(path)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := gitRaw(project, "show", "344dfc363:"+rel)
				if err != nil {
					t.Fatal(err)
				}
				reviewed, err := decodeReport(strings.NewReader(raw))
				if err != nil {
					t.Fatal(err)
				}
				historical := indexAuditRules(reviewed.Rules)[namingRule]
				if len(prior.Objects) != 63 || len(historical.Objects) != 64 {
					t.Fatalf("целей в исторических отчётах: %d и %d, нужны 63 и 64", len(prior.Objects), len(historical.Objects))
				}
				for _, object := range historical.Objects {
					if strings.HasSuffix(object, "#worker") && !slices.Contains(indexAuditRules(fresh.Rules)[namingRule].Objects, object) {
						t.Fatalf("нет нового объекта %s из итогового отчёта", object)
					}
				}
			}
			if tc.name == "resume" {
				for _, rule := range []string{"ARCH-009", "ARCH-012", "ARCH-014", "STYLE-001", "STYLE-011", "STYLE-013", "STYLE-014"} {
					if !slices.ContainsFunc(out.Open, func(goal AuditRefreshGoal) bool {
						return strings.HasSuffix(goal.Rule, ":"+rule) && goal.Object == ""
					}) {
						t.Fatalf("незавершённое правило %s скрыто", rule)
					}
				}
			}
			if err := Validate(tree, path, id); err == nil {
				t.Fatal("инкрементальное продолжение ошибочно стало чистым вердиктом")
			}
		})
	}
	t.Run("final", func(t *testing.T) {
		sha := gitT(t, project, "rev-parse", "--verify", "344dfc363^{commit}")
		tree, cleanup, err := auditCheckout(project, sha)
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		if err := Validate(tree, filepath.Join(tree, rel), id); err != nil {
			t.Fatal(err)
		}
	})
}
