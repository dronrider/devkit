package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Заведение задачи и черновика. Стенд тот же, что у правки строки: настоящий
// taskctl на фикстурной доске. Проверка публикации использует локальный
// bare origin. Проверки читают черновик в накопителе и задачу на доске.

// newResp читает ответ ручки заведения разобранным: клиенту из него нужен ID.
func newResp(t *testing.T, resp *http.Response, what string) map[string]any {
	t.Helper()
	text := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", what, resp.StatusCode, text)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("ответ %s не разобрался: %v\n%s", what, err, text)
	}
	return v
}

// Черновик ложится в docs/tasks/drafts/ с текстом и коммитом, а каталога
// накопителя на проекте до этого нет: заводит его сама утилита, и отказа тут
// быть не должно. Заголовок и тело едут с формы раздельными полями (DK-447) и
// собираются тем же форматом, что ждёт taskctl draft на stdin: первая строка
// заголовок, дальше пустая строка и тело подразделами формы TASKFORM.md.
func TestDraftCreate(t *testing.T) {
	e, c, gitLog := tasksEnv(t)
	assertPublication := boardPublicationFixture(t, e, gitLog, false)
	drafts := filepath.Join(e.proj, "docs", "tasks", "drafts")
	if _, err := os.Stat(drafts); !os.IsNotExist(err) {
		t.Fatalf("накопитель черновиков уже есть до первой записи: %v", err)
	}

	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts",
		`{"title": "мысль с телефона: доска не заводится с дашборда", "body": "замечено на прогоне.", "prio": "mid"}`)
	got := newResp(t, resp, "запись черновика")
	id, _ := got["id"].(string)
	if id != "XR-005" {
		t.Fatalf("ID черновика не тот: %v", got)
	}
	if file, _ := got["file"].(string); file != "docs/tasks/drafts/XR-005.md" {
		t.Errorf("путь черновика не назван: %v", got["file"])
	}
	doc := readFile(t, filepath.Join(drafts, "XR-005.md"))
	if !strings.HasPrefix(doc, "# XR-005: мысль с телефона: доска не заводится с дашборда\n") {
		t.Errorf("заголовок не лёг первой строкой файла черновика:\n%s", doc)
	}
	if !strings.Contains(doc, "### Ситуация\n\nзамечено на прогоне.\n") {
		t.Errorf("тело не легло подразделом «Ситуация»:\n%s", doc)
	}
	// Строки на доске у черновика нет: он ждёт груминга.
	if board := readFile(t, filepath.Join(e.proj, "docs", "TASKS.md")); strings.Contains(board, "XR-005") {
		t.Errorf("черновик встал строкой на доску:\n%s", board)
	}
	git := readFile(t, gitLog)
	for _, want := range []string{
		"add -- docs/tasks/drafts/XR-005.md",
		"docs(tasks): XR-005 черновик записан с дашборда",
		"push",
	} {
		if !strings.Contains(git, want) {
			t.Errorf("в вызовах git нет %q: %s", want, git)
		}
	}
	assertPublication()
}

// Текст едет на вход подпроцесса, а не аргументом: аргументом мысль из одного
// слова латиницей отбивает страж подкоманд taskctl (draft list, defer, attach,
// drop), а начатая с дефиса уходит в разбор флагов. С телефона приходит и то,
// и другое, и терять такую запись нельзя.
func TestDraftAwkwardText(t *testing.T) {
	e, c, _ := tasksEnv(t)
	for i, text := range []string{"fix", "-p не работает после обновления"} {
		resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts",
			`{"title": `+strconv.Quote(text)+`, "prio": "mid"}`)
		got := newResp(t, resp, "запись черновика "+text)
		id, _ := got["id"].(string)
		if id == "" {
			t.Fatalf("черновик %q не завёлся: %v", text, got)
		}
		doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "drafts", id+".md"))
		if !strings.Contains(doc, text) {
			t.Errorf("текст %q не доехал до файла (запись %d):\n%s", text, i, doc)
		}
	}
}

// Заголовок черновика может прийти с переносом строки внутри: поле формы это
// textarea без запрета на Enter (DK-447, ревью), а порог заголовка считает
// длину всего поля, а не первой строки. Перенос схлопывается в пробел на
// сервере до всех проверок и до похода на taskctl: иначе taskctl (form.go,
// draftTitleGuard) взял бы заголовком только текст до первого \n, и хвост
// заголовка утёк бы в тело перед «### Ситуация» без предупреждения.
func TestDraftTitleNewline(t *testing.T) {
	e, c, _ := tasksEnv(t)

	title := "заголовок первая строка\nвторая половина заголовка"
	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts",
		`{"title": `+strconv.Quote(title)+`, "body": "тело записи.", "prio": "mid"}`)
	got := newResp(t, resp, "запись черновика с переносом в заголовке")
	id, _ := got["id"].(string)
	if id == "" {
		t.Fatalf("черновик с переносом в заголовке не завёлся: %v", got)
	}
	doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "drafts", id+".md"))
	want := "# " + id + ": заголовок первая строка вторая половина заголовка\n"
	if !strings.HasPrefix(doc, want) {
		t.Errorf("перенос в заголовке не схлопнулся в пробел:\n%s", doc)
	}
	if !strings.Contains(doc, "### Ситуация\n\nтело записи.\n") {
		t.Errorf("тело утеряно или в него утекла половина заголовка:\n%s", doc)
	}
	if strings.Contains(doc, "вторая половина заголовка\n\nтело записи") {
		t.Errorf("хвост заголовка лёг обрывком перед телом записи:\n%s", doc)
	}
}

// Текст за пределом отбивается своими словами и до утилиты не доезжает: в
// черновик кладётся мысль, а не вложение, и молчаливо обрезанная запись хуже
// отказа. Предел считается по телу запроса, поэтому кладётся текст заведомо
// длиннее draftTextLimit.
func TestDraftTextLimit(t *testing.T) {
	e, c, gitLog := tasksEnv(t)

	long := strings.Repeat("мысль без конца, ", draftTextLimit/8)
	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts",
		`{"title": "мысль с телефона", "body": `+strconv.Quote(long)+`, "prio": "mid"}`)
	text := body(t, resp)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(text, "длиннее предела") {
		t.Fatalf("текст за пределом: %d %s, ожидал 400 со словами про предел", resp.StatusCode, text)
	}
	if _, err := os.Stat(filepath.Join(e.proj, "docs", "tasks", "drafts")); !os.IsNotExist(err) {
		t.Errorf("отбитый текст завёл накопитель черновиков: %v", err)
	}
	if git := readFile(t, gitLog); strings.Contains(git, "черновик записан с дашборда") {
		t.Errorf("отбитый текст дошёл до коммита доски: %s", git)
	}

	// Заголовок короткий, а тело длинное: рубеж стоит на вложении целиком, а
	// не на длинной записи. Заголовок и тело собираются сервером в тот же
	// формат, что ждёт taskctl draft на stdin (TASKFORM.md, форма черновика).
	tail := strings.TrimSpace(strings.Repeat("мысль с телефона, ", 64))
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts",
		`{"title": "мысль с телефона", "body": `+strconv.Quote(tail)+`, "prio": "mid"}`)
	got := newResp(t, resp, "запись длинного черновика в пределе")
	id, _ := got["id"].(string)
	if id == "" {
		t.Fatalf("черновик в пределе не завёлся: %v", got)
	}
	// Заголовок длиннее 72 символов отбивается сервером до всякого похода на
	// taskctl, той же фразой с живым счётчиком, что подсвечивает форма (макет
	// DK-447): гонка мимо подсветки (второй клиент, отключённый JS) не должна
	// доехать до подпроцесса и его совета про stdin.
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts",
		`{"title": `+strconv.Quote(strings.TrimSpace(strings.Repeat("мысль с телефона, ", 8)))+`, "prio": "mid"}`)
	text = body(t, resp)
	if resp.StatusCode == http.StatusOK || !strings.Contains(text, "превышена допустимая длина поля (") ||
		!strings.Contains(text, "из 72") || strings.Contains(text, "stdin") {
		t.Fatalf("отказ по заголовку: %d %s, ожидал отказ с порогом и без совета про stdin", resp.StatusCode, text)
	}
	if git := readFile(t, gitLog); strings.Count(git, "черновик записан с дашборда") != 1 {
		t.Errorf("отказ по длине заголовка дошёл до утилиты и коммита: %s", git)
	}
	// Тело без разметки утилита кладёт в подраздел «Ситуация» под заголовком.
	if doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "drafts", id+".md")); !strings.HasPrefix(doc, "# "+id+": мысль с телефона\n") || !strings.Contains(doc, "### Ситуация\n\n"+tail+"\n") {
		t.Errorf("текст в пределе не доехал до файла целиком:\n%s", doc)
	}
}

// Полная строка встаёт на доску руками утилиты: ранг, бакет P и место в
// Backlog считает она, файл задачи заводится тем же заходом.
func TestTaskCreateRow(t *testing.T) {
	e, c, gitLog := tasksEnv(t)

	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/tasks",
		taskCreateJSON(t, `{"title": "Пятая, с дашборда", "type": "task", "cost": "S", "r_parts": [50, 4, 2, 0, 1]}`))
	got := newResp(t, resp, "заведение строки")
	id, _ := got["id"].(string)
	if id != "XR-005" {
		t.Fatalf("ID новой строки не тот: %v", got)
	}
	if file, _ := got["file"].(string); file != "docs/tasks/XR-005.md" {
		t.Errorf("файл задачи не заведён: %v", got)
	}
	if !isFile(filepath.Join(e.proj, "docs", "tasks", "XR-005.md")) {
		t.Errorf("файла docs/tasks/XR-005.md нет после заведения")
	}
	board := readFile(t, filepath.Join(e.proj, "docs", "TASKS.md"))
	if !strings.Contains(board, "Пятая, с дашборда") {
		t.Errorf("строки нет на доске:\n%s", board)
	}
	// 50+4+2+0+1 = 57 плюс бонус за цену S, итог 59 и бакет P1. Считает всё
	// утилита, дашборд передал слагаемые и цену.
	task := getTask(t, c, e, "XR-005")
	if r := taskRowField(t, task, "r"); r != float64(59) {
		t.Errorf("сумма R не та: %v", r)
	}
	if p := taskRowField(t, task, "p"); p != "P1" {
		t.Errorf("бакет P не тот: %v", p)
	}
	if cost := taskRowField(t, task, "cost"); cost != "S" {
		t.Errorf("цена не та: %v", cost)
	}
	if link, _ := taskRowField(t, task, "link").(string); !strings.Contains(link, "tasks/XR-005.md") {
		t.Errorf("ссылка на файл задачи не встала в строку: %v", link)
	}
	git := readFile(t, gitLog)
	for _, want := range []string{
		"add -- docs/TASKS.md docs/tasks/XR-005.md",
		"docs(tasks): XR-005 строка и файл задачи заведены с дашборда",
	} {
		if !strings.Contains(git, want) {
			t.Errorf("в вызовах git нет %q: %s", want, git)
		}
	}
}

// Файл задачи заводится вместе со строкой всегда (DK-394): ручка не предлагает
// строку без файла, и коммит создания берёт оба пути, а не только доску.
func TestTaskCreateRowAlwaysWithFile(t *testing.T) {
	e, c, gitLog := tasksEnv(t)

	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/tasks",
		taskCreateJSON(t, `{"title": "Пятая", "r_parts": [25, 1, 1, 0, 0]}`))
	got := newResp(t, resp, "заведение строки с файлом")
	if file, _ := got["file"].(string); file != "docs/tasks/XR-005.md" {
		t.Errorf("файл задачи не назван в ответе: %v", got)
	}
	if !isFile(filepath.Join(e.proj, "docs", "tasks", "XR-005.md")) {
		t.Errorf("файла docs/tasks/XR-005.md нет после заведения")
	}
	// Тип по умолчанию task: строка без него всё равно полная.
	if typ := taskRowField(t, getTask(t, c, e, "XR-005"), "type"); typ != "task" {
		t.Errorf("тип по умолчанию не task: %v", typ)
	}
	// Файл едет в коммит создания строки безусловно: без него запушенная доска
	// ссылалась бы ячейкой на файл, которого в origin нет.
	if git := readFile(t, gitLog); !strings.Contains(git, "docs(tasks): XR-005 строка и файл задачи заведены с дашборда") {
		t.Errorf("коммит доски не назвал заведение строки и файла: %s", git)
	}
	if git := readFile(t, gitLog); !strings.Contains(git, "add -- docs/TASKS.md docs/tasks/XR-005.md") {
		t.Errorf("коммит создания не взял файл задачи: %s", git)
	}
}

// Отказы называются словами, и доска остаётся нетронутой: кривой ранг и
// пустой заголовок отбивает утилита, поправку на баг у типа task ручка, теми
// же словами, что и PATCH.
func TestTaskCreateRefusals(t *testing.T) {
	e, c, _ := tasksEnv(t)
	boardPath := filepath.Join(e.proj, "docs", "TASKS.md")
	before := readFile(t, boardPath)

	cases := []struct {
		name, body, want string
	}{
		{"кривая серьёзность", taskCreateJSON(t, `{"title": "Пятая", "r_parts": [3, 1, 1, 0, 0]}`), "серьёзность"},
		{"без ранга", taskCreateJSON(t, `{"title": "Пятая"}`), "разбивке ранга"},
		{"без заголовка", `{"r_parts": [25, 1, 1, 0, 0]}`, "нужен --title"},
		{"слагаемых не пять", taskCreateJSON(t, `{"title": "Пятая", "r_parts": [25, 1]}`), "жду 5 по RANKING.md"},
		{"поправка на баг у task", taskCreateJSON(t, `{"title": "Пятая", "r_parts": [25, 1, 1, 5, 0]}`),
			"поправка на баг у типа task не ставится"},
		{"ранг и слагаемые разом", taskCreateJSON(t, `{"title": "Пятая", "rank": "25+1+1+0+0", "r_parts": [25, 1, 1, 0, 0]}`),
			"но не оба сразу"},
		{"незнакомый тип", taskCreateJSON(t, `{"title": "Пятая", "type": "story", "r_parts": [25, 1, 1, 0, 0]}`), "тип"},
	}
	for _, tc := range cases {
		resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/tasks", tc.body)
		text := body(t, resp)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(text, tc.want) {
			t.Errorf("%s: %d %s, ожидал 400 со словами %q", tc.name, resp.StatusCode, text, tc.want)
		}
	}
	// Уровень можно не задавать, но введённое значение проверяется.
	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts", taskCreateJSON(t, `{"title": "мысль", "prio": "срочно"}`))
	if text := body(t, resp); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(text, "уровень разбора") {
		t.Errorf("уровень мимо шкалы: %d %s, ожидал 400", resp.StatusCode, text)
	}

	// Пустой черновик отбивается там же и не заводит файла. Фраза отказа та
	// же, что подсвечивает форма на обязательном поле (макет DK-447).
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts", taskCreateJSON(t, `{"title": "   ", "prio": "mid"}`))
	if text := body(t, resp); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(text, "поле обязательно для заполнения") {
		t.Errorf("пустой черновик: %d %s", resp.StatusCode, text)
	}
	if after := readFile(t, boardPath); after != before {
		t.Errorf("отбитое заведение тронуло доску:\n%s", after)
	}
	if _, err := os.Stat(filepath.Join(e.proj, "docs", "tasks", "drafts")); !os.IsNotExist(err) {
		t.Errorf("отбитый черновик завёл накопитель: %v", err)
	}
	// У поправки на баг тот же отказ и у типа bug её принимают: рубеж про тип,
	// а не про само слагаемое.
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/tasks",
		taskCreateJSON(t, `{"title": "Пятая, дефект", "type": "bug", "r_parts": [25, 1, 1, 5, 0]}`))
	if text := body(t, resp); resp.StatusCode != http.StatusOK {
		t.Fatalf("поправка на баг у типа bug: %d %s", resp.StatusCode, text)
	}
}

// Вид приёмки едет в add с формы (DK-301): умолчание агентское и без суффикса,
// смешанный и пользовательский несут барьер и причину, и причина ложится в
// раздел «Приёмка» файла задачи рядом со строкой барьера.
func TestTaskCreateAcceptKinds(t *testing.T) {
	e, c, gitLog := tasksEnv(t)

	// Умолчание: без поля accept строка агентская, суффикса вида нет.
	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/tasks",
		taskCreateJSON(t, `{"title": "Пятая, агентская по умолчанию", "r_parts": [25, 1, 1, 0, 0]}`))
	newResp(t, resp, "заведение агентской строки")
	if title, _ := taskRowField(t, getTask(t, c, e, "XR-005"), "title").(string); strings.Contains(title, "[приёмка:") {
		t.Errorf("агентское умолчание повесило суффикс: %v", title)
	}

	// Смешанный вид: суффикс на доске, барьер и причина в разделе приёмки.
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/tasks",
		taskCreateJSON(t, `{"title": "Шестая, смешанная", "r_parts": [25, 1, 1, 0, 0], "accept": "mixed", "barrier": "глаза", "reason": "вид экрана на телефоне"}`))
	newResp(t, resp, "заведение смешанной строки")
	if kind := taskRowField(t, getTask(t, c, e, "XR-006"), "accept"); kind != "mixed" {
		t.Errorf("вид смешанной строки не доехал: %v", kind)
	}
	if board := readFile(t, filepath.Join(e.proj, "docs", "TASKS.md")); !strings.Contains(board, "Шестая, смешанная [приёмка: mixed]") {
		t.Errorf("суффикс приёмки не встал в строку доски:\n%s", board)
	}
	doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-006.md"))
	for _, want := range []string{"- вид: mixed", "- барьер «глаза»: вид экрана на телефоне"} {
		if !strings.Contains(doc, want) {
			t.Errorf("в разделе «Приёмка» нет %q:\n%s", want, doc)
		}
	}

	// Пользовательский вид с барьером «согласие» и пустой причиной: строка
	// заводится, скелет приёмки без причины.
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/tasks",
		taskCreateJSON(t, `{"title": "Седьмая, согласие", "r_parts": [25, 1, 1, 0, 0], "accept": "user", "barrier": "согласие"}`))
	newResp(t, resp, "заведение пользовательской строки")
	if kind := taskRowField(t, getTask(t, c, e, "XR-007"), "accept"); kind != "user" {
		t.Errorf("вид пользовательской строки не доехал: %v", kind)
	}
	doc = readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-007.md"))
	if !strings.Contains(doc, "- барьер «согласие»") {
		t.Errorf("в файле задачи нет барьера «согласие»:\n%s", doc)
	}

	// Коммит дашборда берёт и файл приёмки, а не только доску.
	if git := readFile(t, gitLog); !strings.Contains(git, "docs/TASKS.md docs/tasks/XR-006.md") {
		t.Errorf("коммит смешанной строки не взял файл приёмки: %s", git)
	}
}

// Отказы вида у ручки те же, что у воротов add: пустой барьер у не агентского
// вида и чужой ключ отбиваются словами утилиты, доска не трогается.
func TestTaskCreateAcceptRefusals(t *testing.T) {
	e, c, _ := tasksEnv(t)
	boardPath := filepath.Join(e.proj, "docs", "TASKS.md")
	before := readFile(t, boardPath)
	cases := []struct {
		name, body, want string
	}{
		{"без барьера", taskCreateJSON(t, `{"title": "Пятая", "r_parts": [25, 1, 1, 0, 0], "accept": "user"}`), "нужен --barrier"},
		{"чужой барьер", taskCreateJSON(t, `{"title": "Пятая", "r_parts": [25, 1, 1, 0, 0], "accept": "user", "barrier": "чего"}`), "закрытого списка"},
		{"чужой вид", taskCreateJSON(t, `{"title": "Пятая", "r_parts": [25, 1, 1, 0, 0], "accept": "robot"}`), "не из {agent, mixed, user}"},
	}
	for _, tc := range cases {
		resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/tasks", tc.body)
		text := body(t, resp)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(text, tc.want) {
			t.Errorf("%s: %d %s, ожидал 400 со словами %q", tc.name, resp.StatusCode, text, tc.want)
		}
	}
	if after := readFile(t, boardPath); after != before {
		t.Errorf("отбитое заведение тронуло доску:\n%s", after)
	}
}

// Без входа не заводится ничего, чужой Origin отбивается до всякой записи.
func TestNewTaskAuthAndOrigin(t *testing.T) {
	e, c, _ := tasksEnv(t)
	boardPath := filepath.Join(e.proj, "docs", "TASKS.md")
	before := readFile(t, boardPath)
	calls := []struct{ url, body string }{
		{e.srv.URL + "/api/projects/demo/tasks", `{"title": "Пятая", "r_parts": [25, 1, 1, 0, 0]}`},
		{e.srv.URL + "/api/projects/demo/drafts", `{"title": "мысль", "prio": "mid"}`},
	}
	for _, call := range calls {
		resp := doReq(t, plainClient(), "POST", call.url, call.body)
		if text := body(t, resp); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("POST %s без входа: %d %s, ожидал 401", call.url, resp.StatusCode, text)
		}
		req, err := http.NewRequest("POST", call.url, strings.NewReader(call.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://evil.example")
		resp, err = c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s с чужим Origin: %d, ожидал 403", call.url, resp.StatusCode)
		}
	}
	if after := readFile(t, boardPath); after != before {
		t.Errorf("отбитый запрос тронул доску:\n%s", after)
	}
	if _, err := os.Stat(filepath.Join(e.proj, "docs", "tasks", "drafts")); !os.IsNotExist(err) {
		t.Errorf("отбитый запрос завёл накопитель черновиков: %v", err)
	}
}

// Экран заведения честен словами: форма одна на задачу и черновик, поля те
// же, что у правки задачи, и кнопка заведения есть и на доске, и на главной.
func TestStaticNewTaskForm(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	for _, want := range []string{
		"Новая задача",
		// Пара кнопок записи черновика (DK-370, LLD DK-354 решение 5):
		// одиночной «Записать черновик» и промежуточного экрана между ними
		// нет, обе дороги закрыты возвратами самих кнопок. Подпись второй
		// кнопки следует выбору исхода (DK-1043): «Сохранить и » стоит
		// строкой, а слово после него берёт draftModeVerb.
		"Сохранить и ",
		"грумить",
		"Что нужно сделать и зачем",
		"Завести задачу",
		"function renderNew(",
		// Вид приёмки на форме (DK-301): закрытые списки вида и барьера, поле
		// причины и рубеж у не агентского вида без барьера.
		"const ACCEPT_VALUES",
		"const BARRIER_VALUES",
		"Почему обход не годится",
		"приёмка повисает без причины",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("в static/app.js нет надписи %q", want)
		}
	}
	// Список барьера начинается пустой заглушкой: pickField выбирает первый
	// пункт сам, и без заглушки не переключенный список молча уезжал бы
	// барьером «глаза», которого человек не называл. Заглушка стоит в списке
	// значений, а не приписывается к первому option текстом, и отбивается
	// рубежом формы до отправки (замечание ревью DK-301).
	barriers := funcBody(t, text, "const BARRIER_VALUES")
	if !strings.Contains(barriers, `"", "глаза"`) {
		t.Error("список барьера не начинается пустой заглушкой: выбор по умолчанию уезжает первым настоящим ключом")
	}
	if strings.Contains(text, "ACCEPT_NAMES") || strings.Contains(text, "BARRIER_HINTS") {
		t.Error("в static/app.js есть неиспользуемые константы ACCEPT_NAMES или BARRIER_HINTS")
	}
	// Чекбокса файла на форме нет: строка без файла это дыра, и заведение не
	// предлагает её (DK-394).
	if strings.Contains(text, "nfcheck") || strings.Contains(text, "newForm.file") {
		t.Error("в static/app.js остался чекбокс заведения файла задачи")
	}
	// Кнопка стоит в накопителе, а на главной то же заведение живёт пунктом
	// меню у плюса карточки: иначе с телефона до заведения надо сначала дойти
	// до нужного проекта.
	// Заведение спрашивает вид выпадашкой у самой кнопки, и пункт ведёт сразу
	// в свою форму: отдельный экран выбора стоил лишнего перехода (решение
	// пользователя). Меню одно на все кнопки заведения.
	if menu := funcBody(t, text, "function makeMenuAt("); !strings.Contains(menu, `"/new/"`) {
		t.Error("меню заведения не ведёт в форму")
	}
	for _, fn := range []string{"function makePlus(", "function newTaskFab("} {
		if body := funcBody(t, text, fn); !strings.Contains(body, "makeMenuAt(btn") {
			t.Errorf("%s не открывает меню заведения", fn)
		}
	}
	// В накопителе своей кнопки заведения больше нет: тот же выбор «черновик
	// или задача» живёт меню плюса рядом с полем поиска, и вторая кнопка на том
	// же экране отвечала на уже заданный вопрос (решение пользователя).
	if body := funcBody(t, text, "function renderDrafts("); strings.Contains(body, "newTaskButton(") {
		t.Error("в таб черновиков вернулась своя кнопка заведения")
	}
	// Кнопки заведения, которую никуда не кладут, в статике нет: разбор входов
	// в заведение спотыкался о неё как о четвёртую дорогу, которой нет.
	if strings.Contains(text, "function newTaskButton(") {
		t.Error("в static/app.js вернулась кнопка заведения, которую никто не рисует")
	}
	// С доски заведение это кнопка в шапке рядом с поиском: полоса кнопок над
	// строками доски занимала место, ради которого экран и открыт.
	if !strings.Contains(readFile(t, filepath.Join("static", "index.html")), `id="make-btn"`) {
		t.Error("в шапке нет кнопки заведения задачи")
	}
	// Кнопка шапки открывает то же меню, что плюс карточки и плавающий плюс, а
	// не ведёт прямо на форму задачи: прежде черновик с доски было не завести
	// вовсе (замечание пользователя).
	if strings.Contains(text, `["make-btn", "/new"]`) {
		t.Error("кнопка шапки снова ведёт прямо на форму задачи, минуя выбор вида")
	}
	if !strings.Contains(text, `document.getElementById("make-btn").addEventListener(`) ||
		!strings.Contains(text, "if (project) makeMenuAt(btn, project, btn)") {
		t.Error("кнопка заведения в шапке не открывает меню выбора вида")
	}
	if strings.Contains(funcBody(t, text, "function renderBoard("), "newTaskButton(") {
		t.Error("полоса кнопок вернулась на доску")
	}
	// Слагаемые ранга не переписаны второй раз: форма берёт их из того же
	// списка, что и экран задачи.
	if n := strings.Count(text, "const RANK_PARTS"); n != 1 {
		t.Errorf("списков слагаемых в static/app.js %d, жду один на всю статику", n)
	}
	// Повторная отправка не плодит дублей: кнопки гаснут на время запроса.
	cut := strings.Index(text, "async function sendNew(")
	if cut < 0 {
		t.Fatal("в static/app.js нет sendNew: кнопку заведения нечем гасить")
	}
	part := text[cut:]
	if stop := strings.Index(part, "\n}\n"); stop > 0 {
		part = part[:stop]
	}
	if !strings.Contains(part, "disabled = true") || !strings.Contains(part, "finally") {
		t.Error("sendNew не гасит кнопки на время запроса либо не включает их назад")
	}
}

// Заведение спрашивает, что заводят, и открывает свою форму: у черновика поля
// черновика, у задачи поля строки доски, и мешать их в одной форме больше
// нечему. Несохранённое в работу не берётся, и сказано это словами.
func TestStaticNewFormSwitch(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	// Подписей под формой не осталось ни у черновика, ни у задачи: они
	// пересказывали устройство (куда ляжет файл, кто выдаст ID, что откроется
	// после записи) и объясняли кнопки, чьи подписи их и называют (замечание
	// пользователя). Пометка про то, что черновику доступен только груминг,
	// тоже снята: у формы есть «Сохранить и выполнить», и пометка говорила
	// неправду (DK-447).
	for _, gone := range []string{
		"Ляжет в docs/tasks/drafts/, ID выдаст taskctl",
		"Встанет в Backlog сразу, место выведется из ранга",
		"Взять в работу можно с карточки задачи",
		"«Сохранить» вернёт в накопитель",
		"Файл задачи docs/tasks/<ID>.md заведётся вместе со строкой",
		"Черновику доступен только груминг",
		"в работу его не взять",
		// Приписка уровня разбора пересказывала всю шкалу и занимала строку:
		// спрашивает человек о смысле уровня, и ответ стоит за значком
		// информации рядом со списком (макет DK-447).
		"уровень разбора на глаз",
		// Подсказка внутри наименования снята: подпись стоит на верхней границе
		// рамки поля (макет DK-447).
		"Заголовок-исход",
	} {
		if strings.Contains(text, gone) {
			t.Errorf("на форме заведения снова стоит подпись %q", gone)
		}
	}
	cut := strings.Index(text, "function renderNew(")
	if cut < 0 {
		t.Fatal("в static/app.js нет renderNew")
	}
	form := text[cut:]
	if stop := strings.Index(form, "\n}\n"); stop > 0 {
		form = form[:stop]
	}
	// Форма одна: и черновик, и строка уезжают одной кнопкой с одного поля.
	if !strings.Contains(form, "makeDraft(project") || !strings.Contains(form, "makeTask(project") {
		t.Error("форма заведения не отправляет оба случая: переключатель некуда вести")
	}
	// Взять в работу с формы нечего: запуска на этом экране нет вовсе.
	if strings.Contains(form, "startRun(") {
		t.Error("на форме заведения есть запуск работы: у несохранённой задачи нет ни ID, ни статуса")
	}
	// Форма собрана под свой вид: полей чужого вида на ней нет вовсе, и гасить
	// нечего. Прежде она была одна на оба случая, поля черновика стояли
	// вперемешку с полями строки доски, а гашеные чипы объясняли, чего у
	// черновика нет («каша полей», замечание пользователя).
	if strings.Contains(form, `classList.toggle("off"`) {
		t.Error("форма снова гасит чужие поля вместо того, чтобы их не носить")
	}
	if !strings.Contains(form, "draft ? { title: true }") {
		t.Error("состав полей формы не зависит от вида заводимого")
	}
	// Отдельного экрана выбора нет вовсе: он стоил лишнего перехода там, где
	// хватает выпадашки у кнопки (решение пользователя).
	if strings.Contains(text, "renderMakePick") {
		t.Error("экран выбора вернулся вместо выпадашки у кнопки")
	}
	// Разделы SCQA спрашиваются порознь, своим полем каждый: одним полем
	// черновик писался простынёй (просьба пользователя).
	if !strings.Contains(text, "DRAFT_TEMPLATE") {
		t.Error("форма черновика молчит про разделы")
	}
	// Дороги на доску в теле формы нет: она вела туда же, куда ведёт шапка
	// страницы, и стояла на экране второй такой же (замечание пользователя).
	if strings.Contains(form, "crumb:") {
		t.Error("дублирующая крошка «Доска <проект>» вернулась на форму заведения")
	}
	css := readFile(t, filepath.Join("static", "style.css"))
	for _, want := range []string{".pmenu", ".pmrow"} {
		if !strings.Contains(css, want) {
			t.Errorf("в static/style.css нет правила %q", want)
		}
	}
}

// Форма черновика встречает человека раздельными полями наименования и
// описания (DK-447, черновик DK-1252): наименование короткая строка без
// разметки, описание приходит шаблоном разделов, «### Ситуация» и соседи с
// пустыми местами под текст. Подписи обоих полей стоят на верхней границе рамок
// самих полей, подсказок внутри полей нет (макет DK-447). Полей на каждый
// раздел описания форма не заводит: «нужно было просто в поле редактирования
// вставить шаблон с разделами, а пользователь сам заполнит их, так гораздо
// гибче» (решение пользователя). Правит шаблон человек руками, а рубеж формы
// у наименования: непустая строка не длиннее потолка.
func TestStaticDraftTemplateForm(t *testing.T) {
	app := readFile(t, filepath.Join("static", "app.js"))
	for _, want := range []string{`const DRAFT_TEMPLATE = ["### Ситуация"`,
		`"### Осложнение"`, `"### Вопрос"`, `"### Гипотеза"`} {
		if !strings.Contains(app, want) {
			t.Errorf("в шаблоне черновика нет %q", want)
		}
	}
	// Полей на разделы нет вовсе, как и сборки текста из них.
	for _, gone := range []string{"DRAFT_SECTIONS", "function draftText(", `"nfsec"`,
		"form.sit", "form.comp"} {
		if strings.Contains(app, gone) {
			t.Errorf("отдельные поля разделов остались в статике: нашлось %q", gone)
		}
	}
	made := funcBody(t, app, "function renderNew(")
	// Шаблон кладётся в описание один раз за заход: перерисовка по фокусу окна
	// не должна возвращать его в очищенное рукой поле, а наименование шаблоном
	// не затрагивается вовсе.
	for _, want := range []string{"const seeded = !newForm.seeded && !newForm.body.trim();",
		"if (seeded) newForm.body = draft ? DRAFT_TEMPLATE : TASK_TEMPLATE;",
		"const title = newForm.title.trim();",
		`bodyArea.setAttribute("aria-label", draft ? "описание черновика" : "описание задачи");`,
		`bodyField.append(el("legend", "", DRAFT_BODY_LABEL));`,
		`titleLegend: draft ? DRAFT_TITLE_LABEL : ""`,
		`titleLabel: draft ? "наименование черновика" : "заголовок задачи"`} {
		if !strings.Contains(made, want) {
			t.Errorf("шаблон кладётся не тем блоком: нет %q", want)
		}
	}
	// Курсор встаёт в наименование, где человек и начинает.
	if !strings.Contains(made, "view.title.setSelectionRange(0, 0)") {
		t.Error("курсор не ставится в поле наименования: человек ищет начало сам")
	}
	// Рубеж ровно утилитин: непустое наименование и его длина, описание он не
	// спрашивает. Отказ подсвечивает само поле и говорит универсальной фразой:
	// пустота после попытки записи, длина сразу и со счётчиком (макет DK-447).
	stop := funcBody(t, app, "function draftFormRefusal(")
	if !strings.Contains(stop, `String(form.title || "").trim()`) {
		t.Error("рубеж формы черновика меряет не наименование")
	}
	for _, want := range []string{`return form.tried ? "поле обязательно для заполнения" : "";`,
		`"превышена допустимая длина поля (" + title.length + " из " + DRAFT_TITLE_LIMIT + ")"`} {
		if !strings.Contains(stop, want) {
			t.Errorf("отказ формы черновика говорит не фразой макета: нет %q", want)
		}
	}
	for _, gone := range []string{"ситуация не написана", "осложнение не написано"} {
		if strings.Contains(app, gone) {
			t.Errorf("форма всё ещё отбивает запись за раздел: %q", gone)
		}
	}
	if !strings.Contains(app, "DRAFT_TITLE_LIMIT = 72") {
		t.Error("порога наименования черновика на форме нет: о нём узнают только с ответа сервера")
	}
}

// Выход с формы заведения (замечание пользователя: «передумал, а выйти
// нечем»). У черновика выход это крестик в правом верхнем углу, и набранная
// форма спрашивает карточкой под ним: «Текст черновика будет утерян.
// Продолжить?» с кнопками «Не записывать» и «Остаться» (макет DK-447,
// состояние 5). У задачи осталась кнопка в полосе действий. Пустая форма
// закрывается сразу, набранная спрашивает и уходит по второму нажатию, туда
// же, откуда пришли. Escape ходит той же дорогой.
func TestStaticNewFormExit(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	form := funcBody(t, text, "function formPage(")
	if !strings.Contains(form, `barBtn("btn bquit"`) || !strings.Contains(form, "cfg.onQuit(quit)") {
		t.Error("у формы задачи нет выхода рядом с кнопками записи")
	}
	made := funcBody(t, text, "function renderNew(")
	for _, want := range []string{
		`el("button", "xbtn")`,
		`xbtn.append(icon("close"))`,
		`ask.append(el("p", "", "Текст черновика будет утерян. Продолжить?"))`,
		`el("button", "btn btn-leave", "Не записывать")`,
		`el("button", "btn", "Остаться")`,
		// Крестик остаётся кнопкой выхода и на набранной форме: вопрос встаёт
		// карточкой под ним, а подпись крестика не меняется.
		"xbtn.addEventListener(\"click\", () => { leaveNew(xbtn); })",
		"if (newFormFilled() && !quitArmed) {",
		`btn.rename("Задача не заведена, выйти?")`,
		`goKeepingChat(draft ? project + "/drafts" : project)`,
		"newEscape = () => { leaveNew(view.quit); };",
		// Кнопки вопроса закрывают его каждая по-своему, и вопрос стоит над
		// формой, а не в кнопке: ответ «текст будет утерян» виден глазами.
		"askLeave.addEventListener(\"click\", () => { leaveNew(null); })",
		"const stayNew = () => {"} {
		if !strings.Contains(made, want) {
			t.Errorf("выход с формы собран не тем блоком: нет %q", want)
		}
	}
	// Выход из полосы действий остался только у задачи: у черновика полоса
	// несёт одни кнопки записи, и «Не записывать» в ней больше нет.
	for _, want := range []string{`onQuit: draft ? null : (btn) => { leaveNew(btn); }`,
		`quitLabel: "Не заводить"`} {
		if !strings.Contains(made, want) {
			t.Errorf("кнопка выхода стоит не только у задачи: нет %q", want)
		}
	}
	// Клавиша живёт ровно на своём экране и не отбирает Escape у всплывашек.
	key := funcBody(t, text, "function wireNewKey(")
	for _, want := range []string{`ev.key !== "Escape" || popupsOpen.size`, "!route().make || !newEscape"} {
		if !strings.Contains(key, want) {
			t.Errorf("Escape формы заведения ловится не по месту: нет %q", want)
		}
	}
	if !strings.Contains(text, "\nwireNewKey();") {
		t.Error("Escape формы заведения никто не подключает")
	}
	// Взведённый выход виден собой, а не одним лишь текстом кнопки: у задачи
	// подсветкой кнопки, у черновика крестика и затемнением формы.
	css := readFile(t, filepath.Join("static", "style.css"))
	for _, want := range []string{".bquit.armed{", ".xbtn.on{", ".xscrim{", ".xask{"} {
		if !strings.Contains(css, want) {
			t.Errorf("взведённый выход с формы ничем не отличается от обычного: в style.css нет %q", want)
		}
	}
}

// Вид формы записи черновика по утверждённому макету (DK-447, второй круг).
// Уровень разбора стоит одной строкой: подпись, список и значок информации, а
// прежняя приписка со шкалой снята. Поля в рамках с подписью на верхней границе.
// Отказ подсвечивает поле на месте, кнопки гаснут без красной строки в полосе
// действий, а сама полоса стоит прямо на полях, без карточки.
func TestStaticDraftFormMockup(t *testing.T) {
	app := readFile(t, filepath.Join("static", "app.js"))
	made := funcBody(t, app, "function renderNew(")
	// Подсказка уровня отвечает на вопрос о смысле уровня, а не пересказывает
	// шкалу.
	if !strings.Contains(app, `const PRIO_HINT = "Определяет важность черновика и порядок его разбора в будущем."`) {
		t.Error("подсказка уровня разбора ушла от вопроса о смысле уровня")
	}
	// Строка уровня собирается в один ряд: подпись «Уровень разбора:», список
	// и значок информации с подсказкой.
	for _, want := range []string{
		`prioRow.append(el("span", "flab", "Уровень разбора:"));`,
		`const prioPick = pickField("", PRIO_VALUES, newForm.prio, (v) => {`,
		`const infoBtn = el("button", "infobtn", "i");`,
		`const prioTip = el("div", "itip", PRIO_HINT);`,
		`tipHeld = popupHold(infoWrap, shutTip);`} {
		if !strings.Contains(made, want) {
			t.Errorf("строка уровня разбора собрана не тем блоком: нет %q", want)
		}
	}
	// Обязательное поле подсвечивается попыткой записи, а не на глаз: пустая
	// нетронутая форма только гасит кнопки, порог длины работает сразу.
	for _, want := range []string{"newForm.tried = true;",
		"off: !newFormFilled() || Boolean(err)",
		`view.titleFrame.classList.toggle("err", Boolean(err))`,
		`view.titleMsg.textContent = err;`} {
		if !strings.Contains(made, want) {
			t.Errorf("подсветка обязательного поля собрана не тем блоком: нет %q", want)
		}
	}
	// Полоса действий без карточки, и гашение сверх отказа работает через
	// тот же рубеж формы.
	form := funcBody(t, app, "function formPage(")
	for _, want := range []string{`cfg.flatBar ? "abar bare" : "card abar"`,
		"const off = state.off === undefined ? false : Boolean(state.off);",
		"save.disabled = !dirty || Boolean(refusal) || off;"} {
		if !strings.Contains(form, want) {
			t.Errorf("полоса действий формы собрана не тем блоком: нет %q", want)
		}
	}
	css := readFile(t, filepath.Join("static", "style.css"))
	for _, want := range []string{".lvlrow{", ".infobtn{", ".itip{", ".dfield{", ".dfield legend{",
		".dfield.err{", ".dmsg{", ".abar.bare{", ".btn-leave{", ".xbtn{", ".xscrim{", ".tpage.nx{"} {
		if !strings.Contains(css, want) {
			t.Errorf("в static/style.css нет правила %q", want)
		}
	}
	// На телефоне кнопки записи остаются со словами: пара различается
	// глаголом, и значки без слов не сказали бы, какой путь выберет человек.
	phone := css[strings.Index(css, "@media (max-width:900px)"):]
	if !strings.Contains(phone, ".abar.bare .btn .lb{display:inline}") {
		t.Error("на телефоне у кнопок записи черновика пропали слова")
	}
}

// Пара кнопок на форме записи (DK-370, LLD DK-354 решение 5): «Сохранить»
// возвращает в накопитель, «Сохранить и грумить» либо «Сохранить и
// выполнить» той же ручкой пишет запись и поднимает разбор. Какой из двух
// исходов заказан, решает группа в меню составной кнопки, а не отдельный
// список рядом (второй круг DK-1043), и подпись кнопки следует выбору.
// Промежуточного экрана «Черновик записан» между формой и меню нет вовсе.
func TestStaticDraftSaveButtons(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	for _, want := range []string{
		`saveLabel: draft ? "Сохранить" : "Завести задачу"`,
		`label: "Сохранить и " + draftModeVerb(newForm.mode)`,
		// Список из двух пунктов, «грумить» и «выполнить», умолчание груминг.
		`[DRAFT_MODE_GROOM, "грумить"]`,
		`[DRAFT_MODE_RUN, "выполнить"]`,
		"mode: DRAFT_MODE_GROOM",
		// Вторая кнопка составная: меню несёт исход записи, а с подпиской и
		// ярусом выбирают там же, той же формой, что у экрана записи. У формы
		// черновика есть переключатель «Автоматически», и умолчание у неё ярус
		// запуска (DK-1570).
		"tiers: { list: harnessTiers(), now: RUN_TIER, auto: true },",
		`verb: (v) => "Сохранить и " + draftModeVerb(v)`,
		"onSave: (harness, tier, mode, effort) => { saveDraft(mode, harness, tier, effort); }",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("пара кнопок записи собрана не тем блоком: нет %q", want)
		}
	}
	for _, gone := range []string{
		"function draftDone(",
		`"Записать черновик"`,
		`"Записать ещё"`,
		// Отдельного селекта исхода рядом с кнопкой больше нет: приёмка первого
		// круга отклонила два органа управления на одно действие.
		"function draftModePick(",
	} {
		if strings.Contains(text, gone) {
			t.Errorf("промежуточный экран записи или отдельный список исхода остался в коде: нашлось %q", gone)
		}
	}
	// Обе кнопки живут и гаснут вместе: рубеж у них один, ручка одна, и
	// разошедшийся вид сказал бы неправду о том, что можно нажать. Составная
	// кнопка держит своё свойство disabled тем же именем, что и плоская.
	form := funcBody(t, text, "function formPage(")
	for _, want := range []string{"more.disabled = save.disabled", "more.hidden = save.hidden"} {
		if !strings.Contains(form, want) {
			t.Errorf("вторая кнопка сохранения живёт своим рубежом: нет %q", want)
		}
	}
	// Разбор поднимается той же ручкой, что и с накопителя, уводит на экран
	// записи с ходом разбора и уносит с собой выбранный исход, подписку, ярус
	// и глубину.
	made := funcBody(t, text, "function renderNew(")
	if !strings.Contains(made, `groomDraft(project, done.id, project + "/draft/" + done.id, harness || "", tier || "", mode, effort)`) {
		t.Error("«Сохранить и ...» не поднимает разбор с переходом на экран записи и с выбранным исходом")
	}
	if !strings.Contains(made, "saveDraft(mode, harness, tier, effort)") {
		t.Error("«Сохранить и ...» не передаёт выбранный исход, подписку и ярус")
	}
	// Подпись кнопки следует выбору меню без похода на сервер: рубеж живёт
	// внутри runControl, а форма только запоминает выбор.
	if !strings.Contains(made, "tell: (v) => { newForm.mode = v; }") {
		t.Error("подпись «Сохранить и ...» не следует выбору исхода")
	}
	if !strings.Contains(made, `goKeepingChat(project + "/drafts")`) {
		t.Error("«Сохранить» не возвращает в накопитель")
	}
}

// Исход на экране записи (DK-1043, второй круг): кнопка «Грумить» становится
// «Выполнить» через группу в меню составной кнопки, подсказка называет заказ
// выбранного исхода, а не тот же заказ дважды. Отдельного списка рядом нет.
func TestStaticDraftScreenModePick(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	made := funcBody(t, text, "function renderDraft(")
	for _, want := range []string{
		"let groomMode = DRAFT_MODE_GROOM;",
		`verb: (v) => (v === DRAFT_MODE_RUN ? "Выполнить" : "Грумить")`,
		"groomDraft(project, id, \"\", harness, tier, mode, effort)",
		"text.body.orderRun",
	} {
		if !strings.Contains(made, want) {
			t.Errorf("исход записи на экране записи собран не тем блоком: нет %q", want)
		}
	}
}

// Группа исхода записи это третья полоса меню составной кнопки, той же
// формой, что и остальные полосы: подпись меню не закрывает и работу не
// запускает, а руководит только переименованием широкой половины (DK-1043,
// второй круг). Стрелка меню стоит у кнопки всегда: ползунок глубины есть
// всякой работе, и вырожденного входа без выбора больше нет (DK-1570).
func TestStaticRunModeGroup(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	pick := funcBody(t, text, "function runPickBody(")
	for _, want := range []string{
		`el("span", "hph", "Что сделать с записью")`,
		"opts.modes || []",
		"opts.modeTell(pair[0])",
	} {
		if !strings.Contains(pick, want) {
			t.Errorf("группа исхода записи собрана не тем блоком: нет %q", want)
		}
	}
	ctl := funcBody(t, text, "function runControl(")
	for _, want := range []string{
		"const modeList = (modes && modes.list) || [];",
		"modes: modeList,",
		"wide.rename(modes.verb(value))",
	} {
		if !strings.Contains(ctl, want) {
			t.Errorf("составная кнопка не проводит исход записи в меню: нет %q", want)
		}
	}
}

// Быстрая запись с главной (DK-1465). Развилку «заголовок-записи» закрыл
// исполнитель: заголовок живёт в первом абзаце сырого текста, порог первой
// строки запись не отбивает, а режет заголовок по себе, и отрезанное остаётся
// телом. Мысль одним абзацем с телефона проходит целиком (кейс 10 DK-1198).
// Случаи идут через ручку и файл накопителя, а не вызовом разбора напрямую:
// регчек гоняет этот файл на старом коде, где разбора ещё нет, и краснота
// обязана выйти отказом записи, а не отсутствием символа.

// quickTitle это абзац без переносов, ровно вдвое длиннее потолка заголовка:
// в нём есть и точка до потолка, и слова за ней, оба пути реза проверяются
// одним текстом.
func quickTitle() string {
	return strings.Repeat("а", 40) + ". " + strings.Repeat("б", 40) + " хвост."
}

// Запись одним абзацем длиннее потолка проходит в накопитель без отказа:
// утилита записи получает заголовок в своём потолке, отрезанное ложится
// телом, уровень разбора не спрашивается и стоит серединой. Проверяется
// файлом, а не ответом ручки: быстрая запись обязана доехать до накопителя.
func TestDraftQuickEntry(t *testing.T) {
	e, c, _ := tasksEnv(t)
	for _, tc := range []struct {
		name, text, wantTitle string
		wantBody              []string
	}{
		{
			name:      "короткий абзац целиком заголовок",
			text:      "мысль одной строкой",
			wantTitle: "мысль одной строкой",
		},
		{
			name:      "переносы внутри абзаца схлопываются",
			text:      "первая строка\nвторая строка",
			wantTitle: "первая строка вторая строка",
		},
		{
			name:      "остальные абзацы телом",
			text:      "заголовок записи\n\nподробности письма\n\nи ещё абзац",
			wantTitle: "заголовок записи",
			wantBody:  []string{"подробности письма", "и ещё абзац"},
		},
		{
			name:      "длинный абзац режется концом предложения",
			text:      quickTitle() + "\n\nподробности ниже.",
			wantTitle: strings.Repeat("а", 40) + ".",
			wantBody:  []string{strings.Repeat("б", 40) + " хвост.", "подробности ниже."},
		},
		{
			name:      "длинный абзац без точки режется краем слова",
			text:      strings.Repeat("слово ", 30),
			wantTitle: strings.TrimSpace(strings.Repeat("слово ", 12)),
			wantBody:  []string{strings.TrimSpace(strings.Repeat("слово ", 18))},
		},
	} {
		resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts",
			`{"text": `+strconv.Quote(tc.text)+`}`)
		got := newResp(t, resp, "быстрая запись: "+tc.name)
		id, _ := got["id"].(string)
		if id == "" {
			t.Fatalf("%s: быстрая запись не завелась: %v", tc.name, got)
		}
		doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "drafts", id+".md"))
		if head := "# " + id + ": " + tc.wantTitle; !strings.HasPrefix(doc, head) {
			t.Errorf("%s: заголовок не собрался из первого абзаца:\n%s", tc.name, doc)
		}
		if n := len([]rune(tc.wantTitle)); n > 72 {
			t.Errorf("%s: заголовок из %d знаков перерос потолок утилиты", tc.name, n)
		}
		for _, part := range tc.wantBody {
			if !strings.Contains(doc, part) {
				t.Errorf("%s: кусок тела не доехал до записи: %q\n%s", tc.name, part, doc)
			}
		}
		if !strings.Contains(doc, "приоритет: средний") {
			t.Errorf("%s: уровень разбора по умолчанию не встал в шапку:\n%s", tc.name, doc)
		}
	}
}

// Пустой текст быстрой записи отбит теми же словами, что пустое наименование
// формы: рубеж один, и читать его человек должен одним способом.
func TestDraftQuickEmpty(t *testing.T) {
	e, c, _ := tasksEnv(t)
	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/drafts", `{"text": "  "}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("пустая быстрая запись не отбитa: %d", resp.StatusCode)
	}
	if text := body(t, resp); !strings.Contains(text, "поле обязательно для заполнения") {
		t.Errorf("отказ пустой записи не теми словами: %s", text)
	}
}

func TestTaskCreateWithUIPolicy(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	e, c, _ := tasksEnv(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(realGit, append([]string{"-C", e.proj}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@example.invalid")
	git("add", ".")
	git("commit", "-qm", "board")
	policy := fmt.Sprintf(`{"version":1,"board_commit":%q}`, git("rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(e.proj, "docs", ".ui-policy.json"), []byte(policy), 0644); err != nil {
		t.Fatal(err)
	}
	git("add", "docs/.ui-policy.json")
	git("commit", "-qm", "policy")
	writeScript(t, e.bin, "git", fmt.Sprintf(`if [ "$3" = push ]; then exit 0; fi
exec %q "$@"`, realGit))
	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/tasks", taskCreateJSON(t, `{"title":"Ручная задача","r_parts":[25,1,1,0,0]}`))
	got := newResp(t, resp, "ручное создание при политике UI")
	id, _ := got["id"].(string)
	if id == "" {
		t.Fatalf("нет ID: %v", got)
	}
	if !strings.Contains(readFile(t, filepath.Join(e.proj, "docs", "TASKS.md")), id) {
		t.Fatalf("нет строки %s", id)
	}
}
