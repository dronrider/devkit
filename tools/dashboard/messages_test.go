package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Переписка через состояние цели: сообщение уходит в раздел «Входящие» файла
// цели, а не в идущий процесс. Стенды используют временный HOME и
// фикстурную доску. Сценарии публикации используют настоящий Git и
// локальный bare origin, остальные подставляют исполняемую фикстуру.

const goalFileFixture = `# XR-100: Цель: пробный цикл

## Цель

DoD: стенд отработал.

## Бюджет

бюджет: week_all <= 10

## Задачи цели

Заводит нарезка первым витком.

## Журнал

- снимок 2026-08-09: week_all 10%

## Итог

Пишет последний виток.
`

const taskFileFixture = `# XR-002: Обычная задача

## Чего хотим

Задача не цель, сообщений ей не кладут.
`

// gitFakeOK пишет каждый вызов в журнал и молчит: с точки зрения сервера
// add, commit и push прошли.
func gitFakeOK(logPath string) string {
	return fmt.Sprintf("echo \"$@\" >> %q\nexit 0", logPath)
}

// messagesEnv поднимает окружение с целью XR-100 на доске (runsBoardJSON) и
// её файлом docs/tasks/XR-100.md в синтетическом проекте.
func messagesEnv(t *testing.T, gitBody string) (*testEnv, *http.Client, string) {
	t.Helper()
	e := newTestEnv(t)
	writeScript(t, e.bin, "taskctl", fmt.Sprintf("echo '%s'", runsBoardJSON))
	gitLog := filepath.Join(e.home, "git.log")
	if gitBody == "" {
		gitBody = gitFakeOK(gitLog)
	}
	writeScript(t, e.bin, "git", gitBody)
	dir := filepath.Join(e.proj, "docs", "tasks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "XR-100.md"), []byte(goalFileFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	// У обычной задачи XR-002 файл есть: без него отказ «не цель» был бы
	// неотличим от отказа «файла нет», и стенд не доказывал бы защиту чужого
	// файла.
	if err := os.WriteFile(filepath.Join(dir, "XR-002.md"), []byte(taskFileFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	return e, e.loggedClient(t), gitLog
}

func postMessage(t *testing.T, c *http.Client, e *testEnv, id, text string) *http.Response {
	t.Helper()
	return doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/goals/"+id+"/message",
		fmt.Sprintf(`{"text": %q}`, text))
}

var inboxLineRe = regexp.MustCompile(`- \d{4}-\d{2}-\d{2} \d{2}:\d{2}, из дашборда: привет виток`)

// liveCycle поднимает цели tmux-сессию оболочки: с ней работа видна живой, и
// ответ ручки говорит про следующий виток, а не про стоящий цикл.
func liveCycle(t *testing.T, e *testEnv) {
	t.Helper()
	writeTmuxFake(t, e.bin, filepath.Join(e.home, "tmux.log"), "goal-XR-100\\n")
}

// Сообщение ложится строкой во «Входящие» файла цели, раздел встаёт перед
// «Журналом», а правка уезжает git-ом: add, commit с ID в subject, push.
func TestMessageLandsInInbox(t *testing.T) {
	e, c, gitLog := messagesEnv(t, "")
	assertPublication := boardPublicationFixture(t, e, gitLog, false)
	liveCycle(t, e)

	resp := postMessage(t, c, e, "XR-100", "привет виток")
	text := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("отправка сообщения: %d %s", resp.StatusCode, text)
	}
	if !strings.Contains(text, "следующий виток") || !strings.Contains(text, "идущий не увидит") {
		t.Errorf("ответ не называет судьбу сообщения: %s", text)
	}
	doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-100.md"))
	if !inboxLineRe.MatchString(doc) {
		t.Fatalf("во «Входящих» нет строки с временем и источником:\n%s", doc)
	}
	inbox := strings.Index(doc, "## Входящие")
	journal := strings.Index(doc, "## Журнал")
	if inbox < 0 || journal < 0 || inbox > journal {
		t.Errorf("раздел «Входящие» не встал перед «Журналом»:\n%s", doc)
	}
	git := readFile(t, gitLog)
	for _, want := range []string{
		"add -- docs/tasks/XR-100.md",
		"docs(tasks): XR-100 сообщение с дашборда",
		"push",
	} {
		if !strings.Contains(git, want) {
			t.Errorf("в вызовах git нет %q: %s", want, git)
		}
	}
	assertPublication()
}

// Второе сообщение дописывается в тот же раздел, порядок отправки сохранён.
func TestMessageAppendsToExistingInbox(t *testing.T) {
	e, c, _ := messagesEnv(t, "")
	for _, text := range []string{"первое", "второе"} {
		resp := postMessage(t, c, e, "XR-100", text)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("отправка %q: %d", text, resp.StatusCode)
		}
	}
	doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-100.md"))
	if n := strings.Count(doc, "## Входящие"); n != 1 {
		t.Fatalf("разделов «Входящие» %d, ожидал один:\n%s", n, doc)
	}
	first := strings.Index(doc, "из дашборда: первое")
	second := strings.Index(doc, "из дашборда: второе")
	if first < 0 || second < 0 || first > second {
		t.Errorf("сообщения легли не по порядку отправки:\n%s", doc)
	}
}

// Сообщение это одна строка списка: переводы строк схлопываются в пробелы,
// иначе хвост многострочного текста выпал бы из разбора «Входящих».
func TestMessageMultilineCollapsed(t *testing.T) {
	e, c, _ := messagesEnv(t, "")
	resp := postMessage(t, c, e, "XR-100", "первая строка\nвторая\n\nтретья")
	resp.Body.Close()
	doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-100.md"))
	if !strings.Contains(doc, "из дашборда: первая строка вторая третья") {
		t.Errorf("многострочный текст не схлопнулся в одну строку:\n%s", doc)
	}
}

// Отказы называются словами: строки нет на доске, строка не цель, файла цели
// нет, пустое сообщение.
func TestMessageRefusals(t *testing.T) {
	e, c, gitLog := messagesEnv(t, "")
	cases := []struct {
		name, id, text string
		code           int
		want           string
	}{
		{"нет строки", "XR-999", "привет", http.StatusNotFound, "нет строки XR-999"},
		{"не цель", "XR-002", "привет", http.StatusBadRequest, "не цель"},
		{"пустой текст", "XR-100", "  \n ", http.StatusBadRequest, "пустое сообщение"},
	}
	for _, tc := range cases {
		resp := postMessage(t, c, e, tc.id, tc.text)
		text := body(t, resp)
		if resp.StatusCode != tc.code || !strings.Contains(text, tc.want) {
			t.Errorf("%s: %d %s, ожидал %d с %q", tc.name, resp.StatusCode, text, tc.code, tc.want)
		}
	}
	// Отказ «не цель» бережёт чужой файл: сообщение в файл обычной задачи не
	// легло, файл остался фикстурой байт в байт.
	if doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-002.md")); doc != taskFileFixture {
		t.Errorf("отказ «не цель» тронул файл обычной задачи:\n%s", doc)
	}
	if err := os.Remove(filepath.Join(e.proj, "docs", "tasks", "XR-100.md")); err != nil {
		t.Fatal(err)
	}
	resp := postMessage(t, c, e, "XR-100", "привет")
	text := body(t, resp)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(text, "файла цели docs/tasks/XR-100.md") {
		t.Errorf("без файла цели: %d %s, ожидал 404 со словами про файл", resp.StatusCode, text)
	}
	if git := readFile(t, gitLog); strings.Contains(git, "commit") {
		t.Errorf("отказ дошёл до git commit: %s", git)
	}
}

// Регресс DK-270: goalFile собирал путь жёсткой склейкой docs/tasks/<ID>.md
// мимо ссылки строки доски, а goalDocPath журнала шёл по ссылке. У цели с
// нестандартной ссылкой сообщение легло бы не туда, откуда его читают журнал
// и экран. Сообщение обязано лечь в файл по ссылке, обычное место остаётся
// нетронутым, и журнал обязан читать тот же файл.
func TestMessageLandsAtLinkedGoalPath(t *testing.T) {
	e := newTestEnv(t)
	writeScript(t, e.bin, "taskctl", fmt.Sprintf("echo '%s'", journalBoardJSON("goals/XR-100.md")))
	gitLog := filepath.Join(e.home, "git.log")
	writeScript(t, e.bin, "git", gitFakeOK(gitLog))
	linked := filepath.Join(e.proj, "docs", "goals", "XR-100.md")
	writeDocAt(t, linked, goalDocFixture)
	c := e.loggedClient(t)

	resp := postMessage(t, c, e, "XR-100", "привет по ссылке")
	text := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("отправка сообщения по ссылке: %d %s", resp.StatusCode, text)
	}
	doc := readFile(t, linked)
	if !strings.Contains(doc, "из дашборда: привет по ссылке") {
		t.Fatalf("сообщение не легло в файл по ссылке:\n%s", doc)
	}
	if _, err := os.Stat(filepath.Join(e.proj, "docs", "tasks", "XR-100.md")); err == nil {
		t.Errorf("сообщение попало на обычное место docs/tasks/XR-100.md мимо ссылки")
	}
	if git := readFile(t, gitLog); !strings.Contains(git, "add -- docs/goals/XR-100.md") {
		t.Errorf("коммит не назвал файл по ссылке: %s", git)
	}

	// Тот же файл читает журнал: ручки сходятся на одном пути по ссылке.
	logText := body(t, doReq(t, c, "GET", e.srv.URL+"/api/projects/demo/goals/XR-100/log", ""))
	if !strings.Contains(logText, "docs/goals/XR-100.md") || !strings.Contains(logText, goalDocLines[0]) {
		t.Errorf("журнал не читает файл по той же ссылке: %s", logText)
	}
}

// Предел тела называется своими словами, а не «жду JSON»: JSON сверх предела
// был нормальный. Под пределом сообщение проходит как обычно.
func TestMessageBodyLimit(t *testing.T) {
	e, c, _ := messagesEnv(t, "")

	under := strings.Repeat("а", 4000)
	resp := postMessage(t, c, e, "XR-100", under)
	text := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("сообщение под пределом: %d %s", resp.StatusCode, text)
	}
	doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-100.md"))
	if !strings.Contains(doc, "из дашборда: "+under) {
		t.Errorf("сообщение под пределом не легло во «Входящие»")
	}

	resp = postMessage(t, c, e, "XR-100", strings.Repeat("б", 20000))
	text = body(t, resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("тело сверх предела: %d %s, ожидал 400", resp.StatusCode, text)
	}
	if !strings.Contains(text, "предела 16 КБ") {
		t.Errorf("отказ не называет предел: %s", text)
	}
	if doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-100.md")); strings.Contains(doc, "ббб") {
		t.Errorf("тело сверх предела дописало файл цели")
	}
}

// Провал пуша не съедает сообщение молча: запись на месте, а причина
// называется полем note.
func TestMessagePushFailureNamed(t *testing.T) {
	e, c, gitLog := messagesEnv(t, "")
	assertPublication := boardPublicationFixture(t, e, gitLog, true)

	resp := postMessage(t, c, e, "XR-100", "привет виток")
	text := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("отправка при сломанном push: %d %s", resp.StatusCode, text)
	}
	if !strings.Contains(text, "пуш доски не прошёл") || !strings.Contains(text, "не принята") || !strings.Contains(text, "нет доступа к origin") {
		t.Errorf("провал пуша не назван: %s", text)
	}
	doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-100.md"))
	if !strings.Contains(doc, "из дашборда: привет виток") {
		t.Errorf("сообщение пропало вместе с провалом пуша:\n%s", doc)
	}
	assertPublication()
}

// GET отдаёт лежащие строки «Входящих»: по ним клиент показывает «ждёт
// витка». Пустой раздел отдаётся пустым списком и молча: служебные слова про
// непрочитанное сняты вместе с подсказками панели (DK-957).
func TestMessagePendingList(t *testing.T) {
	e, c, _ := messagesEnv(t, "")

	resp := doReq(t, c, "GET", e.srv.URL+"/api/projects/demo/goals/XR-100/message", "")
	text := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("пустые «Входящие» не прочитались: %d %s", resp.StatusCode, text)
	}
	if strings.Contains(text, "note") || strings.Contains(text, "пусто") {
		t.Errorf("ручка снова говорит словами о пустоте: %s", text)
	}

	for _, msg := range []string{"первое", "второе"} {
		r := postMessage(t, c, e, "XR-100", msg)
		r.Body.Close()
	}
	resp = doReq(t, c, "GET", e.srv.URL+"/api/projects/demo/goals/XR-100/message", "")
	text = body(t, resp)
	for _, want := range []string{"из дашборда: первое", "из дашборда: второе"} {
		if !strings.Contains(text, want) {
			t.Errorf("в pending нет %q: %s", want, text)
		}
	}
	if strings.Contains(text, "note") {
		t.Errorf("note при непустых «Входящих»: %s", text)
	}
}

// Повтор того же текста второй строки во «Входящих» не заводит: на слабой
// связи ответ теряется, человек жмёт «Отправить» ещё раз, и виток получал бы
// одно сообщение дважды (DK-281). Ответ при этом остаётся успешным и называет
// лежащую строку. Подхваченное витком из раздела уходит, и тот же текст после
// подхвата кладётся заново: ключ повтора это неподхваченные строки.
func TestMessageRepeatKeepsOneLine(t *testing.T) {
	e, c, _ := messagesEnv(t, "")
	path := filepath.Join(e.proj, "docs", "tasks", "XR-100.md")

	first := body(t, postMessage(t, c, e, "XR-100", "проверь ленту"))
	resp := postMessage(t, c, e, "XR-100", "проверь ленту")
	second := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("повтор отбит: %d %s", resp.StatusCode, second)
	}
	if !strings.Contains(second, "уже лежит во «Входящих»") {
		t.Errorf("повтор не назван словами: %s", second)
	}
	if line(t, first) != line(t, second) {
		t.Errorf("повтор назвал другую строку: %q и %q", line(t, first), line(t, second))
	}
	doc := readFile(t, path)
	if got := strings.Count(doc, "из дашборда: проверь ленту"); got != 1 {
		t.Fatalf("во «Входящих» %d строк одного сообщения, ждал одну:\n%s", got, doc)
	}

	// Другой текст ложится своей строкой: дедупликация не глотает переписку.
	postMessage(t, c, e, "XR-100", "и журнал тоже").Body.Close()
	if got := len(inboxLines(readFile(t, path))); got != 2 {
		t.Errorf("во «Входящих» %d строк, ждал две:\n%s", got, readFile(t, path))
	}

	// Виток подхватил строки и убрал их: тот же текст после этого снова
	// ложится во «Входящие».
	cleared := strings.ReplaceAll(readFile(t, path), "## Входящие", "## Пусто")
	if err := os.WriteFile(path, []byte(cleared), 0o644); err != nil {
		t.Fatal(err)
	}
	postMessage(t, c, e, "XR-100", "проверь ленту").Body.Close()
	if got := len(inboxLines(readFile(t, path))); got != 1 {
		t.Errorf("после подхвата сообщение не легло заново:\n%s", readFile(t, path))
	}
}

// idleFlag достаёт из ответа признак стоящего цикла: клиент разводит плашку по
// нему, а не по разбору русской фразы.
func idleFlag(t *testing.T, resp string) bool {
	t.Helper()
	var v struct {
		Idle bool `json:"idle"`
	}
	if err := json.Unmarshal([]byte(resp), &v); err != nil {
		t.Fatalf("ответ не разобрался: %v (%s)", err, resp)
	}
	return v.Idle
}

// Стоящий цикл назван словами в ответе ручки, и молчаливого «ждёт витка» при
// нём больше нет: до DK-319 ответ обещал следующий виток и законченной работе,
// а человек писал завершившемуся агенту и ждал ответа, которого не будет.
// Строка при этом ложится во «Входящие» как прежде: поднятый виток её
// прочитает.
func TestMessageAtIdleCycleSaysSo(t *testing.T) {
	e, c, _ := messagesEnv(t, "")
	path := filepath.Join(e.proj, "docs", "tasks", "XR-100.md")

	text := body(t, postMessage(t, c, e, "XR-100", "закрывай задачу"))
	if !strings.Contains(text, "цикл цели XR-100 не идёт") || !idleFlag(t, text) {
		t.Errorf("ответ при стоящем цикле не назвал его стоящим: %s", text)
	}
	if strings.Contains(text, "следующий виток") {
		t.Errorf("ответ обещает виток там, где поднимать его некому: %s", text)
	}
	if got := len(inboxLines(readFile(t, path))); got != 1 {
		t.Errorf("строка не легла во «Входящие»:\n%s", readFile(t, path))
	}

	// Повтор той же реплики тоже не молчит: человек жмёт «Отправить» второй раз
	// как раз потому, что ответа не дождался.
	again := body(t, postMessage(t, c, e, "XR-100", "закрывай задачу"))
	if !strings.Contains(again, "не идёт") || !strings.Contains(again, "уже лежит") || !idleFlag(t, again) {
		t.Errorf("повтор при стоящем цикле не назвал стоящий цикл: %s", again)
	}
	if got := len(inboxLines(readFile(t, path))); got != 1 {
		t.Errorf("повтор при стоящем цикле завёл вторую строку:\n%s", readFile(t, path))
	}

	// Поднятый цикл возвращает прежний ответ: обещание следующего витка при
	// живой работе честно, и путать его с отказом нельзя.
	liveCycle(t, e)
	live := body(t, postMessage(t, c, e, "XR-100", "и журнал тоже"))
	if !strings.Contains(live, "следующий виток") || idleFlag(t, live) {
		t.Errorf("ответ при идущем цикле назвал цикл стоящим: %s", live)
	}
}

// meeting делает встречу горутин на шве записи: пришедшие ждут друг друга и
// расходятся, когда собрались все либо когда вышел срок. Без замка все
// попытки доходят до записи разом, под замком дальше первой не проходит
// никто, и разницу видно и по счётчику, и по самому файлу цели.
func meeting(hands int) (probe func(root string), count func() int) {
	var mu sync.Mutex
	arrived := 0
	met := make(chan struct{})
	return func(string) {
			mu.Lock()
			arrived++
			if arrived == hands {
				close(met)
			}
			mu.Unlock()
			select {
			case <-met:
			case <-time.After(300 * time.Millisecond):
			}
		}, func() int {
			mu.Lock()
			defer mu.Unlock()
			return arrived
		}
}

// Разные сообщения, отправленные разом, все доходят до «Входящих». Файл цели
// переписывается целиком поверх прочитанного снимка, поэтому без замка запись
// второго ложится поверх первой и сообщение пропадает молча (замечание ревью
// DK-287): не дубль, а потеря.
func TestMessageConcurrentSendKeepsEveryLine(t *testing.T) {
	e, c, _ := messagesEnv(t, "")
	path := filepath.Join(e.proj, "docs", "tasks", "XR-100.md")

	const hands = 4
	probe, _ := meeting(hands)
	e.s.inboxProbe = probe

	var wg sync.WaitGroup
	for i := 0; i < hands; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			postMessage(t, c, e, "XR-100", fmt.Sprintf("сообщение %d", n)).Body.Close()
		}(i)
	}
	wg.Wait()

	doc := readFile(t, path)
	for i := 0; i < hands; i++ {
		if !strings.Contains(doc, fmt.Sprintf("из дашборда: сообщение %d", i)) {
			t.Errorf("сообщение %d потерялось под чужой записью:\n%s", i, doc)
		}
	}
}

// Один текст, отправленный разом, ложится одной строкой. Случай не
// выдуманный: очередь исходящих дожимает сообщение своим циклом в каждой
// открытой вкладке чата, и по событию online обе шлют его почти одновременно
// (DK-287). Одного числа строк тут мало: при одинаковом тексте и совпавшей до
// минуты метке потерянная запись выглядит так же, как отбитый повтор, поэтому
// стенд смотрит ещё и сколько запросов дошло до записи. Под замком дальше
// сверки проходит один, остальные видят его строку и уходят повтором.
func TestMessageConcurrentSendKeepsOneLine(t *testing.T) {
	e, c, _ := messagesEnv(t, "")
	path := filepath.Join(e.proj, "docs", "tasks", "XR-100.md")

	const hands = 4
	probe, arrived := meeting(hands)
	e.s.inboxProbe = probe

	var wg sync.WaitGroup
	for i := 0; i < hands; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			postMessage(t, c, e, "XR-100", "проверь ленту").Body.Close()
		}()
	}
	wg.Wait()

	if got := arrived(); got != 1 {
		t.Errorf("до записи дошло запросов: %d, ждал один: сверка с лежащим идёт не под замком", got)
	}
	doc := readFile(t, path)
	if got := strings.Count(doc, "из дашборда: проверь ленту"); got != 1 {
		t.Fatalf("во «Входящих» %d строк одного сообщения, ждал одну:\n%s", got, doc)
	}
}

// Замок стоит на репозитории, а не на всём дашборде: под ним держится и
// коммит с пушем, а недоступный origin одного проекта запирал бы отправку во
// все доски разом (замечание ревью DK-287). Стенд держит запись одного
// проекта и смотрит, что сообщение соседнего уходит, не дожидаясь его.
func TestMessageInboxLockIsPerProject(t *testing.T) {
	e, c, _ := messagesEnv(t, "")
	// Второй проект того же дома: доску ему отдаёт та же фикстура taskctl, и
	// цель XR-100 у него своя.
	other := filepath.Join(filepath.Dir(e.proj), "vtoroy")
	mkProject(t, other)
	dir := filepath.Join(other, "docs", "tasks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "XR-100.md"), []byte(goalFileFixture), 0o644); err != nil {
		t.Fatal(err)
	}

	holding := make(chan struct{})
	release := make(chan struct{})
	e.s.inboxProbe = func(root string) {
		if root != e.proj {
			return
		}
		close(holding)
		<-release
	}

	held := make(chan struct{})
	go func() {
		defer close(held)
		postMessage(t, c, e, "XR-100", "первый проект").Body.Close()
	}()
	<-holding

	free := make(chan struct{})
	go func() {
		defer close(free)
		doReq(t, c, "POST", e.srv.URL+"/api/projects/vtoroy/goals/XR-100/message",
			`{"text": "второй проект"}`).Body.Close()
	}()
	select {
	case <-free:
	case <-time.After(3 * time.Second):
		t.Error("замок одного проекта держит отправку в остальные: он общий на весь дашборд")
	}
	close(release)
	<-held

	doc := readFile(t, filepath.Join(other, "docs", "tasks", "XR-100.md"))
	if !strings.Contains(doc, "из дашборда: второй проект") {
		t.Errorf("сообщение соседнего проекта не легло:\n%s", doc)
	}
}

// Своей дашборд считает строку своего же вида: дата, время и подпись в
// начале. Рукописная строка, где та же фраза попалась в тексте, повтором не
// считается и настоящую отправку не отбивает (замечание ревью DK-281).
func TestMessageHandWrittenLineIsNotRepeat(t *testing.T) {
	e, c, _ := messagesEnv(t, "")
	path := filepath.Join(e.proj, "docs", "tasks", "XR-100.md")
	doc := readFile(t, path)
	hand := "- заметка себе: строка, из дашборда: проверь ленту, выглядит своей\n"
	if err := os.WriteFile(path, []byte(addInboxLine(doc, strings.TrimSuffix(hand, "\n"))), 0o644); err != nil {
		t.Fatal(err)
	}

	resp := postMessage(t, c, e, "XR-100", "проверь ленту, выглядит своей")
	text := body(t, resp)
	if strings.Contains(text, "уже лежит во «Входящих»") {
		t.Fatalf("рукописная строка сошла за свою и отбила отправку: %s", text)
	}
	if got := len(inboxLines(readFile(t, path))); got != 2 {
		t.Errorf("во «Входящих» %d строк, ждал две:\n%s", got, readFile(t, path))
	}
}

// line достаёт поле line из ответа ручки message.
func line(t *testing.T, resp string) string {
	t.Helper()
	var v struct {
		Line string `json:"line"`
	}
	if err := json.Unmarshal([]byte(resp), &v); err != nil {
		t.Fatalf("ответ не разобрался: %v (%s)", err, resp)
	}
	return v.Line
}

// Без входа 401 и ни одной строки данных, чужой Origin на изменяющем методе
// отбивается до всякой записи.
func TestMessageLoginAndOrigin(t *testing.T) {
	e, c, _ := messagesEnv(t, "")
	plain := plainClient()
	for _, call := range []struct{ method, body string }{
		{"GET", ""},
		{"POST", `{"text": "привет"}`},
	} {
		resp := doReq(t, plain, call.method, e.srv.URL+"/api/projects/demo/goals/XR-100/message", call.body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s без входа: %d, ожидал 401", call.method, resp.StatusCode)
		}
	}
	req, err := http.NewRequest("POST", e.srv.URL+"/api/projects/demo/goals/XR-100/message",
		strings.NewReader(`{"text": "привет"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "http://evil.example")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("чужой Origin: %d, ожидал 403", resp.StatusCode)
	}
	doc := readFile(t, filepath.Join(e.proj, "docs", "tasks", "XR-100.md"))
	if strings.Contains(doc, "Входящие") {
		t.Errorf("отбитый запрос дописал файл цели:\n%s", doc)
	}
}

// Файл цели без «Журнала» тоже принимает сообщение: раздел встаёт в конец
// файла, а не теряется.
func TestAddInboxLineWithoutJournal(t *testing.T) {
	doc := "# XR-7: Цель: без журнала\n\n## Цель\n\nТекст.\n"
	got := addInboxLine(doc, "- 2026-08-10 12:00, из дашборда: привет")
	if !strings.HasSuffix(got, "## Входящие\n\n- 2026-08-10 12:00, из дашборда: привет\n") {
		t.Errorf("раздел не встал в конец файла:\n%q", got)
	}
	if lines := inboxLines(got); len(lines) != 1 || !strings.Contains(lines[0], "привет") {
		t.Errorf("вставленная строка не читается назад: %v", lines)
	}
}

// «Входящие» в середине файла: строки раздела читаются до следующего
// заголовка, чужие списки («Журнал») в pending не попадают.
func TestInboxLinesStopAtNextSection(t *testing.T) {
	doc := "## Входящие\n\n- 2026-08-10 12:00, из дашборда: первое\n\n## Журнал\n\n- снимок 2026-08-09: week_all 10%\n"
	lines := inboxLines(doc)
	if len(lines) != 1 || !strings.Contains(lines[0], "первое") {
		t.Errorf("разбор «Входящих» зацепил соседний раздел: %v", lines)
	}
}

// Экран чата честен словами макета, и слов этих ровно столько, сколько нужно.
// Обещание доставки несёт сама реплика: лежащая подписана «ждёт витка», и по
// этой подписи видно, что цикл стоит. Плашки над полем ввода и служебной
// строки про пустые «Входящие» тут больше нет (DK-957): человек читал их на
// каждой цели заново и закрывал крестиком.
func TestStaticChatHonesty(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	for _, want := range []string{
		"ждёт витка",
		"доставлено агенту",
		"Написать агенту...",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("в static/app.js нет честной надписи %q", want)
		}
	}
	for _, gone := range []string{
		"Сообщение уйдёт агенту",
		"Он отреагирует на него на следующей рабочей итерации",
		"Идущий виток получит его за минуты",
		"Цикл цели не идёт",
		"во «Входящих» пусто",
	} {
		if strings.Contains(text, gone) {
			t.Errorf("в static/app.js вернулась снятая подсказка %q", gone)
		}
	}
}

// Реплика человека несёт своё состояние и встаёт в ленту до ответа сервера
// (DK-281): отправку и потерю связи видно на самой реплике, а не строкой в
// углу экрана, неушедшая остаётся в очереди и дожимается сама (DK-287), а
// подхваченная витком не исчезает, а подписывается прочитанной.
func TestStaticChatMessageStates(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	for _, want := range []string{"в очереди", "ждёт витка", "доставлено агенту", "прочитано агентом"} {
		if !strings.Contains(text, want) {
			t.Errorf("в static/app.js нет состояния реплики %q", want)
		}
	}
	body := funcBody(t, text, "function makeOutbox(")
	// Кнопки повтора на реплике нет: неушедшее дожимает сам дашборд (DK-287).
	// Проверяются рендеры реплик. В composer той же панели отдельно стоит
	// явный повтор разбора, который не относится к доставке сообщения.
	for _, part := range []string{body, funcBody(t, text, "function makeEcho("), funcBody(t, text, "function chatBubble(")} {
		if strings.Contains(part, "Повторить") {
			t.Error("на реплике осталась кнопка «Повторить»: отправка снова уперлась в человека")
		}
	}
	// Пузырь рисуется до запроса, а не после ответа: порядок и есть предмет
	// починки.
	shown := strings.Index(body, `state: "queued"`)
	post := strings.Index(body, `await api(url, { method: "POST"`)
	if strings.Index(body, "mine.push(m)") < 0 || shown < 0 || post < 0 {
		t.Error("реплика встаёт в ленту после ответа сервера: на слабой связи отправка снова выглядит непрошедшей")
	}
	if !strings.Contains(body, `m.state = "queued"`) {
		t.Error("провал отправки не оставляет реплику в очереди")
	}
	if !strings.Contains(body, `m.state = "read"`) && !strings.Contains(body, `: "read"`) {
		t.Error("подхваченная витком реплика не подписывается прочитанной")
	}
	if !strings.Contains(body, "sentWrite(project, id, mine)") {
		t.Error("свои отправки не запоминаются: после перезагрузки след прочитанного пропадёт")
	}
}

// Обрыв связи это исключение из fetch, а не ответ со статусом, и проверкой
// текста исходника такой случай не берётся: он виден только исполнением. То
// же с автоповтором очереди, где предмет проверки это растущая пауза, событие
// online и переживший перезагрузку список. Стенд поднимает статику в node с
// заглушкой DOM, игрушечными часами и игрушечными «Входящими», рвёт связь и
// смотрит, что осталось на экране, в хранилище браузера и в файле цели. Без
// node шаг пропускается: узел стенда, а не рабочей части, и валить из-за него
// пакет не за что.
func TestChatOutboxQueueSendsItself(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node не найден: стенд очереди исходящих пропущен")
	}
	cmd := exec.Command(node, filepath.Join("testdata", "outbox_offline.mjs"),
		filepath.Join("static", "app.js"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("очередь исходящих на оборванной связи: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}

// Второе нажатие «Отправить» подряд не уходит вслепую: кнопка на время
// отправки гаснет, а серверная дедупликация добивает случай оборванного
// ответа.
func TestStaticChatSendGuard(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	body := funcBody(t, text, "function chatPanel(")
	if !strings.Contains(body, "send.disabled = true") {
		t.Error("кнопка отправки не гаснет на время запроса: двойное нажатие снова шлёт два запроса")
	}
	// Возврат кнопки собран отдельным замыканием: дорог у реплики две (подъём
	// нового чата и ручка живого), и обе кончаются одним и тем же хвостом.
	if !strings.Contains(body, "const readySend = () => { send.disabled") ||
		!strings.Contains(body, ".finally(readySend)") {
		t.Error("кнопка отправки не загорается назад: после первой реплики писать станет нечем")
	}
}

// Вход в разговор на всех экранах называется чатом агента: «Переписка» ушла из
// кнопок и подписей вместе с жаргоном витков, после DK-435 ушёл и «живой
// статус» отдельным экраном, а переделка POC свела оба слова к одному, тому,
// которым разговор зовут и в шапке дашборда.
func TestStaticChatNamedAgentChat(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	if !strings.Contains(text, `"Чат агента"`) {
		t.Error("в static/app.js нет входа «Чат агента»")
	}
	if strings.Contains(text, `"Переписка"`) || strings.Contains(text, `"переписка "`) {
		t.Error("в static/app.js осталась надпись «Переписка»")
	}
}

// Разговор обычной задачи больше не отбивается словами «не цель» (DK-435), и
// ручкой цель тоже больше не отличается: переделка POC свела разговор к сессии,
// и реплика едет её ручкой, что у цели, что у обычной задачи. Дорога называет
// один из трёх видов, и все три ведут к живому агенту. Строкой доски цель
// узнаётся всё равно: по ней подписана кнопка продолжения работы.
func TestStaticChatGoalHandledByWay(t *testing.T) {
	app := readFile(t, filepath.Join("static", "app.js"))
	state := funcBody(t, app, "async function chatState(")
	if !strings.Contains(state, "isGoalRow(board, st.task)") {
		t.Error("панель узнаёт цель не по строке доски: гейт разойдётся с полосой действий")
	}
	way := funcBody(t, app, "function chatWay(")
	for _, want := range []string{`kind: "new"`, `kind: "say"`, `kind: "resume"`} {
		if !strings.Contains(way, want) {
			t.Errorf("дорога реплики не называет вид %q: панели нечем выбрать ход отправки", want)
		}
	}
	panel := funcBody(t, app, "function chatPanel(")
	if !strings.Contains(panel, `encodeURIComponent(st.sid) + "/say"`) {
		t.Error("реплика уходит не ручкой разговора: у сессии свой вход, и мимо него она не доедет")
	}
	if !strings.Contains(panel, `st.isGoal ? "Продолжить цель "`) {
		t.Error("кнопка продолжения не отличает цель: у цели виток, у задачи ход работы")
	}
	if strings.Contains(app, "не цель: переписка идёт только с циклом цели") {
		t.Error("панель снова отбивает обычную задачу словами «не цель»")
	}
}

// Лента открывается хвостом: читается последняя порция реплик, лента сразу
// стоит внизу, а история подгружается сама от прокрутки вверх через ?before=
// (DK-434). Курсор истории это устойчивый ключ записи, а не её номер в слитой
// ленте: боковые журналы субагентов растут, номер от заезда к заезду плывёт, и
// страницы шли с нахлёстами и дырами. Кусок с DK-371 общий, и чат берёт его
// вызовом: своей копии этой механики у него больше нет.
func TestStaticChatOpensAtTail(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	body := funcBody(t, text, "async function wireFeed(")
	for _, want := range []string{`"?n=" + tail`, `"?before=" + encodeURIComponent(firstKey)`,
		`"&n=" + page`, "atStart.hidden"} {
		if !strings.Contains(body, want) {
			t.Errorf("в ленте разговора нет %q: хвост и история подаются не так", want)
		}
	}
	if !strings.Contains(body, "firstKey = itemCursor(") {
		t.Error("курсор истории берётся не ключом записи: страницы пойдут с нахлёстом")
	}
	draw := strings.Index(body, "\n  draw();")
	// Прокрутка вниз ищется той строкой, что стоит при открытии: то же
	// присваивание есть в удержании начального экрана, и оно идёт выше по файлу.
	bottom := strings.Index(body, "else scroll.scrollTop = scroll.scrollHeight;")
	if draw < 0 || bottom < 0 || draw > bottom {
		t.Error("лента прокручивается вниз не после первой отрисовки: открытие хвостом не сработает")
	}
	chat := funcBody(t, text, "function wireChatFeed(")
	if !strings.Contains(chat, "return wireFeed(project, sid, {") {
		t.Error("панель поднимает ленту не общим куском: вторая копия вернулась")
	}
	if !strings.Contains(chat, "tail: CHAT_TAIL") {
		t.Error("чат открывается не хвостом: размер хвоста ленте не назван")
	}
}

// Якорь ленты: перед перерисовкой меряется, стоит ли лента внизу, и низ
// держится только тогда; из истории прокрутку вниз не бросает. Коробка
// прокрутки приходит параметром: у чата прокручивается сама лента, у
// транскрипта вся панель.
func TestStaticChatKeepsPlace(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	body := funcBody(t, text, "async function wireFeed(")
	measure := strings.Index(body, "const bottom = atBottom(scroll);")
	// Сборка ленты зовётся не голым sync: поверх неё красится нить, и точка
	// пересборки ищется по самому вызову, без хвоста строки.
	rebuild := strings.Index(body, "sync(box, items)")
	if measure < 0 || rebuild < 0 || measure > rebuild {
		t.Error("положение ленты мерится после перерисовки: якорь взят с уже сброшенной прокрутки")
	}
	if !strings.Contains(body, "keepPlace(scroll, rest)") {
		t.Error("лента не возвращается на прежнее место: взгляд в историю сорвёт дострение")
	}
	// Пришедшая потоком реплика идёт тем же путём, что и все: перерисовкой с
	// якорем. Своей прокрутки у обработчика нет, иначе он бросал бы ленту вниз
	// из истории, которую человек в этот момент читает.
	on := strings.Index(body, "es.onmessage = (ev) => {")
	off := strings.Index(body, "es.onerror")
	if on < 0 || off < on {
		t.Fatal("в ленте нет обработчика потока: дострение проверять не на чем")
	}
	stream := body[on:off]
	if !strings.Contains(stream, "draw();") {
		t.Error("пришедшая потоком реплика не перерисовывает ленту")
	}
	if strings.Contains(stream, "scrollTop") {
		t.Error("дострение прокручивает вниз мимо якоря")
	}
}

// Время и день реплики берутся в поясе клиента: вырезка символов из метки
// показывала бы UTC, и на телефоне это враньё.
func TestStaticChatTimeIsLocal(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	for _, name := range []string{"function localTime(", "function localDay(", "function localDayKey("} {
		if !strings.Contains(text, name) {
			t.Errorf("в static/app.js нет %s: время реплик осталось строкой транскрипта", name)
		}
	}
	if !strings.Contains(funcBody(t, text, "function localTime("), "toLocaleTimeString") {
		t.Error("localTime не спрашивает пояс клиента")
	}
	for _, head := range []string{"function wireChatFeed(", "async function wireFeed(",
		"function replyEl("} {
		if strings.Contains(funcBody(t, text, head), ".slice(11, 16)") {
			t.Errorf("%s режет время строкой вместо пояса клиента", head)
		}
	}
}

// mdSourceConsts и mdSourceFuncs называют ровно то, что рендер зовёт на
// самом деле (DK-1132): инлайн-код тянет за собой ссылку в коде и кнопку
// копирования, кнопка собирает значок. Список один на сборку модуля
// (mdSource) и на сторож полноты (TestMdSourceCutsEveryCalledName), иначе они
// разойдутся так же, как разошлись вырезка и статика в DK-1120.
var mdSourceConsts = []string{"const MD_INLINE", "const MD_MENTION =", "const boardPrefixes", "const CODE_URL"}

var mdSourceFuncs = []string{
	"function el(", "function mdGo(", "function mentionAddr(", "function projectOfPrefix(",
	"function mdText(", "function mdLink(", "function mdInline(", "function mdRender(",
	"function codeLinkify(", "function inlineCodeTaken(", "function inlineCodeSpan(",
	"function copyInto(", "function copyBtn(", "function icon(",
	"function mdCodeBlock(", "function wrapScroll(",
}

// mdSource собирает рендер markdown из статики: тесты гоняют его как есть,
// поэтому вырезаются те же строки, что уедут в браузер, а не их пересказ.
func mdSource(t *testing.T, text string) string {
	t.Helper()
	// Разбор строчной разметки стоит на двух выражениях: MD_INLINE режет саму
	// разметку, MD_MENTION узнаёт в остатке упоминание задачи или документа.
	// Память префиксов досок едет сюда же: без неё автоссылка не собирается.
	var parts []string
	for _, want := range mdSourceConsts {
		line := ""
		for _, l := range strings.Split(text, "\n") {
			if strings.HasPrefix(l, want) {
				line = l
				break
			}
		}
		if line == "" {
			t.Fatalf("в static/app.js нет %s: рендер markdown не собрать", want)
		}
		parts = append(parts, line)
	}
	for _, head := range mdSourceFuncs {
		parts = append(parts, funcBody(t, text, head)+"\n}")
	}
	return strings.Join(parts, "\n\n")
}

// mdHTML прогоняет реплики через рендер под node с игрушечным DOM: узлы
// сериализуются с экранированием, поэтому в ответе видно ровно то, что
// увидел бы браузер.
func mdHTML(t *testing.T, inputs []string) []string {
	return mdHTMLAt(t, inputs, "")
}

func mdHTMLAt(t *testing.T, inputs []string, where string) []string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node не найден, юниты рендера markdown не гоняются")
	}
	cases, err := json.Marshal(inputs)
	if err != nil {
		t.Fatal(err)
	}
	dom := `
function esc(s) {
  return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
}
class N {
  // dataset у игрушечного узла свой и в разметку не едет: номер исходной
  // строки рендер вешает на каждый пункт списка (DK-864), а читает его
  // панель, не браузер.
  constructor(tag) {
    this.tag = tag; this.kids = []; this.attrs = {}; this.dataset = {};
    const attrs = this.attrs;
    // classList.add сюда доходит из inlineCodeSpan (DK-1120, класс "tap") и
    // из copyInto (отклик "ok"/"bad"): сборка не должна падать на них, вид
    // класса тесты не проверяют.
    this.classList = {
      add(name) {
        const cur = attrs.class ? attrs.class.split(" ") : [];
        if (!cur.includes(name)) { cur.push(name); attrs.class = cur.join(" "); }
      },
      remove(name) {
        if (!attrs.class) return;
        attrs.class = attrs.class.split(" ").filter((c) => c !== name).join(" ");
      },
    };
  }
  get tagName() { return this.tag.toUpperCase(); }
  set className(v) { if (v) this.attrs.class = v; }
  set textContent(v) { this.kids = [{ text: String(v) }]; }
  set href(v) { this.attrs.href = v; }
  set target(v) { this.attrs.target = v; }
  set rel(v) { this.attrs.rel = v; }
  set title(v) { this.attrs.title = v; }
  setAttribute(name, v) { this.attrs[name] = v; }
  // Клик по кнопке копирования тесты не бьют, тело обработчика не звучит:
  // достаточно, что addEventListener есть и не роняет сборку.
  addEventListener() {}
  append(...nodes) { for (const n of nodes) this.kids.push(n); }
}
const document = {
  createElement: (tag) => new N(tag),
  createTextNode: (text) => ({ text: String(text) }),
  // icon() ищет шаблон значков в разметке страницы, которой у игрушечного
  // DOM нет: без узла функция сама уходит на запасной вариант el("i").
  getElementById: () => undefined,
};
function html(n) {
  if (n.text !== undefined) return esc(n.text);
  const at = Object.entries(n.attrs).map(([k, v]) => " " + k + '="' + esc(v) + '"').join("");
  return "<" + n.tag + at + ">" + n.kids.map(html).join("") + "</" + n.tag + ">";
}
`
	src := dom + "\n" + mdSource(t, readFile(t, filepath.Join("static", "app.js"))) + "\n" +
		"console.log(JSON.stringify(" + string(cases) + ".map((s) => html(mdRender(s, " + strconv.Quote(where) + ")))));\n"
	path := filepath.Join(t.TempDir(), "md.mjs")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("рендер не отработал под node: %v\n%s", err, out)
	}
	var got []string
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(out))), &got); err != nil {
		t.Fatalf("разбор ответа рендера: %v\n%s", err, out)
	}
	return got
}

// mdCodeWrap собирает разметку команды или промта в обратных кавычках вместе
// с кнопкой копирования: фрагмент из нескольких слов (пробел внутри) или со
// знаком «!» впереди человек уносит в буфер целиком, разводит их
// inlineCodeTaken (DK-1120, круг «взятие инлайна»).
func mdCodeWrap(code string) string {
	return `<span class="mdicode"><code>` + code +
		`</code><button class="foldcp" title="Копировать" aria-label="Копировать"><i></i></button></span>`
}

// mdCodeTap собирает разметку короткого упоминания (путь, флаг, одно слово):
// кнопки у него нет, копирование идёт кликом по самому фрагменту.
func mdCodeTap(code string) string {
	return `<span class="mdicode tap" title="Копировать"><code>` + code + `</code></span>`
}

// Разметка из реплики остаётся буквами: тег script, картинка с onerror и
// закрывающий тег внутри кода уезжают в текст, а не в DOM. Проверка идёт
// рендером, а не чтением исходника: экранирование обещано пользователю.
func TestMarkdownEscapesInjection(t *testing.T) {
	got := mdHTML(t, []string{
		"<script>alert(1)</script> и **жирный**",
		"<img src=x onerror=alert(1)>",
		"`</code><script>alert(2)</script>`",
	})
	for i, out := range got {
		if strings.Contains(out, "<script") || strings.Contains(out, "<img") {
			t.Errorf("случай %d: разметка реплики попала в DOM: %s", i, out)
		}
	}
	if !strings.Contains(got[0], "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("тег не показан словами: %s", got[0])
	}
	if !strings.Contains(got[0], "<b>жирный</b>") {
		t.Errorf("жирный не отрендерился: %s", got[0])
	}
	if !strings.Contains(got[1], "&lt;img src=x onerror=alert(1)&gt;") {
		t.Errorf("картинка с onerror не показана словами: %s", got[1])
	}
	if !strings.Contains(got[2], mdCodeTap("&lt;/code&gt;&lt;script&gt;alert(2)&lt;/script&gt;")) {
		t.Errorf("строчный код не закрылся экранированием: %s", got[2])
	}
}

// Ссылки кликабельны, но только http и https: javascript: в реплике остаётся
// текстом, а чужая вкладка открывается без доступа к нашей.
func TestMarkdownLinksSafe(t *testing.T) {
	got := mdHTML(t, []string{
		"[док](https://example.com/a?b=1)",
		"смотри https://example.com/b тут",
		"[клик](javascript:alert(1))",
	})
	want := `<a href="https://example.com/a?b=1" target="_blank" rel="noopener noreferrer">док</a>`
	if !strings.Contains(got[0], want) {
		t.Errorf("ссылка не кликабельна: %s", got[0])
	}
	if !strings.Contains(got[1], `<a href="https://example.com/b"`) {
		t.Errorf("голый адрес не стал ссылкой: %s", got[1])
	}
	if strings.Contains(got[2], "<a ") || strings.Contains(got[2], "javascript:") {
		t.Errorf("javascript: в реплике стал ссылкой: %s", got[2])
	}
	if !strings.Contains(got[2], "клик") {
		t.Errorf("текст отвергнутой ссылки пропал: %s", got[2])
	}
}

// Удаление распознавания материала, проверок проекта и частей маршрута,
// разрешение хвоста, запроса или отрицательного индекса, удаление target или
// rel, отказ от ссылок на документы или https ломают этот тест.
func TestMarkdownMaterialLinks(t *testing.T) {
	path := "/api/projects/it-road-course/sessions/as112233aa-e542-4b53-9223-18cf47975637/material/29/0"
	got := mdHTMLAt(t, []string{
		"[макет](" + path + ")",
		"[чужой](/api/projects/other/sessions/abc/material/29/0)",
		"[api](/api/projects/it-road-course/sessions/abc/messages/29/0)",
		"[хост](//example.com/api/projects/it-road-course/sessions/abc/material/29/0)",
		"[хвост](" + path + "/extra)",
		"[запрос](" + path + "?x=1)",
		"[индекс](/api/projects/it-road-course/sessions/abc/material/-1/0)",
		"[док](docs/lld/01.md)",
		"[сайт](https://example.com)",
	}, "it-road-course")
	want := `<a href="` + path + `" target="_blank" rel="noopener noreferrer">макет</a>`
	if !strings.Contains(got[0], want) {
		t.Errorf("материал не стал ссылкой: %s", got[0])
	}
	for i := 1; i <= 6; i++ {
		if strings.Contains(got[i], "<a ") {
			t.Errorf("случай %d стал ссылкой: %s", i, got[i])
		}
	}
	if !strings.Contains(got[7], `href="#it-road-course/doc/lld/01.md"`) {
		t.Errorf("ссылка на документ пропала: %s", got[7])
	}
	if !strings.Contains(got[8], `href="https://example.com"`) {
		t.Errorf("ссылка на сайт пропала: %s", got[8])
	}
}

// Заголовки, списки, код-блок и строчный код рендерятся своим разбором:
// внешней библиотеки в статике нет, а разметка реплик всё же читается.
func TestMarkdownBlocks(t *testing.T) {
	got := mdHTML(t, []string{
		"# Виток 12\n\nтекст с `кодом` и `git log -1`\n\n- раз\n- два\n\n```\nls -la <тут>\n```\n\n1. первый\n2. второй",
	})
	for _, want := range []string{
		`<div class="mdh mdh1">Виток 12</div>`,
		mdCodeTap("кодом"),
		mdCodeWrap("git log -1"),
		"<ul><li>раз</li><li>два</li></ul>",
		"<pre>ls -la &lt;тут&gt;</pre>",
		"<ol><li>первый</li><li>второй</li></ol>",
	} {
		if !strings.Contains(got[0], want) {
			t.Errorf("в рендере нет %q: %s", want, got[0])
		}
	}
}

// mdCallRe находит голые вызовы функций (не через точку): m[1] это имя.
// Обращение через точку (into.append(...), MD_MENTION.exec(...)) сторож не
// трогает, оно идёт на игрушечный DOM или на встроенный метод строки.
var mdCallRe = regexp.MustCompile(`(?:^|[^\w$.])([A-Za-z_$][\w$]*)\s*\(`)

// mdLocalDeclRe находит имена, объявленные внутри самих функций (скажем,
// cells в mdRender): такое имя не часть вырезки, оно живёт и вызывается в
// своём же теле, и разрывом не считается.
var mdLocalDeclRe = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=`)

// mdNestedFuncDeclRe находит имя вложенной именованной function-декларации:
// mdCallRe без разбора синтаксиса принимает «function helper(» за вызов
// helper, а это объявление (замечание ревью DK-1132). Имя уходит в тот же
// разряд, что и local const/let/var, а не в перечень пропущенных вызовов.
var mdNestedFuncDeclRe = regexp.MustCompile(`\bfunction\s+([A-Za-z_$][\w$]*)\s*\(`)

// mdCallKeywords это языковые слова, которые перед скобкой выглядят как имя
// вызова (if (, for (, return (...)), но вызовом не являются.
var mdCallKeywords = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "catch": true,
	"function": true, "return": true, "typeof": true, "new": true, "do": true,
}

// mdCallBuiltins это языковые и рантайм-встроенные, которые вырезка не
// собирает и не обязана: они есть и в браузере, и под node.
var mdCallBuiltins = map[string]bool{
	"String": true, "Number": true, "Boolean": true, "RegExp": true,
	"Array": true, "Object": true, "setTimeout": true, "encodeURIComponent": true,
}

// stripEventHandlerBodies вырезает тело обработчика из
// addEventListener(тип, (ev) => { ... }): клик по кнопке копирования или по
// ссылке упоминания тесты не бьют, обработчик не звучит, а имена внутри него
// (window.navigator, goFromChat) даны настоящему браузеру, не игрушечному
// DOM. Разрыв в этих именах юнит не увидит, пока кто-то не позовёт их же за
// пределами обработчика.
func stripEventHandlerBodies(body string) string {
	const marker = "addEventListener("
	var out strings.Builder
	i := 0
	for {
		idx := strings.Index(body[i:], marker)
		if idx < 0 {
			out.WriteString(body[i:])
			break
		}
		idx += i
		end := idx + len(marker)
		out.WriteString(body[i:end])
		brace := strings.IndexByte(body[end:], '{')
		if brace < 0 {
			i = end
			continue
		}
		brace += end
		depth := 0
		j := brace
		for ; j < len(body); j++ {
			switch body[j] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					j++
				}
			}
			if depth == 0 && body[j-1] == '}' {
				break
			}
		}
		i = j
	}
	return out.String()
}

// mdCollectKnown дописывает в known имена, объявленные внутри самого body:
// локальные const/let/var и вложенные именованные function-декларации. Оба
// вида это объявление, а не вызов чего-то внешнего, и в перечень пропущенных
// имён попадать не должны.
func mdCollectKnown(body string, known map[string]bool) {
	for _, m := range mdLocalDeclRe.FindAllStringSubmatch(body, -1) {
		known[m[1]] = true
	}
	for _, m := range mdNestedFuncDeclRe.FindAllStringSubmatch(body, -1) {
		known[m[1]] = true
	}
}

// mdMissingCalls находит в body голые вызовы имён, которых нет ни в known,
// ни среди языковых слов, ни среди встроенных.
func mdMissingCalls(body string, known map[string]bool) []string {
	var missing []string
	for _, m := range mdCallRe.FindAllStringSubmatch(body, -1) {
		name := m[1]
		if known[name] || mdCallKeywords[name] || mdCallBuiltins[name] {
			continue
		}
		missing = append(missing, name)
	}
	return missing
}

// TestMdSourceCutsEveryCalledName сторожит сам разрыв вырезки, а не один его
// случай: если функция из mdSourceFuncs зовёт голым именем что-то, чего нет
// ни среди вырезанных функций, ни во встроенных, сборка модуля неполна и
// однажды упадёт под node на ReferenceError, как упала в DK-1132 (статика
// добавила inlineCodeSpan и mdCodeBlock, вырезка о них не узнала). Тест
// статический, node не нужен, и говорит явно, какого имени не хватает.
func TestMdSourceCutsEveryCalledName(t *testing.T) {
	text := readFile(t, filepath.Join("static", "app.js"))
	known := map[string]bool{}
	for _, head := range mdSourceFuncs {
		known[strings.TrimSuffix(strings.TrimPrefix(head, "function "), "(")] = true
	}
	var bodies []string
	for _, head := range mdSourceFuncs {
		body := stripEventHandlerBodies(funcBody(t, text, head))
		bodies = append(bodies, body)
		mdCollectKnown(body, known)
	}
	seen := map[string]bool{}
	var missing []string
	for _, body := range bodies {
		for _, name := range mdMissingCalls(body, known) {
			if seen[name] {
				continue
			}
			seen[name] = true
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Errorf("рендер зовёт %s, а mdSource этого не вырезает из static/app.js: сборка неполна, под node будет ReferenceError", strings.Join(missing, ", "))
	}
}

// Вложенная именованная function-декларация это объявление, не вызов, и
// сторож не должен путать одно с другим (замечание ревью DK-1132): regexp
// mdCallRe без разбора синтаксиса иначе принял бы «function helper(» за
// вызов helper. Настоящий пропущенный вызов внутри той же вложенной функции
// сторож обязан находить по-прежнему.
func TestMdCallRegexSeesDeclarationsNotCalls(t *testing.T) {
	body := `function outer(x) {
  function helper(y) { return y + reallyMissing(1); }
  return helper(x);
}`
	known := map[string]bool{"outer": true}
	mdCollectKnown(body, known)
	missing := mdMissingCalls(body, known)
	if len(missing) != 1 || missing[0] != "reallyMissing" {
		t.Errorf("сторож должен был найти только reallyMissing, а нашёл %v", missing)
	}
}

// Панель разговора закрывается крестиком в своей шапке, а лента чата прижата к
// полю ввода: свежие реплики стоят внизу, у самого поля, а пустота короткой
// переписки остаётся сверху (макет «04 Переписка»). Плашка про судьбу реплики с
// панели ушла вместе с отложенной доставкой: реплика едет прямо в сессию, и
// объяснять человеку её дорогу на каждом экране незачем.
func TestStaticChatNoteAndAnchor(t *testing.T) {
	app := readFile(t, filepath.Join("static", "app.js"))
	head := funcBody(t, app, "function chatHead(")
	for _, want := range []string{`el("button", "nx")`, `icon("close")`, "closeChat()", "Закрыть панель"} {
		if !strings.Contains(head, want) {
			t.Errorf("в шапке разговора нет %q: закрыть панель нечем", want)
		}
	}
	body := funcBody(t, app, "function chatPanel(")
	// Стоп переехал на экран задачи (DK-435): в панели остался разговор, а
	// последствия остановки живут подсказкой у той кнопки, которая снимает
	// сессию.
	if strings.Contains(body, "Остановить агента") {
		t.Error("кнопка стопа осталась в панели разговора: её место на экране задачи")
	}
	if !strings.Contains(funcBody(t, app, "function taskActions("), "STOP_TIP") {
		t.Error("у кнопки остановки на экране задачи нет подсказки о последствиях")
	}
	css := readFile(t, filepath.Join("static", "style.css"))
	for _, want := range []string{".chatfeed .mlist{margin-top:auto}", ".chead .nx{"} {
		if !strings.Contains(css, want) {
			t.Errorf("в static/style.css нет %q: лента чата не прижата к полю ввода", want)
		}
	}
}
