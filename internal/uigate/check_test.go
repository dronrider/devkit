package uigate

import (
	"strings"
	"testing"
	"time"
)

const (
	testTask   = "XR-17"
	designTask = "XR-12"
)

func testDesign() Classification {
	return Classification{
		Version: Version, Role: Implementation, Basis: Design,
		Subject: &Subject{
			Summary:     "Подтвердить заказ",
			Scenarios:   map[string]string{"order": "Открыть экран подтверждения"},
			Elements:    map[string]string{"button": "Кнопка подтверждения"},
			Constraints: map[string]string{"contrast": "Сохранить контраст"},
			Consumers:   map[string]string{"screen": "Экран заказа"},
			Changes:     map[string]string{"color": "Оформить основным цветом"},
		},
		Material: &Material{
			Commit: strings.Repeat("a", 40), Files: []string{"design/flow.md", "design/mock.html"},
			Elements: map[string]string{"button": "design/mock.html#button"}, View: "Снимок экрана из Git-коммита",
		},
	}
}

func printWith(ch string) string {
	return "mat1-" + strings.Repeat(ch, 64)
}

func TestPreparationWaitsForCurrentRevisionOnly(t *testing.T) {
	classification := testDesign()
	source := testInput(classification)
	source.Task = designTask
	source.Record.Role = Preparation
	source.Record.Reason = "Подготовить макет"
	source.Record.Verification = "Проверить макет в браузере"
	shown, err := PrepareSnapshot(source)
	if err != nil {
		t.Fatal(err)
	}
	source.Record.Presented = &shown

	target := testInput(classification)
	target.Record.ConsentTask = designTask
	target.Record.Material = nil
	target.Source = &Prerequisite{Task: source.Task, Record: source.Record, Files: source.Files}
	if got := pendingPresentationID(target); got != shown.ID {
		t.Fatalf("ожидание снимка без переноса комплекта в реализацию = %q, жду %q", got, shown.ID)
	}
	target.Source.Files.Worktree = printWith("b")
	if got := pendingPresentationID(target); got != "" {
		t.Fatalf("устаревший снимок %q ещё ожидает ответ", got)
	}
	target.Source.Files = source.Files
	answered, err := RecordAnswer(source, shown.ID, Reject, "человек", "message-1", "Нужны изменения", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	target.Source.Record = &answered
	if got := pendingPresentationID(target); got != "" {
		t.Fatalf("отклонённый снимок %q ещё ожидает ответ", got)
	}
}

func testInput(c Classification) Input {
	in := Input{Task: testTask, Record: &Record{Classification: c}}
	if c.Material != nil {
		in.Files = Files{Committed: printWith("a"), Worktree: printWith("a")}
	}
	return in
}

func checkCode(t *testing.T, in Input, wantStatus, wantCode string) Result {
	t.Helper()
	r := Check(in)
	if r.Status != wantStatus || r.Code != wantCode || r.Reason == "" || r.Next == "" ||
		r.Task != in.Task || r.Version != Version {
		t.Fatalf("проверка дала %+v, ожидался %s/%s", r, wantStatus, wantCode)
	}
	return r
}

func approve(t *testing.T, in Input) *Record {
	t.Helper()
	shown, err := PrepareSnapshot(in)
	if err != nil {
		t.Fatal(err)
	}
	record := *in.Record
	record.Presented = &shown
	in.Record = &record
	approved, err := RecordAnswer(in, shown.ID, Approve, "человек", "сообщение 17", "Принимаю редакцию.", time.Unix(20, 0))
	if err != nil {
		t.Fatal(err)
	}
	return &approved
}

func TestClassificationOutcomes(t *testing.T) {
	checkCode(t, Input{Task: testTask}, NotReady, "classification-required")
	checkCode(t, testInput(Classification{Version: 7}), Error, "unknown-version")
	checkCode(t, testInput(Classification{Version: 1, Role: None, Reason: "Только журнал"}), NotReady, "classification-required")
	checkCode(t, testInput(Classification{Version: 1, Role: None, Reason: "Только журнал", Verification: "Сверить журнал"}), Ready, "no-ui")
	checkCode(t, testInput(Classification{Version: 1, Role: Preparation, Reason: "Макеты", Verification: "Сверить продукт"}), PreparationReady, "preparation")

	minor := testDesign()
	minor.Basis, minor.Material = Minor, nil
	minor.Minor = &Exception{ExactResult: "Принятый цвет", PreservedFlow: "Тот же путь", Accessibility: "Тот же контраст", Boundary: "Экран заказа"}
	checkCode(t, testInput(minor), NotReady, "minor-incomplete")
	minor.Minor.Verification = "Проверить контраст на экране заказа"
	checkCode(t, testInput(minor), Ready, "minor")

	design := testDesign()
	design.Material = nil
	checkCode(t, testInput(design), NotReady, "design-required")
	design = testDesign()
	delete(design.Subject.Constraints, "contrast")
	checkCode(t, testInput(design), NotReady, "subject-incomplete")
}

func TestDesignConsentFollowsSubjectAndContent(t *testing.T) {
	in := testInput(testDesign())
	checkCode(t, in, NotReady, "consent-required")
	in.Record = approve(t, in)
	accepted := checkCode(t, in, Ready, "design-approved")
	if accepted.Snapshot == "" {
		t.Fatalf("отсутствует ссылка на согласие: %+v", accepted)
	}

	in.Record.Classification = testDesign()
	in.Record.Material.Commit = strings.Repeat("e", 40)
	in.Record.Material.Files[0], in.Record.Material.Files[1] = in.Record.Material.Files[1], in.Record.Material.Files[0]
	in.Record.Material.View = "Другая ссылка на прежнее содержимое"
	checkCode(t, in, Ready, "design-approved")

	in.Files.Worktree = printWith("b")
	changed := checkCode(t, in, NotReady, "material-changed")
	if changed.Material != printWith("b") || changed.PreviousMaterial != printWith("a") {
		t.Fatalf("не показаны редакции: %+v", changed)
	}
	in.Files.Committed = in.Files.Worktree
	checkCode(t, in, NotReady, "material-changed")
	in.Files = Files{Committed: printWith("a"), Worktree: printWith("a")}
	in.Record.Subject.Constraints["contrast"] = "Заменить контраст"
	changed = checkCode(t, in, NotReady, "subject-changed")
	if changed.PreviousSubject != accepted.Subject || changed.Subject == accepted.Subject {
		t.Fatalf("не показано изменение предмета: %+v", changed)
	}
	in.Record.Classification = testDesign()
	in.Record.Material.Elements["button"] = "design/mock.html#another-button"
	checkCode(t, in, NotReady, "subject-changed")
	in.Record.Classification = testDesign()
	checkCode(t, in, Ready, "design-approved")
}

func TestAnswerRequiresPresentedSubjectAndHuman(t *testing.T) {
	in := testInput(testDesign())
	in.Record.Basis, in.Record.Material = Waiver, nil
	in.Record.Waiver = &Limits{Boundary: "Только экран заказа", Acceptance: "Проверить доступность"}
	in.Files = Files{}
	shown, err := PrepareSnapshot(in)
	if err != nil {
		t.Fatal(err)
	}
	answer := func(key, verdict, who, source string) (Record, error) {
		return RecordAnswer(in, key, verdict, who, source, "Точный ответ человека.\nСо второй строкой.", time.Unix(20, 0))
	}
	if _, err := answer(shown.ID, Approve, "человек", "сообщение 17"); err == nil {
		t.Fatal("сохранён ответ без предъявления")
	}
	in.Record.Presented = &shown
	for _, input := range [][4]string{
		{shown.ID, Approve, "агент", "сообщение 17"},
		{shown.ID, Approve, "человек", ""},
		{"чужой снимок", Approve, "человек", "сообщение 17"},
		{shown.ID, "unknown", "человек", "сообщение 17"},
	} {
		if _, err := answer(input[0], input[1], input[2], input[3]); err == nil {
			t.Fatalf("ответ принят при %v", input)
		}
	}
	in.Record.Classification.Waiver = &Limits{Boundary: "Все экраны", Acceptance: "Проверить доступность"}
	if _, err := answer(shown.ID, Approve, "человек", "сообщение 17"); err == nil {
		t.Fatal("сохранён ответ на изменённый предмет")
	}
	in.Record.Classification = shown.Classification
	rejected, err := answer(shown.ID, Reject, "человек", "сообщение 17")
	if err != nil {
		t.Fatal(err)
	}
	in.Record = &rejected
	checkCode(t, in, NotReady, "consent-rejected")
	approved, err := answer(shown.ID, Approve, "человек", "сообщение 18")
	if err != nil {
		t.Fatal(err)
	}
	in.Record = &approved
	checkCode(t, in, Ready, "waiver-approved")
	retry, err := answer(shown.ID, Approve, "человек", "сообщение 18")
	if err != nil || len(retry.Decisions) != 2 || retry.Decisions[1].Answer != "Точный ответ человека.\nСо второй строкой." {
		t.Fatalf("ответ не повторён дословно или задвоен: %+v %v", retry.Decisions, err)
	}
}

func TestOldAnswerRetryDoesNotOverrideLaterRejection(t *testing.T) {
	in := testInput(testDesign())
	in.Record = approve(t, in)
	shown := in.Record.Presented.ID
	rejected, err := RecordAnswer(in, shown, Reject, "человек", "сообщение 18", "Отзываю согласие.", time.Unix(21, 0))
	if err != nil {
		t.Fatal(err)
	}
	in.Record = &rejected
	again, err := RecordAnswer(in, shown, Approve, "человек", "сообщение 17", "Принимаю редакцию.", time.Unix(22, 0))
	if err != nil || len(again.Decisions) != 2 {
		t.Fatalf("повтор изменил историю: %+v %v", again.Decisions, err)
	}
	in.Record = &again
	checkCode(t, in, NotReady, "consent-rejected")
	if _, err := RecordAnswer(in, shown, Approve, "человек", "сообщение 18", "Согласен.", time.Unix(22, 0)); err == nil {
		t.Fatal("один источник записан с несовместимыми ответами")
	}
}

func TestPrerequisiteNeedsClosedAcceptedDesignAndExactCoverage(t *testing.T) {
	sourceInput := testInput(testDesign())
	sourceInput.Task = designTask
	sourceInput.Record.Role = Preparation
	sourceInput.Record.Reason = "Только материалы"
	sourceInput.Record.Verification = "Продукт сохраняется"
	sourceInput.Record.Subject.Scenarios["error"] = "Показать сбой"
	sourceInput.Record.Subject.Constraints["keyboard"] = "Работа с клавиатурой"
	source := &Prerequisite{
		Task: designTask, UserAcceptance: true, ConsentBarrier: true,
		Record: approve(t, sourceInput), Files: sourceInput.Files,
	}
	in := testInput(testDesign())
	in.Record.ConsentTask = designTask
	in.Source = source
	checkCode(t, in, NotReady, "prerequisite-open")
	source.Closed = true
	checkCode(t, in, NotReady, "prerequisite-scope")
	in.Record.Subject.Constraints["keyboard"] = "Работа с клавиатурой"
	checkCode(t, in, Ready, "design-approved")
	in.Record.Subject.Scenarios["new"] = "Добавить возврат"
	checkCode(t, in, NotReady, "prerequisite-scope")
	delete(in.Record.Subject.Scenarios, "new")
	in.Record.Subject.Constraints["contrast"] = "Заменить контраст"
	checkCode(t, in, NotReady, "prerequisite-scope")
	in.Record.Subject.Constraints["contrast"] = "Сохранить контраст"
	source.UserAcceptance = false
	checkCode(t, in, NotReady, "prerequisite-invalid")
	source.UserAcceptance = true
	source.Record.Decisions = nil
	checkCode(t, in, NotReady, "consent-required")
}
