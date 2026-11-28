package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const materialChatSID = "as112233aa-e542-4b53-9223-18cf47975637"
const materialChatRoute = "/api/projects/demo/sessions/" + materialChatSID
const materialPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jK1cAAAAASUVORK5CYII="
const materialHTML = `<form method="post" action="/__material/submit">
  <button>Макет готов</button>
</form>
<script>
  const form = document.querySelector("form");
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    form.querySelector("button").textContent = "Макет работает";
  });
</script>`

func testMaterial(t *testing.T, root, name, content string) string {
	t.Helper()
	putDoc(t, root, name, content)
	return filepath.Join(root, name)
}

func testCodexChat(t *testing.T, e *testEnv, task string) {
	t.Helper()
	st := chatStore{Project: "demo", Protocol: "codex", Task: task, Born: e.s.now().Unix()}
	if err := e.s.chatStoreWrite(materialChatSID, st); err != nil {
		t.Fatal(err)
	}
}

func materialReference(path, title string) string {
	raw, _ := json.Marshal(map[string]string{"path": path, "mode": "wide", "title": title})
	return "\ue200visualize\ue202" + string(raw) + "\ue201"
}

func TestAppChatMaterialAccess(t *testing.T) {
	e := newTestEnv(t)
	testCodexChat(t, e, "XR-002")
	browser := e.loggedClient(t)
	other := filepath.Join(filepath.Dir(e.proj), "other")
	mkProject(t, other)
	png, err := base64.StdEncoding.DecodeString(materialPNG)
	if err != nil {
		t.Fatal(err)
	}
	imagePath := testMaterial(t, e.proj, ".devkit/shot.png", string(png))
	previewPath := testMaterial(t, e.proj, "work/preview.html", materialHTML)
	runGitAt(t, e.proj, "init", "-q")
	runGitAt(t, e.proj, "add", "docs/TASKS.md")
	runGitAt(t, e.proj, "commit", "-q", "-m", "стенд")
	worktree := filepath.Join(filepath.Dir(e.proj), "demo-xr-002")
	runGitAt(t, e.proj, "worktree", "add", "-q", "-b", "material", worktree)
	treePreview := testMaterial(t, worktree, ".devkit/preview.html", materialHTML)
	outside := testMaterial(t, other, ".devkit/private-preview.html", materialHTML)
	repoPrivate := testMaterial(t, e.proj, "local-docs/preview.html", materialHTML)
	badImage := testMaterial(t, e.proj, ".devkit/html.png", materialHTML)
	hugePreview := testMaterial(t, e.proj, ".devkit/huge.html", strings.Repeat("x", (1<<20)+1))
	link := filepath.Join(e.proj, ".devkit", "escape.html")
	alias := filepath.Join(worktree, "work")
	config := testMaterial(t, e.proj, ".devkit/dashboard.local", "private configuration")
	configLink := filepath.Join(e.proj, ".devkit", "configuration.html")
	if err := os.Symlink(filepath.Base(config), configLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repoPrivate, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), alias); err != nil {
		t.Fatal(err)
	}
	for _, item := range []reply{
		{Role: "user", Text: materialReference(previewPath, "Образец пользователя")},
		{Role: "assistant", Text: "[Обновлённый скриншот](" + imagePath + ").\n" + materialReference(previewPath, "Макет")},
		{Role: "assistant", Text: strings.Join([]string{
			materialReference(treePreview, "Превью из дерева задачи"),
			materialReference(outside, "Чужой проект"),
			materialReference(repoPrivate, "Закрытый каталог"),
			materialReference(link, "Ссылка наружу"),
			materialReference(filepath.Join(alias, filepath.Base(outside)), "Симлинк вместо каталога"),
			materialReference(badImage, "HTML под видом снимка"),
			materialReference(hugePreview, "Слишком большой файл"),
			materialReference(filepath.Join(e.proj, ".devkit/absent.html"), "Отсутствующий файл"),
			materialReference(configLink, "Конфигурация через ссылку"),
		}, "\n")},
		{Role: "assistant", Text: "\x60\x60\x60\n" + materialReference(previewPath, "Пример в коде") + "\n\x60\x60\x60"},
	} {
		if err := e.s.appFeedAppend(materialChatSID, []reply{item}); err != nil {
			t.Fatal(err)
		}
	}

	// Демон восстанавливает смещения строк из истории после своего перезапуска.
	e.s.appMu.Lock()
	delete(e.s.appFeedIndexes, materialChatSID)
	e.s.appMu.Unlock()
	check := func(client *http.Client, method, route string, status int, value string) *http.Response {
		t.Helper()
		response := doReq(t, client, method, e.srv.URL+route, "")
		raw := body(t, response)
		if response.StatusCode != status || raw != value {
			t.Fatalf("%s %s: %d %q, ожидали %d %q", method, route, response.StatusCode, raw, status, value)
		}
		return response
	}

	result := check(browser, "GET", materialChatRoute+"/material/1/0", 200, string(png))
	if result.Header.Get("Content-Type") != "image/png" || result.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("заголовки снимка: %v", result.Header)
	}
	for _, route := range []string{"/material/1/1", "/material/2/0"} {
		result := check(browser, "GET", materialChatRoute+route, 200, materialHTML)
		csp := result.Header.Get("Content-Security-Policy")
		if result.Header.Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(csp, "sandbox allow-scripts allow-forms;") ||
			!strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "allow-same-origin") {
			t.Fatalf("заголовки превью: %v", result.Header)
		}
	}
	check(browser, "HEAD", materialChatRoute+"/material/1/1", 200, "")
	check(plainClient(), "HEAD", materialChatRoute+"/material/1/1", 401, "")
	check(browser, "HEAD", strings.Replace(materialChatRoute, "/demo/", "/other/", 1)+"/material/1/1", 404, "")
	for _, route := range []string{
		"/material/0/0", "/material/1/2", "/material/2/1", "/material/2/2", "/material/2/3", "/material/2/4",
		"/material/2/5", "/material/2/6", "/material/2/7", "/material/2/8", "/material/3/0", "/material/99/0",
	} {
		check(browser, "HEAD", materialChatRoute+route, 404, "")
	}

	// Имя и регистрация остаются, но соседний каталог теперь другое репо.
	if err := os.Remove(filepath.Join(worktree, ".git")); err != nil {
		t.Fatal(err)
	}
	runGitAt(t, worktree, "init", "-q")
	check(browser, "HEAD", materialChatRoute+"/material/2/0", 404, "")
}

func TestAppChatMaterialBurst(t *testing.T) {
	e := newTestEnv(t)
	testCodexChat(t, e, "")
	client := e.loggedClient(t)
	preview := testMaterial(t, e.proj, "work/burst.html", materialHTML)
	if err := e.s.appFeedAppend(materialChatSID, []reply{{Role: "user", Text: "Подготовь макет"}}); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, "GET", e.srv.URL+materialChatRoute+"?stream=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("живая лента: %d", resp.StatusCode)
	}

	// Один append после открытия SSE даёт хвост длиннее окна потока.
	// Физические строки tool проходят через нумерацию, а в ленту не уходят.
	const toolLine = "{\"role\":\"tool\",\"tool\":\"userMessage\"}\n"
	answer, err := json.Marshal(reply{Role: "assistant", Text: "Макет в конце серии.\n" + materialReference(preview, "Макет")})
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(e.s.appFeedFile(materialChatSID), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(strings.Repeat(toolLine, tailMax) + string(answer) + "\n")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}

	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		raw, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var item reply
		if json.Unmarshal([]byte(raw), &item) != nil || item.Role != "assistant" {
			continue
		}
		if item.Seq != tailMax+1 || item.Key != fmt.Sprintf("app:%d", tailMax+1) {
			t.Fatalf("номер записи SSE %d (%s), ожидали %d", item.Seq, item.Key, tailMax+1)
		}
		route := fmt.Sprintf("%s/material/%d/0", materialChatRoute, item.Seq)
		opened := doReq(t, client, "GET", e.srv.URL+route, "")
		if raw := body(t, opened); opened.StatusCode != http.StatusOK || raw != materialHTML {
			t.Fatalf("открытие материала по номеру из SSE: %d %q", opened.StatusCode, raw)
		}
		return
	}
	t.Fatalf("ответ с материалом не доехал до SSE: %v", scanner.Err())
}

func TestAppChatMaterialsBrowser(t *testing.T) {
	chrome := findChrome()
	installed := os.Getenv("DEVKIT_DASHBOARD_BIN") != ""
	if chrome == "" {
		if installed {
			t.Fatal("браузер стенда не найден; задать DASHBOARD_CHROME")
		}
		t.Skip("браузер стенда не найден; задать DASHBOARD_CHROME")
	}
	node, err := exec.LookPath("node")
	if err != nil || !needPlaywright(t, node) {
		if installed {
			t.Fatal("браузерный стенд требует Node и Playwright")
		}
		t.Skip("браузерный стенд требует Node и Playwright")
	}
	var e *testEnv
	var dashboard http.Handler
	if installed {
		e, _ = appArtifactEnv(t, "")
		base, err := url.Parse(e.srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		dashboard = httputil.NewSingleHostReverseProxy(base)
	} else {
		e = newTestEnv(t)
		dashboard = e.s.handler()
	}
	testCodexChat(t, e, "")
	png, err := base64.StdEncoding.DecodeString(materialPNG)
	if err != nil {
		t.Fatal(err)
	}
	image := testMaterial(t, e.proj, ".devkit/mockup-floating-chat.png", string(png))
	preview := testMaterial(t, e.proj, ".devkit/floating-chat-preview.html", materialHTML)
	missing := filepath.Join(e.proj, ".devkit", "missing.html")
	if err := e.s.appFeedAppend(materialChatSID, []reply{{Role: "user", Text: "Подготовь макет"}}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", dashboard)
	mux.HandleFunc("POST /__material", func(w http.ResponseWriter, _ *http.Request) {
		text := fmt.Sprintf("Слова до вложения. [Обновлённый скриншот](%s).\n\n%s\n\nСлова после вложения.",
			image, materialReference(preview, "Плавающий чат с иконкой возврата"))
		for i, text := range []string{text, materialReference(missing, "Удалённый макет")} {
			payload, _ := json.Marshal(map[string]any{
				"threadId": "material-thread",
				"turnId":   "material-turn",
				"item":     map[string]any{"type": "agentMessage", "id": fmt.Sprintf("answer-%d", i), "text": text},
			})
			e.s.appNote(materialChatSID, "item/completed", payload)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	stand := httptest.NewServer(mux)
	t.Cleanup(stand.Close)
	ctx, stop := context.WithTimeout(context.Background(), 40*time.Second)
	defer stop()
	out, err := exec.CommandContext(ctx, node, "testdata/chat_materials_browser.mjs", stand.URL, chrome, materialChatSID, e.cfg.Token).CombinedOutput()
	if err != nil {
		t.Fatalf("материалы в ленте: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}
