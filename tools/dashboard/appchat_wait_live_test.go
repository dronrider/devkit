package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/chatwait"
)

// Прогон с установленным Codex и моделью на локальном HTTP-стенде.
func TestAppChatWaitWithRealCodex(t *testing.T) {
	codex, agentctl := os.Getenv("DEVKIT_CODEX_BIN"), os.Getenv("DEVKIT_AGENTCTL_BIN")
	if codex == "" || agentctl == "" {
		t.Skip("назовите DEVKIT_CODEX_BIN и DEVKIT_AGENTCTL_BIN для сквозной проверки")
	}
	if !filepath.IsAbs(codex) || !filepath.IsAbs(agentctl) {
		t.Fatal("пути к Codex и agentctl должны быть абсолютными")
	}
	for _, status := range []string{"needs_user", appChatWaitStatus} {
		t.Run(status, func(t *testing.T) {
			type modelRequest struct {
				body   string
				answer chan appChatFinal
			}
			requests := make(chan modelRequest, 8)
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/responses") {
					http.NotFound(w, r)
					return
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					return
				}
				request := modelRequest{body: string(raw), answer: make(chan appChatFinal, 1)}
				select {
				case requests <- request:
				case <-r.Context().Done():
					return
				}
				select {
				case final := <-request.answer:
					appChatModelFinal(w, final)
				case <-r.Context().Done():
				}
			}))
			t.Cleanup(model.Close)
			e, client, restart := appArtifactRestartable(t, "")
			codexHome := filepath.Join(e.home, "codex-local-model")
			config := fmt.Sprintf("model_provider = \"fixture\"\n[model_providers.fixture]\nname = \"Fixture\"\nbase_url = %q\nwire_api = \"responses\"\n", model.URL+"/v1")
			putDoc(t, codexHome, "config.toml", config)
			envFile := filepath.Join(e.home, "codex-wait-env")
			writeScript(t, e.bin, "клиент-app", "export CODEX_HOME="+shQuote(codexHome)+
				"\nprintf '%s' \"$DEVKIT_APP_CHAT_WAIT\" > "+shQuote(envFile)+"\nexec "+shQuote(codex)+" \"$@\"")
			next := func() modelRequest {
				t.Helper()
				select {
				case request := <-requests:
					return request
				case <-time.After(8 * time.Second):
					t.Fatalf("Codex не отправил запрос локальной модели: %s", readFile(t, filepath.Join(e.home, "artifact.log")))
					return modelRequest{}
				}
			}
			sid := appStartChat(t, e, client, "Дождись результата REAL_WAIT_ORIGINAL")
			first := next()
			if !strings.Contains(first.body, "REAL_WAIT_ORIGINAL") || !strings.Contains(first.body, `"type":"json_schema"`) ||
				!strings.Contains(first.body, `"enum":["done","needs_user","waiting_for_operation"]`) {
				t.Fatal("Codex не передал схему финала локальной модели")
			}
			for _, instruction := range []string{"done только после выполнения поручения и проверки результата", "что остановило работу и какое конкретное действие или ответ нужны"} {
				if !strings.Contains(first.body, instruction) {
					t.Fatalf("Codex не передал условие завершения: %q", instruction)
				}
			}
			appWaitBusy(t, e, client, sid, true)
			thread := e.s.chatStoreRead(sid).Thread
			localValue := readFile(t, envFile)
			arm := exec.Command(agentctl, "chat-wait", "arm", "1m")
			arm.Dir = e.proj
			arm.Env = standSpawnEnv("HOME="+e.home, "CODEX_THREAD_ID="+thread, chatwait.Env+"="+localValue)
			out, err := arm.CombinedOutput()
			if err != nil {
				t.Fatalf("agentctl не записал билет хода реального Codex: %v, %s", err, out)
			}
			ticket := strings.TrimSpace(string(out))
			const answer = "Итог настоящего клиента Codex"
			first.answer <- appChatFinal{Status: status, Text: answer}
			appWaitFeed(t, e, sid, answer)
			appWaitBusy(t, e, client, sid, false)
			visible := false
			for _, item := range e.s.appFeedRead(sid) {
				if item.Role == "assistant" && item.Text == answer && item.App != nil && item.App.Item["text"] == answer {
					visible = true
				}
			}
			if !visible {
				t.Fatal("в ленте отсутствует текст финального ответа Codex")
			}
			restart()
			client = e.loggedClient(t)
			err = chatwait.Signal(chatwait.Root(e.home), ticket)
			want := "Сосед прислал сигнал"
			if status == "needs_user" {
				if !errors.Is(err, chatwait.ErrNoWait) {
					t.Fatalf("Codex ждёт человека, но прежний билет принимает сигнал: %v", err)
				}
				r := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/say", `{"text":"REAL_HUMAN_ANSWER","msg_id":"my-answer"}`)
				if raw := body(t, r); r.StatusCode != http.StatusOK {
					t.Fatalf("ответ человека не принят: %d %s", r.StatusCode, raw)
				}
				want = "REAL_HUMAN_ANSWER"
			} else if err != nil {
				t.Fatal(err)
			}
			second := next()
			if !strings.Contains(second.body, want) || !strings.Contains(second.body, "REAL_WAIT_ORIGINAL") ||
				e.s.chatStoreRead(sid).Thread != thread {
				t.Fatalf("после перезапуска ожидался %q в исходной нити", want)
			}
			const complete = "Продолжение завершено"
			second.answer <- appChatFinal{Status: "done", Text: complete}
			appWaitFeed(t, e, sid, complete)
			appWaitBusy(t, e, client, sid, false)
			select {
			case <-requests:
				t.Fatal("Codex получил лишний ход")
			default:
			}
		})
	}
}

func appChatModelFinal(w http.ResponseWriter, final appChatFinal) {
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(kind string, fields map[string]any) {
		fields["type"] = kind
		data, _ := json.Marshal(fields)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
	}
	text, _ := json.Marshal(final)
	part := map[string]any{"type": "output_text", "text": string(text), "annotations": []any{}}
	id := "resp_" + final.Status
	item := map[string]any{"type": "message", "role": "assistant", "id": "msg_" + final.Status,
		"status": "completed", "phase": "final_answer", "content": []any{part}}
	send("response.created", map[string]any{"response": map[string]any{"id": id, "output": []any{}}})
	send("response.output_item.added", map[string]any{"output_index": 0, "item": item})
	send("response.output_item.done", map[string]any{"output_index": 0, "item": item})
	send("response.completed", map[string]any{"response": map[string]any{"id": id, "output": []any{item}, "usage": map[string]any{
		"input_tokens": 1, "output_tokens": 1, "total_tokens": 2, "input_tokens_details": map[string]any{"cached_tokens": 0},
		"output_tokens_details": map[string]any{"reasoning_tokens": 0},
	}}})
}
