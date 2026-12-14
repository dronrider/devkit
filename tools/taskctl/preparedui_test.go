package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/draftproposal"
	"github.com/dronrider/devkit/internal/uigate"
)

const preparedUITarget = "XR-009"
const fixtureUIPreparation = "\n## Проектирование UI\n\n```json\n{\"version\":1,\"role\":\"preparation\",\"reason\":\"Подготовить макет меню\",\"verification\":\"Проверить сохранение действий\"}\n```\n"

func TestPreparedUIDependencyBeforeReserving(t *testing.T) {
	root := preparedUIRoot(t)
	view := preparedUIDraft(t, root)
	implementation := preparedUIAddition("menu", "task", fixtureTaskBody+strings.Replace(fixtureUIConsent(preparedUITarget), `"consent_task":"XR-009",`, "", 1))
	preparation := preparedUIAddition("design", "LLD", fixtureTaskBody+fixtureUIPreparation)
	preparation.Accept, preparation.Barrier = "user", "согласие"
	invalid := []struct {
		name   string
		after  []string
		change func(*draftproposal.Proposal)
	}{
		{name: "нет зависимости"},
		{name: "посторонняя задача", after: []string{"XR-001"}},
		{name: "неизвестный ID", after: []string{"XR-999"}},
		{name: "закрытая посторонняя задача", after: []string{"XR-007"}},
		{name: "не LLD", after: []string{"design"}, change: func(p *draftproposal.Proposal) { p.BoardType = "task" }},
		{name: "нет роли подготовки", after: []string{"design"}, change: func(p *draftproposal.Proposal) { p.Text = fixtureTaskBody + fixtureNoUI }},
		{name: "приёмка mixed", after: []string{"design"}, change: func(p *draftproposal.Proposal) { p.Accept = "mixed" }},
		{name: "другой барьер", after: []string{"design"}, change: func(p *draftproposal.Proposal) { p.Barrier = "глаза" }},
		{name: "другой барьер в тексте", after: []string{"design"}, change: func(p *draftproposal.Proposal) {
			p.Text += "\n## Приёмка\n\n- барьер «глаза»\n"
		}},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			prev, next := preparation, implementation
			next.After = test.after
			if test.change != nil {
				test.change(&prev)
			}
			_, err := savePreparedUI(root, view, prev, next)
			if err == nil || !strings.Contains(err.Error(), "menu: для реализации по дизайну") {
				t.Fatalf("сохранение неподходящей связи: %v", err)
			}
			if id, err := cmdID(root); err != nil || id != preparedUITarget {
				t.Fatalf("ошибка заняла номер: %s, %v", id, err)
			}
		})
	}
	implementation.After = []string{"menu", "design"}
	if _, err := savePreparedUI(root, view, preparation, implementation); err == nil || !strings.Contains(err.Error(), "на эту же задачу") {
		t.Fatalf("сохранение зависимости на себя: %v", err)
	}
	implementation.After = []string{"design"}
	view, err := savePreparedUI(root, view, preparation, implementation)
	if err != nil || !view.Ready {
		t.Fatalf("завершение разбора: %+v, %v", view, err)
	}
	if prepID := view.Assigned["design"]; prepID != preparedUITarget || !reflect.DeepEqual(view.State.Proposals[1].After, []string{prepID}) {
		t.Fatalf("связь после выдачи номеров: %+v", view)
	}
	if err := confirmPreparedUI(t, root, view); err != nil {
		t.Fatal(err)
	}
	board, err := LoadBoard(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	row := board.find(view.Assigned["menu"])
	if row == nil || !strings.Contains(row.Title, "[после "+preparedUITarget+"]") {
		t.Fatalf("связь после применения: %+v", row)
	}
}

func TestPreparedUIExistingOpenDesignIsRecheckedOnConfirm(t *testing.T) {
	root := preparedUIRoot(t)
	const prepID = "XR-008"
	path := filepath.Join(t.TempDir(), "lld.md")
	if err := os.WriteFile(path, []byte(fixtureTaskBody+fixtureUIPreparation), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdAdd(root, AddParams{Title: "Подготовить меню", Type: "LLD", Rank: "0+1+1+0+1", Cost: "M",
		Accept: "user", Barrier: "согласие", BodyFile: path}); err != nil {
		t.Fatal(err)
	}
	view := preparedUIDraft(t, root)
	implementation := preparedUIAddition("menu", "task", fixtureTaskBody+fixtureUIConsent(prepID))
	implementation.After = []string{prepID}
	view, err := savePreparedUI(root, view, implementation)
	if err != nil || !view.Ready {
		t.Fatalf("зависимость от открытой подготовки: %+v, %v", view, err)
	}
	if _, err = cmdSet(root, SetParams{ID: prepID, Accept: "mixed"}); err != nil {
		t.Fatal(err)
	}
	before, err := collectDocs(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = confirmPreparedUI(t, root, view); err == nil || !strings.Contains(err.Error(), "для реализации по дизайну") {
		t.Fatalf("применение после изменения приёмки: %v", err)
	}
	after, err := collectDocs(root)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("отказ изменил разбор или доску: %v", err)
	}
}

func TestPreparedUIReuseRequiresApprovedDesign(t *testing.T) {
	root := preparedUIRoot(t)
	const prepID, materialPath = "XR-007", "design.html"
	if err := os.WriteFile(filepath.Join(root, materialPath), []byte("<button id=e>Меню</button>\n"), 0644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", materialPath)
	gitOut(t, root, "commit", "-qm", "Сохранить макет меню")
	record, err := uigate.ReadRecord(fixtureUIConsent(prepID))
	if err != nil || record == nil {
		t.Fatalf("постановка: %+v, %v", record, err)
	}
	record.Material = &uigate.Material{Commit: gitOut(t, root, "rev-parse", "HEAD"), Files: []string{materialPath},
		Elements: map[string]string{"e": materialPath + "#e"}, View: "Открыть меню в HTML"}
	preparation := *record
	preparation.Role, preparation.ConsentTask = uigate.Preparation, ""
	preparation.Reason, preparation.Verification = "Подготовить меню", "Проверить сохранённые действия"
	archive := strings.Replace(fixtureArchive, "Закрытая | bug", "Подготовить меню [приёмка: user] | LLD", 1)
	if err = os.WriteFile(archivePath(root), []byte(archive), 0644); err != nil {
		t.Fatal(err)
	}
	writeClosedDesign := func() {
		t.Helper()
		doc := preparedUIDoc(t, preparation) + "\n## Приёмка\n\n- барьер «согласие»\n"
		if err := os.WriteFile(taskFileAbs(root, prepID), []byte(doc), 0644); err != nil {
			t.Fatal(err)
		}
	}
	writeClosedDesign()
	view := preparedUIDraft(t, root)
	implementation := preparedUIAddition("menu", "task", preparedUIDoc(t, *record))
	implementation.After = []string{prepID}
	withoutConsent := *record
	withoutConsent.ConsentTask = ""
	onlyMaterial := preparedUIAddition("menu", "task", preparedUIDoc(t, withoutConsent))
	if _, err := savePreparedUI(root, view, onlyMaterial); err == nil || !strings.Contains(err.Error(), "для реализации по дизайну") {
		t.Fatalf("комплект без согласия принят: %v", err)
	}
	if _, err := savePreparedUI(root, view, implementation); err == nil || !strings.Contains(err.Error(), "для реализации по дизайну") {
		t.Fatalf("закрытая подготовка с макетом без согласия принята: %v", err)
	}
	files, err := uigate.ReadMaterial(root, *record.Material)
	if err != nil {
		t.Fatal(err)
	}
	in := uigate.Input{Task: prepID, Record: &preparation, Files: files}
	snapshot, err := uigate.PrepareSnapshot(in)
	if err != nil {
		t.Fatal(err)
	}
	preparation.Presented = &snapshot
	preparation, err = uigate.RecordAnswer(in, snapshot.ID, uigate.Approve, "человек", "Сообщение", "Принимаю макет", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writeClosedDesign()
	unrelated := *record
	subject := *record.Subject
	subject.Summary = "Поменять шапку страницы"
	unrelated.Subject = &subject
	outsideScope := implementation
	outsideScope.Text = preparedUIDoc(t, unrelated)
	if _, err = savePreparedUI(root, view, outsideScope); err == nil || !strings.Contains(err.Error(), "для реализации по дизайну") {
		t.Fatalf("комплект для другого предмета принят: %v", err)
	}
	implementation.After = nil
	view, err = savePreparedUI(root, view, implementation)
	if err != nil || !view.Ready {
		t.Fatalf("переиспользование принятого комплекта: %+v, %v", view, err)
	}
	if err := os.WriteFile(filepath.Join(root, materialPath), []byte("Новая редакция\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = confirmPreparedUI(t, root, view); err == nil || !strings.Contains(err.Error(), "для реализации по дизайну") {
		t.Fatalf("устаревший комплект принят: %v", err)
	}
	if err = os.WriteFile(filepath.Join(root, materialPath), []byte("<button id=e>Меню</button>\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = confirmPreparedUI(t, root, view); err != nil {
		t.Fatal(err)
	}
}

func preparedUIRoot(t *testing.T) string {
	t.Helper()
	root := setup(t)
	gitSetup(t, root)
	enableUITestPolicy(t, root)
	kit, err := filepath.Abs("../../kit")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVKIT_HOME", filepath.Dir(kit))
	return root
}

func preparedUIDraft(t *testing.T, root string) preparedView {
	t.Helper()
	id, err := cmdID(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cmdDraft(root, "Подготовить изменение меню", "mid", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	raw, err := cmdDraftPrepared(root, id)
	if err != nil {
		t.Fatal(err)
	}
	var view preparedView
	if err = json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func preparedUIDoc(t *testing.T, record uigate.Record) string {
	t.Helper()
	doc, err := uigate.DocumentWithRecord(fixtureTaskBody, record)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func preparedUIAddition(key, kind, text string) draftproposal.Proposal {
	return draftproposal.Proposal{ID: key, Revision: 1, Outcome: "add", Title: "Изменить меню " + key,
		Text: text, BoardType: kind, Rank: "0+1+1+0+1", Size: "M", Accept: "agent"}
}

func savePreparedUI(root string, view preparedView, proposals ...draftproposal.Proposal) (preparedView, error) {
	input, err := json.Marshal(map[string]any{"proposals": proposals, "complete": true})
	if err != nil {
		return preparedView{}, err
	}
	raw, err := cmdDraftPreparedSave(root, view.ID, view.Snapshot, input)
	if err != nil {
		return preparedView{}, err
	}
	var next preparedView
	err = json.Unmarshal([]byte(raw), &next)
	return next, err
}

func confirmPreparedUI(t *testing.T, root string, view preparedView) error {
	t.Helper()
	req := draftproposal.ConfirmRequest{Snapshots: []draftproposal.Snapshot{{Source: view.ID, Digest: view.Basis, Revision: view.State.PackRevision}}}
	for _, p := range view.State.Proposals {
		req.Decisions = append(req.Decisions, draftproposal.Decision{Source: view.ID, Proposal: p.ID, Revision: p.Revision, Action: "accept"})
	}
	input, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = cmdDraftPreparedConfirm(root, input, CommitOpts{})
	return err
}
