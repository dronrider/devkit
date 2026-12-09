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

func TestUIMergeRefusesDeletedDesignPrerequisite(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	enableShipUI(t, root)
	approveShipUI(t, root)
	targetPath := filepath.Join(root, "docs/tasks/XR-001.md")
	old, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	target, err := uigate.ReadRecord(string(old))
	if err != nil {
		t.Fatal(err)
	}
	source := uigate.Record{Classification: target.Classification}
	source.Role = uigate.Preparation
	source.Reason = "Подготовить макет"
	source.Verification = "Проверить выбранные состояния"
	files, err := uigate.ReadMaterial(root, *source.Material)
	if err != nil {
		t.Fatal(err)
	}
	input := uigate.Input{Task: "XR-999", Record: &source, Files: files}
	snapshot, err := uigate.PrepareSnapshot(input)
	if err != nil {
		t.Fatal(err)
	}
	source.Presented = &snapshot
	source, err = uigate.RecordAnswer(input, snapshot.ID, uigate.Approve, "человек", "реплика 15", "Согласен", time.Unix(20, 0))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := uigate.DocumentWithRecord("## Приёмка\n\n- вид: user\n- барьер «согласие»:\n", source)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "docs/tasks/XR-999.md", doc)
	write(t, root, "docs/TASKS-archive.md", "| XR-999 | Макет [приёмка: user] | task | P2 | 2026-01-01 | [tasks/XR-999.md](tasks/XR-999.md) |\n")
	gitT(t, root, "add", "docs")
	gitT(t, root, "commit", "-qm", "Закрыть макет")
	target.ConsentTask = "XR-999"
	target.Presented, target.Decisions, target.Admissions = nil, nil, nil
	writeShipUI(t, root, "XR-001", *target)
	allowed := uigate.LoadAdmission(root, root, "XR-001")
	if !allowed.Result.AllowsWork() || allowed.Proof == nil {
		t.Fatalf("приёмка макета не прошла: %v", allowed.Result)
	}
	target.Admissions = []uigate.AdmissionProof{*allowed.Proof}
	writeShipUI(t, root, "XR-001", *target)
	queueBranch(t, root, "XR-001", "xr-001-fix", "code.txt")
	wt := treePath(root, "XR-001")
	base := gitT(t, root, "rev-parse", "main")
	gitT(t, wt, "rm", "docs/tasks/XR-999.md")
	gitT(t, wt, "commit", "-qm", "Убрать файл согласованного дизайна")
	completeReviewAudit(t, wt, "XR-001", true)
	out, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true})
	after := gitT(t, root, "rev-parse", "main")
	gate := uigate.LoadAdmission(root, root, "XR-001")
	if after != base {
		t.Fatalf("merge изменил main с %s на %s: err=%v, output=%q; после слияния %s", base, after, err, out, gate.Result.Code)
	}
	if err == nil || !strings.Contains(err.Error(), "prerequisite-unavailable") {
		t.Fatalf("ожидался отказ по входящему изменению карточки дизайна: err=%v, output=%q", err, out)
	}
}

func TestUIMergeRefusesIncomingBoardTransition(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	enableShipUI(t, root)
	approveShipUI(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "code.txt")
	wt := treePath(root, "XR-001")
	board, err := os.ReadFile(filepath.Join(wt, "docs/TASKS.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(board), rowInProg, "", 1)
	start := strings.Index(text, "## Backlog")
	if start < 0 {
		t.Fatal("на доске стенда нет Backlog")
	}
	line := strings.IndexByte(text[start:], '\n')
	write(t, wt, "docs/TASKS.md", text[:start+line+1]+"\n"+boardTable+rowInProg+text[start+line+1:])
	gitT(t, wt, "commit", "-qam", "Перенести задачу в Backlog")
	completeReviewAudit(t, wt, "XR-001", true)
	base := gitT(t, root, "rev-parse", "main")
	branch := gitT(t, wt, "rev-parse", "HEAD")
	_, err = cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true})
	uiRefusal(t, err, "snapshot-changed")
	if base != gitT(t, root, "rev-parse", "main") || branch != gitT(t, wt, "rev-parse", "HEAD") {
		t.Fatal("отказ поменял main, ветку или дерево задачи")
	}
}

func TestUIShipKeepsCheckoutOnRefusalForRecordedSHA(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	enableShipUI(t, root)
	gitT(t, root, "tag", deployTag)
	gitT(t, root, "branch", "side-before-train")
	write(t, root, "new-feature.txt", "код задачи без ID в subject\n")
	gitT(t, root, "add", "new-feature.txt")
	gitT(t, root, "commit", "-qm", "feat: изменить поведение")
	sha := gitT(t, root, "rev-parse", "HEAD")
	if _, err := recordMerge(root, "XR-001", []string{sha[:12]}); err != nil {
		t.Fatal(err)
	}
	board, err := loadBoardRef(root, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if train, _, err := trainTasks(root, "main", board); err != nil || (len(train) != 1 || train[0] != "XR-001") {
		t.Fatalf("main должен прочитать запись SHA: %v, %v", train, err)
	}
	main, tag := gitT(t, root, "rev-parse", "main"), gitT(t, root, "rev-parse", deployTag)
	gitT(t, root, "checkout", "-q", "side-before-train")
	if train, _, err := trainTasks(root, "main", board); err != nil || len(train) != 1 || train[0] != "XR-001" {
		t.Fatalf("состав поезда из main зависит от текущего чекаута: %v, %v", train, err)
	}
	marker := filepath.Join(t.TempDir(), "deploy-ran")
	_, err = cmdShip(root, ShipParams{Deploy: fmt.Sprintf("touch %q", marker)})
	uiRefusal(t, err, "classification-required")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("выкат запущен после отказа: %v", err)
	}
	if gitT(t, root, "rev-parse", "main") != main || gitT(t, root, "rev-parse", deployTag) != tag {
		t.Fatal("main или тег изменились после отказа")
	}
	if got := gitT(t, root, "branch", "--show-current"); got != "side-before-train" {
		t.Fatalf("UI-отказ после переключения: ветка %q вместо side-before-train", got)
	}
}
