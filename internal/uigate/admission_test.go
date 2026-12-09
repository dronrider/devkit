package uigate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const admissionCard = "# XR-17: Заказ\n\n## Что происходит\n\nГотовится подтверждение заказа.\n\n## Чего хотим\n\nОткрывается экран подтверждения.\n"

type admissionRepo struct {
	t    *testing.T
	root string
}

func newAdmissionRepo(t *testing.T) admissionRepo {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	r := admissionRepo{t, t.TempDir()}
	gitTest(t, r.root, "init", "-q", "-b", "main")
	gitTest(t, r.root, "config", "user.name", "UI test")
	gitTest(t, r.root, "config", "user.email", "tester@example.invalid")
	r.write(taskPath(testTask), admissionCard)
	return r
}

func (r admissionRepo) write(rel, body string) {
	r.t.Helper()
	filename := filepath.Join(r.root, rel)
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r admissionRepo) board(section string) {
	r.t.Helper()
	var b strings.Builder
	for _, name := range []string{"In progress", "Check", "Backlog", "Blocked"} {
		b.WriteString("## " + name + "\n\n")
		if name != section {
			b.WriteString("Нет.\n\n")
			continue
		}
		b.WriteString("| ID | Задача | Тип | P | R | Цена | Ссылка |\n")
		b.WriteString("|--------|--------|-----|---|---|------|--------|\n")
		b.WriteString("| XR-17 | Заказ | task | P2 | 50 | S | [файл](tasks/XR-17.md) |\n\n")
	}
	r.write(boardPath, b.String())
}

func (r admissionRepo) commit(message string) string {
	r.t.Helper()
	gitTest(r.t, r.root, "add", "-A")
	gitTest(r.t, r.root, "commit", "-qm", message)
	return gitTest(r.t, r.root, "rev-parse", "HEAD")
}

func (r admissionRepo) activate(oid string) {
	r.t.Helper()
	body, err := json.Marshal(Policy{Version: Version, BoardCommit: oid})
	if err != nil {
		r.t.Fatal(err)
	}
	r.write(PolicyPath, string(body)+"\n")
	r.commit("активация")
}

func (r admissionRepo) writeCardWithRecord(id, base string, record Record) string {
	r.t.Helper()
	doc, err := DocumentWithRecord(base, record)
	if err != nil {
		r.t.Fatal(err)
	}
	r.write(taskPath(id), doc)
	return doc
}

func TestAdmissionHistoryRequiresParentAndPreActivationTransition(t *testing.T) {
	for _, tc := range []struct {
		name  string
		steps []string
		after string
		want  string
	}{
		{"начатая припаркована", []string{"Backlog", "In progress", "Blocked"}, "", "historical-start"},
		{"парковка до старта", []string{"Backlog", "Blocked"}, "", "classification-required"},
		{"появилась уже в работе", []string{"In progress"}, "", "classification-required"},
		{"перешла после включения", []string{"Backlog"}, "In progress", "classification-required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAdmissionRepo(t)
			var commits []string
			for _, status := range tc.steps {
				r.board(status)
				commits = append(commits, r.commit(status))
			}
			r.activate(commits[len(commits)-1])
			if tc.after != "" {
				r.board(tc.after)
				r.commit(tc.after)
			}
			result := LoadAdmission(r.root, "", testTask)
			if !result.Enforced || result.Result.Code != tc.want {
				t.Fatalf("допуск %+v, нужен %s", result.Result, tc.want)
			}
			if tc.want == "historical-start" {
				p := result.Result.Historical
				if p == nil || p.Transition != commits[1] || p.From != "backlog" || p.To != "in-progress" || p.BoardCommit != commits[2] {
					t.Fatalf("доказательство перехода %+v; ожидался второй коммит с переходом из Backlog", p)
				}
				r.write(taskPath(testTask), admissionCard+"\n## Ход работы\n\nДобавлен прогон.\n")
				if got := LoadAdmission(r.root, "", testTask).Result.Code; got != "historical-start" {
					t.Fatalf("запись о работе изменила допуск: %s", got)
				}
				r.write(taskPath(testTask), admissionCard+"\nПоявился новый шаг.")
				if got := LoadAdmission(r.root, "", testTask).Result.Code; got != "historical-start-unconfirmed" {
					t.Fatalf("изменённый предмет оставил исторический допуск: %s", got)
				}
			}
		})
	}
}

func TestAdmissionRejectsIncompleteHistoryAndMovingActivation(t *testing.T) {
	r := newAdmissionRepo(t)
	r.board("Backlog")
	r.commit("очередь")
	r.board("In progress")
	start := r.commit("захват")
	r.activate(start)
	shallow := filepath.Join(t.TempDir(), "shallow")
	gitTest(t, r.root, "clone", "-q", "--depth", "1", "file://"+r.root, shallow)
	if got := LoadAdmission(shallow, "", testTask).Result.Code; got != "historical-start-unconfirmed" {
		t.Fatalf("неполная история дала %s", got)
	}
	tip := gitTest(t, r.root, "rev-parse", "HEAD")
	r.activate(tip)
	if got := LoadAdmission(r.root, "", testTask).Result.Code; got != "policy-invalid" {
		t.Fatalf("смена исходного коммита дала %s", got)
	}
	if err := os.Remove(filepath.Join(r.root, PolicyPath)); err != nil {
		t.Fatal(err)
	}
	if got := LoadAdmission(r.root, "", testTask).Result.Code; got != "policy-uncommitted" {
		t.Fatalf("удаление действующей политики с диска дало %s", got)
	}
	r.commit("удалена политика")
	if got := LoadAdmission(r.root, "", testTask).Result.Code; got != "policy-unavailable" {
		t.Fatalf("удаление действующей политики в Git дало %s", got)
	}
}

func TestAdmissionPinsCommittedBasisAndRefusesPendingImplementation(t *testing.T) {
	r := newAdmissionRepo(t)
	r.board("Backlog")
	r.activate(r.commit("очередь"))
	c := testDesign()
	c.Basis, c.Material = Minor, nil
	c.Minor = &Exception{"замена цвета", "поток сохранён", "контраст сохранён", "только кнопка заказа", "сверен цвет токена"}
	record := Record{Classification: c}
	doc := r.writeCardWithRecord(testTask, admissionCard, record)
	if a := LoadAdmission(r.root, "", testTask); a.Result.Code != "admission-uncommitted" {
		t.Fatalf("незафиксированный предмет дал %+v", a.Result)
	}
	committed := r.commit("классификация")
	a := LoadAdmission(r.root, "", testTask)
	if a.Result.Code != "minor" || !a.NeedsImplementationReceipt() || a.Proof.Commit != committed || a.Proof.Snapshot != "" || a.Proof.Subject == "" {
		t.Fatalf("проверка мелкой правки дала %+v доказательство %+v", a.Result, a.Proof)
	}
	r.board("In progress")
	if err := a.Confirm(); err == nil || !strings.Contains(err.Error(), "snapshot-changed") {
		t.Fatalf("снимок допустил изменившуюся доску: %v", err)
	}
	if err := LoadAdmission(r.root, "", testTask).Require(); err == nil || !strings.Contains(err.Error(), "admission-required") {
		t.Fatalf("возобновление без коммита захвата: %v", err)
	}
	admitted, err := DocumentWithAdmission(doc, *a.Proof)
	if err != nil {
		t.Fatal(err)
	}
	r.write(taskPath(testTask), admitted)
	r.commit("доска и допуск захвата")
	b := LoadAdmission(r.root, "", testTask)
	if err := b.Require(); err != nil || b.Proof != nil {
		t.Fatalf("зафиксированный допуск требует повторного захвата: %+v, %v", b.Proof, err)
	}
	if err := b.ConfirmIncoming(doc); err == nil {
		t.Fatal("проверка ветки пропустила удаление следа допуска")
	}
	if err := b.ConfirmIncoming(admitted + "\n## Ход работы\n\nДобавлена проверка.\n"); err != nil {
		t.Fatalf("проверка ветки не пропустила запись хода работы: %v", err)
	}
	gitTest(t, r.root, "commit", "--allow-empty", "-qm", "вершина изменилась")
	if err := b.Confirm(); err == nil || !strings.Contains(err.Error(), "snapshot-changed") {
		t.Fatalf("прежний снимок допустил смену вершины: %v", err)
	}
}

func TestAdmissionTracksPrerequisiteArchiveAndSelectedRef(t *testing.T) {
	r := newAdmissionRepo(t)
	r.board("Backlog")
	r.write("design/flow.md", "согласованный поток")
	r.write("design/mock.html", "<button>Да</button>\n")
	material := r.commit("выбранный материал")
	r.activate(material)
	c := testDesign()
	c.Material.Commit, c.ConsentTask = material, designTask
	r.writeCardWithRecord(testTask, admissionCard, Record{Classification: c})
	d := testDesign()
	d.Role, d.Reason, d.Verification = Preparation, "макет", "сценарий"
	d.Material.Commit = material
	files, err := ReadMaterial(r.root, *d.Material)
	if err != nil {
		t.Fatal(err)
	}
	source := approve(t, Input{Task: designTask, Record: &Record{Classification: d}, Files: files})
	archived := "docs/tasks/archive/2026/XR-12.md"
	taskDoc, err := DocumentWithRecord("# Заказ\n\n## Приёмка\n\n- барьер «согласие»: человек проверяет поток.\n", *source)
	if err != nil {
		t.Fatal(err)
	}
	r.write(archived, taskDoc)
	const closed = "| ID | Задача | Тип | P | Дата | Ссылка |\n|---|---|---|---|---|---|\n" +
		"| XR-12 | Макет [приёмка: user] | task | P2 | 2026-12-09 | [файл](tasks/archive/2026/XR-12.md) |\n"
	r.write(archivePath, closed)
	r.commit("согласие в закрытой задаче")
	a := LoadAdmission(r.root, "", testTask)
	if a.Result.Code != "design-approved" || a.Proof == nil || a.Proof.Snapshot != source.Decisions[0].Snapshot.ID {
		t.Fatalf("согласие закрытой задачи дало %+v, допуск %+v", a.Result, a.Proof)
	}
	r.write(archived, strings.Replace(taskDoc, "барьер «согласие»", "барьер «доступ»", 1))
	if err := a.Confirm(); err == nil || !strings.Contains(err.Error(), archived) {
		t.Fatalf("изменение приёмки не сорвало снимок: %v", err)
	}
	if got := LoadAdmission(r.root, "", testTask).Result.Code; got != "prerequisite-invalid" {
		t.Fatalf("задача без барьера «согласие» дала %s", got)
	}
	r.write(archived, taskDoc)
	r.write("design/mock.html", "<button>Другое действие</button>\n")
	if err := a.Confirm(); err == nil || !strings.Contains(err.Error(), "snapshot-changed") {
		t.Fatalf("изменение выбранного материала не сорвало снимок: %v", err)
	}
	if got := LoadAdmission(r.root, "", testTask).Result.Code; got != "material-changed" {
		t.Fatalf("изменение выбранного материала дало %s", got)
	}
	if got := LoadAdmissionAt(r.root, "", "main", testTask).Result.Code; got != "design-approved" {
		t.Fatalf("допуск неизменившейся вершины дал %s", got)
	}
	gitTest(t, r.root, "switch", "-qc", "changed")
	r.commit("изменённый комплект")
	w := LoadAdmissionFromRef(r.root, "main", "", "changed", testTask)
	if w.Result.Code != "material-changed" {
		t.Fatalf("изменённая вершина дала %s", w.Result.Code)
	}
}

func TestAdmissionRequiresReceiptInAnInProgressCommit(t *testing.T) {
	r := newAdmissionRepo(t)
	r.board("Backlog")
	r.activate(r.commit("очередь"))
	c := testDesign()
	c.Basis, c.Material = Waiver, nil
	c.Waiver = &Limits{Boundary: "экран заказа", Acceptance: "сверить порядок полей"}
	record := approve(t, testInput(c))
	doc := r.writeCardWithRecord(testTask, admissionCard, *record)
	r.commit("разрешение")
	a := LoadAdmission(r.root, "", testTask)
	if a.Proof == nil {
		t.Fatalf("ожидалось основание реализации, получено %+v", a.Result)
	}
	receipt, err := DocumentWithAdmission(doc, *a.Proof)
	if err != nil {
		t.Fatal(err)
	}
	r.write(taskPath(testTask), receipt)
	r.commit("запись допуска в очереди")
	r.board("In progress")
	r.commit("отдельная правка доски")
	if err := LoadAdmission(r.root, "", testTask).Require(); err == nil || !strings.Contains(err.Error(), "admission-required") {
		t.Fatalf("принят допуск, записанный отдельно от захвата: %v", err)
	}
}

func TestAdmissionCannotBypassPolicyFromOlderCheckout(t *testing.T) {
	r := newAdmissionRepo(t)
	r.board("Backlog")
	baseline := r.commit("Backlog")
	gitTest(t, r.root, "branch", "old")
	r.activate(baseline)
	gitTest(t, r.root, "checkout", "-q", "old")
	admission := LoadAdmission(r.root, "", testTask)
	if !admission.Enforced || admission.Result.Code != "policy-checkout" {
		t.Fatalf("проверка из старой ветки: %+v", admission.Result)
	}
}
