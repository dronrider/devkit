package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Ключ выбора модели двухчастный «модель+подписка» (DK-1281): имя повторяется
// у двух подписок, и разговор поднимается квотой выбранной строки. Стенды тут
// говорят ручками и сырыми файлами памяти записи, без новых полей и сигнатур:
// такой тест собирается и на старом коде, и краснота его доказуема regcheck.

// pairLayout это раскладка с честным повтором имени: «sonnet» домашняя ступень
// у двух подписок сразу, и владельца по одному имени не найти. «третьяtest»
// стоит второй нарочно: порядок харнесов зовёт владельцем первую, и без пары
// разговор поднимался бы чужой квотой.
const pairLayout = `{
  "default": "перваяtest",
  "source": "фикстура",
  "harnesses": [
    {"name": "перваяtest", "enabled": true, "default": true, "bin": "клиент-1",
     "models": [{"tier": "base", "model": "sonnet"}, {"tier": "pro", "model": "opus"}]},
    {"name": "третьяtest", "enabled": true, "default": false, "bin": "клиент-3",
     "models": [{"tier": "base", "model": "sonnet"}]}
  ]
}`

// pairEnv поднимает окружение с повтором имени и журналом tmux: по журналу
// видно, чьей обвязкой поднялся разговор, а ls без сервера делает всякую
// записанную сессию кончившейся, чтобы реплика шла резюмом.
func pairEnv(t *testing.T) (*testEnv, *http.Client, string) {
	t.Helper()
	e, c := chatEnv(t)
	// PATH замкнут на стенде: подъём чата не должен требовать claude в PATH
	// машины, клиент берётся раскладкой подписки (DK-1271). Стенд держит только
	// свои фикстуры и штатный /bin, поэтому проверка клиента на голом claude
	// здесь краснеет, а проверка bin харнеса зеленеет.
	t.Setenv("PATH", e.bin+string(os.PathListSeparator)+"/bin")
	tmuxLog := filepath.Join(e.home, "tmux.log")
	writeScript(t, e.bin, "tmux", `echo "$@" >> "`+tmuxLog+`"
case "$1" in
ls) `+tmuxNoServer+`;;
esac
exit 0`)
	writeAgentctlFake(t, e.bin, pairLayout)
	writeClientFakes(t, e.bin, "клиент-1", "клиент-3")
	return e, c, tmuxLog
}

func TestChatBlankListKeepsNamedHarness(t *testing.T) {
	e, c, _ := pairEnv(t)
	id := blankMake(t, e, c, `{"model":"sonnet","harness":"третьяtest"}`)
	for _, query := range []string{"", "?all=1"} {
		row := blankRow(blankList(t, e, c, query), id)
		if row == nil || row.Model != "sonnet" || row.PickHarness != "третьяtest" {
			t.Errorf("список чатов (%q) не вернул пару модели и подписки: %+v", query, row)
		}
	}
}

// Первая реплика поднимает разговор квотой выбранной строки повтора: обёртка
// agentctl exec называет подписку, чьими парами окружения платится клиент.
// Выбор без подписки идёт подпиской по умолчанию, и она заворачивается в ту же
// обвязку agentctl exec (DK-1271): путь не зависит от окружения serve.
func TestChatRaiseOnNamedHarness(t *testing.T) {
	e, c, tmuxLog := pairEnv(t)
	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/chats",
		`{"text": "привет", "model": "sonnet", "harness": "третьяtest"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("подъём на названной подписке: %d %s", resp.StatusCode, body(t, resp))
	}
	log := readFile(t, tmuxLog)
	if !strings.Contains(log, "exec --harness 'третьяtest'") {
		t.Fatalf("разговор поднялся не названной квотой: %s", log)
	}
	if !strings.Contains(log, "--model 'sonnet'") {
		t.Fatalf("подъём не назвал выбранную модель: %s", log)
	}

	was := len(log)
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/chats",
		`{"text": "ещё раз", "model": "sonnet"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("подъём без подписки: %d %s", resp.StatusCode, body(t, resp))
	}
	tail := readFile(t, tmuxLog)[was:]
	if !strings.Contains(tail, "exec --harness 'перваяtest'") {
		t.Fatalf("домашняя подписка поднялась мимо обвязки: %s", tail)
	}
	if !strings.Contains(tail, "--model 'sonnet'") {
		t.Fatalf("подъём без подписки не назвал модель: %s", tail)
	}
}

// Продолжение кончившегося разговора берёт квоту из памяти записи: резюм
// зовёт обёртку сохранённой подписки, а не первой, у которой имя домашнее.
// Память пишется сырым файлом, каким её пишет сам сервер, чтобы стенд собрался
// и на коде без поля подписки.
func TestChatResumeRaisesSavedPair(t *testing.T) {
	e, c, tmuxLog := pairEnv(t)
	sid := "cccc1281-1111-4111-8111-111111111111"
	name := "chat-1281-1"
	writeSession(t, e.home, e.proj, "", sid, plainTalk, time.Now().Add(-time.Minute))
	writeBinds(t, e.home, "2026-10-05T00:35:12 сессия "+sid+" задача XR-4 проект demo дерево "+e.proj+
		" транскрипт "+standTranscript(e.home, sid)+" источник заказ повод startup tmux "+name+"\n")
	if err := os.MkdirAll(chatStoreDir(e.home), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chatStoreDir(e.home), sid+".json"),
		[]byte(`{"model": "sonnet", "harness": "третьяtest"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/say",
		`{"text": "продолжай"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("реплика в кончившийся разговор: %d %s", resp.StatusCode, body(t, resp))
	}
	log := readFile(t, tmuxLog)
	if !strings.Contains(log, "exec --harness 'третьяtest'") {
		t.Fatalf("резюм поднялся не квотой сохранённого выбора: %s", log)
	}
}

// Смена модели пишет в память записи пару целиком: разделитель ленты называет
// квоту, ведь смена бывает сменой квоты при том же имени, а повтор той же пары
// второго разделителя не заводит.
func TestChatModelKeepsPair(t *testing.T) {
	e, c, _ := pairEnv(t)
	sid := "aaaa-1111"
	writeSession(t, e.home, e.proj, "", sid, plainTalk, time.Now())
	at := e.srv.URL + "/api/projects/demo/chats/" + sid + "/model"
	resp := doReq(t, c, "POST", at, `{"model":"sonnet","harness":"третьяtest"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("смена модели с подпиской: %d %s", resp.StatusCode, body(t, resp))
	}
	var marks []string
	for _, it := range saidFeed(t, c, e, sid) {
		if it.Role == roleMark {
			marks = append(marks, it.Text)
		}
	}
	if len(marks) != 1 || marks[0] != "модель изменена: opus -> sonnet (третьяtest)" {
		t.Fatalf("разделитель не назвал квоту выбранной строки: %q", marks)
	}
	raw, err := os.ReadFile(filepath.Join(chatStoreDir(e.home), sid+".json"))
	if err != nil {
		t.Fatal(err)
	}
	// Числа и логические поля записи мешают строгому разбору, а стенду нужны
	// только строки выбора.
	var kept map[string]any
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	if kept["model"] != "sonnet" || kept["harness"] != "третьяtest" {
		t.Fatalf("память записи не держит пару: %s", raw)
	}

	// Повтор той же пары это не смена: рубеж остаётся один.
	if resp := doReq(t, c, "POST", at, `{"model":"sonnet","harness":"третьяtest"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("повтор выбора: %d", resp.StatusCode)
	}
	again := 0
	for _, it := range saidFeed(t, c, e, sid) {
		if it.Role == roleMark {
			again++
		}
	}
	if again != 1 {
		t.Fatalf("повтор пары завёл второй разделитель: %d", again)
	}
}

// Рассохшийся список моделей честно отказывает: вход сверяет пару с раскладкой
// подписок, и выбор с чужой ступенью не пишется в память молча, а называет
// причину словами.
func TestChatModelRefusesStalePair(t *testing.T) {
	e, c, _ := pairEnv(t)
	sid := "aaaa-1111"
	writeSession(t, e.home, e.proj, "", sid, plainTalk, time.Now())
	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/model",
		`{"model":"opus","harness":"третьяtest"}`)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("чужая ступень подписки: %d %s, жду 409", resp.StatusCode, body(t, resp))
	}
	if !strings.Contains(body(t, resp), "не ступень подписки третьяtest") {
		t.Fatalf("отказ не назвал причину: %s", body(t, resp))
	}
}

// Смена модели не переносит разговор к другому клиенту: отказ приходит словами
// до продолжения, протокол и нить остаются на месте, и лента достижима прежним
// клиентом (DoD 4). Подписку семейства claude это бережёт так же, как чужой
// протокол. Незачатая запись выбирает подписку свободно: клиента у неё ещё нет.
func TestChatModelForeignRefused(t *testing.T) {
	e, c := appEnv(t)
	sid := appStartChat(t, e, c, "первый вопрос")
	appWaitFeed(t, e, sid, "ответ на реплику")

	resp := doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/model",
		`{"model": "модель-pro", "harness": "перваяtest"}`)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("кросс-протокольная смена модели не отказала: %d %s", resp.StatusCode, body(t, resp))
	}
	got := body(t, resp)
	for _, want := range []string{"другому клиенту", "заведите новый разговор"} {
		if !strings.Contains(got, want) {
			t.Fatalf("в отказе нет %q: %s", want, got)
		}
	}
	st := e.s.chatStoreRead(sid)
	if st.Protocol != "codex" || st.Thread != "th-1" || st.Model != "модель-codex" || st.Harness != "codextest" {
		t.Fatalf("отказ тронул запись разговора: %+v", st)
	}
	if e.s.appLive(sid) == nil {
		t.Fatal("отказ снял живой процесс разговора")
	}

	// Разговор семейства claude не переходит на модель чужого клиента тем же
	// отказом: его транскрипт остаётся за своим клиентом.
	e.s.chatStoreWrite("tmux-chat-demo-1", chatStore{Model: "модель-pro", Harness: "перваяtest"})
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/chats/tmux-chat-demo-1/model",
		`{"model": "модель-codex", "harness": "codextest"}`)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body(t, resp), "другому клиенту") {
		t.Fatalf("переход claude-разговора на чужого клиента не отказал: %d %s",
			resp.StatusCode, body(t, resp))
	}
	st = e.s.chatStoreRead("tmux-chat-demo-1")
	if st.Model != "модель-pro" || st.Harness != "перваяtest" {
		t.Fatalf("отказ тронул запись claude-разговора: %+v", st)
	}

	// Незачатая запись меняет подписку свободно: первая реплика зачнёт её
	// выбранным клиентом.
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/chats/blank",
		`{"id": "", "model": "модель-pro", "harness": "перваяtest"}`)
	var blank struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(body(t, resp)), &blank); err != nil || blank.ID == "" {
		t.Fatalf("незачатая запись не завелась: %s", body(t, resp))
	}
	resp = doReq(t, c, "POST", e.srv.URL+"/api/projects/demo/chats/"+blank.ID+"/model",
		`{"model": "модель-codex", "harness": "codextest"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("незачатая запись не сменила подписку: %d %s", resp.StatusCode, body(t, resp))
	}
}
