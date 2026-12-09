package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/uigate"
)

func enableShipUI(t *testing.T, root string) {
	t.Helper()
	body, err := json.Marshal(uigate.Policy{Version: uigate.Version, BoardCommit: gitT(t, root, "rev-parse", "HEAD")})
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, uigate.PolicyPath, string(body)+"\n")
	gitT(t, root, "add", "--", uigate.PolicyPath)
	gitT(t, root, "commit", "-qm", "docs: включить допуск UI")
}

func writeShipUI(t *testing.T, root, id string, record uigate.Record) {
	t.Helper()
	path := "docs/tasks/" + id + ".md"
	doc, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	updated, err := uigate.DocumentWithRecord(string(doc), record)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, path, updated)
	gitT(t, root, "add", "--", path)
	gitT(t, root, "commit", "-qm", "docs(tasks): "+id+" основание допуска UI")
}

const chosenMock = "mock.html"

func approveShipUI(t *testing.T, root string) {
	t.Helper()
	write(t, root, chosenMock, "<button id=save>Сохранить</button>\n")
	gitT(t, root, "add", "--", chosenMock)
	gitT(t, root, "commit", "-qm", "docs: выбрать макет")
	record := uigate.Record{Classification: uigate.Classification{
		Version: uigate.Version, Role: uigate.Implementation, Basis: uigate.Design,
		Subject: &uigate.Subject{
			Summary: "Сохранение профиля", Scenarios: map[string]string{"save": "Пользователь сохраняет профиль"},
			Elements: map[string]string{"save": "Кнопка сохранения"}, Constraints: map[string]string{"focus": "Фокус остаётся доступным"},
			Consumers: map[string]string{"profile": "Страница профиля"}, Changes: map[string]string{"save": "Внешний вид кнопки"},
		},
		Material: &uigate.Material{
			Commit: gitT(t, root, "rev-parse", "HEAD"), Files: []string{chosenMock},
			Elements: map[string]string{"save": chosenMock + "#save"}, View: "Открыть макет профиля",
		},
	}}
	files, err := uigate.ReadMaterial(root, *record.Material)
	if err != nil {
		t.Fatal(err)
	}
	in := uigate.Input{Task: "XR-001", Record: &record, Files: files}
	snapshot, err := uigate.PrepareSnapshot(in)
	if err != nil {
		t.Fatal(err)
	}
	record.Presented = &snapshot
	record, err = uigate.RecordAnswer(in, snapshot.ID, uigate.Approve, "человек", "сообщение 17", "Принимаю редакцию.", time.Unix(20, 0))
	if err != nil {
		t.Fatal(err)
	}
	writeShipUI(t, root, "XR-001", record)
	admission := uigate.LoadAdmission(root, root, "XR-001")
	if admission.Proof == nil {
		t.Fatalf("нет допущенного снимка для записи в Git: %+v", admission.Result)
	}
	record.Admissions = append(record.Admissions, *admission.Proof)
	writeShipUI(t, root, "XR-001", record)
}

func uiRefusal(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), ", "+code+")") {
		t.Fatalf("ждали код %s, получено %v", code, err)
	}
}

func TestUIStartRefusalPreservesBoardAndWindow(t *testing.T) {
	root, callLog := setup(t, "", "")
	write(t, root, "docs/tasks/XR-002.md", "# XR-002: задача\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-002 файл задачи")
	enableShipUI(t, root)
	altHome(t, altEnv("https://endpoint.example/anthropic"))
	editorLog := stubEditor(t)
	state := gitT(t, root, "status", "--porcelain")
	trees := gitT(t, root, "worktree", "list", "--porcelain")
	head := gitT(t, root, "rev-parse", "HEAD")
	_, err := cmdStart(root, StartParams{ID: "XR-002"})
	uiRefusal(t, err, "classification-required")
	_, err = cmdCode(root, CodeParams{ID: "XR-002"})
	uiRefusal(t, err, "classification-required")
	if head != gitT(t, root, "rev-parse", "HEAD") || state != gitT(t, root, "status", "--porcelain") ||
		trees != gitT(t, root, "worktree", "list", "--porcelain") || gitT(t, root, "branch", "--list", "xr-002*") != "" {
		t.Fatal("отказ создал ветку или дерево либо поменял доску")
	}
	for _, path := range []string{callLog, editorLog} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("отказ вызвал taskctl или редактор: %s, %v", path, err)
		}
	}
}

func TestUIStartRejectsChangedMaterialInExistingBranch(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	enableShipUI(t, root)
	approveShipUI(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "code.txt")
	wt := treePath(root, "XR-001")
	write(t, wt, chosenMock, "переделанный макет\n")
	gitT(t, wt, "commit", "-qam", "docs: заменить макет без согласия")
	head := gitT(t, wt, "rev-parse", "HEAD")
	for _, live := range []bool{true, false} {
		if !live {
			gitT(t, root, "worktree", "remove", wt)
		}
		trees := gitT(t, root, "worktree", "list", "--porcelain")
		_, err := cmdStart(root, StartParams{ID: "XR-001"})
		uiRefusal(t, err, "material-changed")
		if head != gitT(t, root, "rev-parse", "xr-001-fix") || trees != gitT(t, root, "worktree", "list", "--porcelain") {
			t.Fatal("отказ start поменял ветку или дерево")
		}
	}
}

func TestUIMergeRechecksMaterialAfterTests(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	enableShipUI(t, root)
	approveShipUI(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "code.txt")
	wt := treePath(root, "XR-001")
	board, err := os.ReadFile(filepath.Join(root, "docs/TASKS.md"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "docs/TASKS.md", string(board)+"\n<!-- Соседняя правка доски -->\n")
	gitT(t, root, "add", "--", "docs/TASKS.md")
	gitT(t, root, "commit", "-qm", "docs: независимая правка перед слиянием")
	main := gitT(t, root, "rev-parse", "main")
	head := gitT(t, wt, "rev-parse", "HEAD")
	trees := gitT(t, root, "worktree", "list", "--porcelain")
	test := fmt.Sprintf("printf changed > %q", filepath.Join(wt, chosenMock))
	_, err = cmdMerge(root, MergeParams{ID: "XR-001", Test: test, Train: true})
	uiRefusal(t, err, "material-changed")
	if main != gitT(t, root, "rev-parse", "main") || head != gitT(t, wt, "rev-parse", "HEAD") ||
		trees != gitT(t, root, "worktree", "list", "--porcelain") {
		t.Fatal("отказ после прогона изменил main, ветку или состав деревьев")
	}
	if data, err := os.ReadFile(filepath.Join(wt, chosenMock)); err != nil || string(data) != "changed" {
		t.Fatalf("отказ затёр свежую правку макета: %q %v", data, err)
	}
}

func TestUIShipRefusalDoesNotDeploy(t *testing.T) {
	root, callLog := setup(t, rowInProg, "")
	enableShipUI(t, root)
	approveShipUI(t, root)
	branchWithFix(t, root)
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatalf("согласованная правка не попала в поезд: %v", err)
	}
	write(t, root, chosenMock, "переделанный макет\n")
	tag := gitT(t, root, "rev-parse", deployTag)
	head := gitT(t, root, "rev-parse", "HEAD")
	marker := filepath.Join(t.TempDir(), "deployed")
	_, err := cmdShip(root, ShipParams{Deploy: fmt.Sprintf("touch %q", marker)})
	uiRefusal(t, err, "material-changed")
	if tag != gitT(t, root, "rev-parse", deployTag) || head != gitT(t, root, "rev-parse", "HEAD") {
		t.Fatal("отказ выката поменял тег или main")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("после отказа выкат был запущен: %v", err)
	}
	if calls, _ := os.ReadFile(callLog); strings.Contains(string(calls), "move XR-001 check") {
		t.Fatalf("после отказа запрошен перевод доски: %s", calls)
	}
}

func TestUIQueueSkipsBlockedAdmission(t *testing.T) {
	root := queueSetup(t)
	enableShipUI(t, root)
	writeShipUI(t, root, "XR-007", uigate.Record{Classification: uigate.Classification{
		Version: uigate.Version, Role: uigate.None, Reason: "Меняется внутреннее хранение", Verification: "Проверить запись",
	}})
	ready := treePath(root, "XR-007")
	gitT(t, ready, "rebase", "main")
	completeReviewAudit(t, ready, "XR-007", true)
	head := gitT(t, root, "rev-parse", "xr-001-fix")
	out, err := cmdQueue(root, QueueParams{Drain: true, Test: "true"})
	if err != nil || !strings.Contains(out, "XR-007 слита очередью") || !strings.Contains(out, "classification-required") {
		t.Fatalf("непрошедшая строка держит независимую ветку: %q, %v", out, err)
	}
	if head != gitT(t, root, "rev-parse", "xr-001-fix") {
		t.Fatal("очередь изменила ветку без допуска")
	}
}
