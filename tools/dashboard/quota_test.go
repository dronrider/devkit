package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/quotaconf"
)

// Снимки квоты сняты с живого каталога ~/.devkit/quota: формат «key = value»,
// момент снятия и даты сброса местным временем без секунд.
const (
	quotaFixtureA = "taken = 2026-08-11T13:23\n" +
		"week_all = 12% сброс 2026-08-17T15:00\n" +
		"week_max = 13% сброс 2026-08-17T15:00\n"
	quotaFixtureB = "# снято руками\ntaken = 2026-08-11T13:10\n" +
		"month_tokens = 40% сброс 2026-09-01T00:00\n"
)

// quotaNow это «сейчас» тестов: через семь минут после снимка A.
var quotaNow = time.Date(2026, 8, 11, 13, 30, 0, 0, time.Local)

func writeQuota(t *testing.T, home, harness, body string) {
	t.Helper()
	dir := filepath.Join(home, ".devkit", "quota")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, harness+".local"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func getQuota(t *testing.T, e *testEnv) QuotaView {
	t.Helper()
	c := e.loggedClient(t)
	resp, err := c.Get(e.srv.URL + "/api/quota")
	if err != nil {
		t.Fatal(err)
	}
	var out QuotaView
	if err := json.Unmarshal([]byte(body(t, resp)), &out); err != nil {
		t.Fatalf("ответ квоты не разобрался: %v", err)
	}
	return out
}

// Две подписки разных харнесов читаются одним разбором: имя берётся из имени
// файла, бакеты из его строк, и порядок в ответе устойчивый.
func TestQuotaTwoHarnesses(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }
	writeQuota(t, e.home, "harness-two", quotaFixtureB)
	writeQuota(t, e.home, "harness-one", quotaFixtureA)

	view := getQuota(t, e)
	if view.Note != "" {
		t.Fatalf("снимки есть, а ответ жалуется: %s", view.Note)
	}
	if len(view.Harnesses) != 2 {
		t.Fatalf("жду две подписки, вижу %d: %+v", len(view.Harnesses), view.Harnesses)
	}
	one, two := view.Harnesses[0], view.Harnesses[1]
	if one.Name != "harness-one" || two.Name != "harness-two" {
		t.Fatalf("имена подписок не по каталогу: %s, %s", one.Name, two.Name)
	}
	if one.Stale {
		t.Fatalf("снимок семиминутной давности не протух, а помечен: %+v", one)
	}
	if one.Age != "7м" {
		t.Fatalf("возраст снимка %q, жду 7м", one.Age)
	}
	if one.Taken != "2026-08-11T13:23" {
		t.Fatalf("момент снятия %q", one.Taken)
	}
	if len(one.Buckets) != 2 {
		t.Fatalf("жду два бакета, вижу %+v", one.Buckets)
	}
	if one.Buckets[0].Name != "week_all" || one.Buckets[0].Used != 12 ||
		one.Buckets[0].Reset != "2026-08-17T15:00" {
		t.Fatalf("первый бакет разобран не так: %+v", one.Buckets[0])
	}
	if len(two.Buckets) != 1 || two.Buckets[0].Name != "month_tokens" || two.Buckets[0].Used != 40 {
		t.Fatalf("второй харнес разобран не так: %+v", two.Buckets)
	}
}

// Сторонние файлы съёмщика в том же каталоге подписками не считаются. Файлы
// <харнес>.history.local с историей сэмплов и <харнес>.renew.local с метками
// обновления сессии лежат тем же суффиксом. Строки в них не в формате снимка.
// Без фильтра в панели висели фантомные подписки с неразобранными строками
// (живой случай: «mimo.history», «routerai.history» и «mimo.renew»).
func TestQuotaSkipsSideFiles(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }
	writeQuota(t, e.home, "harness-one", quotaFixtureA)
	writeQuota(t, e.home, "mimo.history",
		"2026-10-07T17:46 12820596104\n2026-10-07T17:56 12835865684\n")
	writeQuota(t, e.home, "routerai.history", "2026-10-07T13:18 824.0867232235037\n")
	writeQuota(t, e.home, "mimo.renew",
		"attempted=2026-10-08T23:12\nrenewed=2026-10-08T23:12\n")

	view := getQuota(t, e)
	if len(view.Harnesses) != 1 {
		var names []string
		for _, h := range view.Harnesses {
			names = append(names, h.Name)
		}
		t.Fatalf("сторонний файл попал в подписки: %v", names)
	}
	if view.Harnesses[0].Name != "harness-one" {
		t.Fatalf("подписка не та: %s", view.Harnesses[0].Name)
	}
}

// Протухший снимок подписан честно: показ остатка не должен выглядеть свежим
// там, где сам выбор моделей снимку уже не верит.
func TestQuotaStale(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow.Add(3 * time.Hour) }
	writeQuota(t, e.home, "harness-one", quotaFixtureA)

	view := getQuota(t, e)
	h := view.Harnesses[0]
	if !h.Stale {
		t.Fatalf("снимок трёхчасовой давности при пороге %s не помечен протухшим: %+v", quotaconf.Default, h)
	}
	if h.Age != "3ч 7м" {
		t.Fatalf("возраст протухшего снимка %q, жду 3ч 7м", h.Age)
	}
	if len(h.Buckets) != 2 {
		t.Fatalf("протухший снимок потерял бакеты: %+v", h.Buckets)
	}
}

// Снимок без момента снятия это неизвестный возраст, а не свежесть.
func TestQuotaNoTaken(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }
	writeQuota(t, e.home, "harness-one", "week_all = 12% сброс 2026-08-17T15:00\n")

	h := getQuota(t, e).Harnesses[0]
	if !h.Stale || !strings.Contains(h.Note, "момента снятия") {
		t.Fatalf("снимок без момента снятия подписан не так: %+v", h)
	}
}

// Каталога нет и каталог без снимков это разные пустоты, и обе говорят
// словами, чего не хватает и чем это чинится.
func TestQuotaEmpties(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }

	view := getQuota(t, e)
	if len(view.Harnesses) != 0 || !strings.Contains(view.Note, "каталога") ||
		!strings.Contains(view.Note, "agentctl quota refresh") {
		t.Fatalf("пустота без каталога названа не так: %+v", view)
	}

	if err := os.MkdirAll(filepath.Join(e.home, ".devkit", "quota"), 0o755); err != nil {
		t.Fatal(err)
	}
	view = getQuota(t, e)
	if len(view.Harnesses) != 0 || !strings.Contains(view.Note, "нет ни одного снимка") {
		t.Fatalf("пустой каталог назван не так: %+v", view)
	}
}

// Битая строка теряет своё, а соседи по снимку остаются: снимок пишут и
// руками, и опечатка в одной строке не должна гасить блок целиком.
func TestQuotaBrokenLines(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }
	writeQuota(t, e.home, "harness-one", "taken = 2026-08-11T13:23\n"+
		"week_all 12%\nweek_max = много% сброс 2026-08-17T15:00\n"+
		"week_opus = 7% сброс 2026-08-17T15:00\n")

	h := getQuota(t, e).Harnesses[0]
	if len(h.Buckets) != 1 || h.Buckets[0].Name != "week_opus" {
		t.Fatalf("целая строка снимка потерялась: %+v", h.Buckets)
	}
	if len(h.Warns) != 2 {
		t.Fatalf("жду два предупреждения на две битые строки, вижу %+v", h.Warns)
	}
}

// Пометка неполноты, которую кладёт agentctl, до экрана остатка не доходит и
// разбор не ломает. Дашборд читает снимок сам (LLD DK-112), и всё, что не
// taken, он держит за бакет: приди пометка ключом, человек увидел бы «бакет
// partial не разобран» вместо цифры. Строка снимка тут дословная, из
// agentctl/quota.go.
func TestQuotaPartialNoteIgnored(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }
	writeQuota(t, e.home, "harness-one", "taken = 2026-08-11T13:23\n"+
		"week_all = 12% сброс 2026-08-17T15:00\n"+
		"# partial week_max: свежей разбивки клиент не получил, на панели она из его кеша\n")

	h := getQuota(t, e).Harnesses[0]
	if len(h.Warns) != 0 {
		t.Fatalf("пометка прочиталась как битая строка: %+v", h.Warns)
	}
	if len(h.Buckets) != 1 || h.Buckets[0].Name != "week_all" {
		t.Fatalf("пометка попала на экран бакетом: %+v", h.Buckets)
	}
	if strings.Contains(h.Note, "partial") {
		t.Fatalf("пометка вылезла подписью подписки: %q", h.Note)
	}
}

// Бакет без даты сброса читается: сброс это подпись, а не условие показа.
func TestQuotaBucketWithoutReset(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }
	writeQuota(t, e.home, "harness-one", "taken = 2026-08-11T13:23\nweek_all = 12%\n")

	h := getQuota(t, e).Harnesses[0]
	if len(h.Buckets) != 1 || h.Buckets[0].Used != 12 || h.Buckets[0].Reset != "" {
		t.Fatalf("бакет без сброса разобран не так: %+v", h.Buckets)
	}
}

// Снимок провайдера с оплатой с пополняемого баланса несёт траты за окно и
// остаток в рублях вместо процентов подписки, а долей бюджета рядом едет
// процент корректору. Строки «N руб» узнаются значением, без имени харнеса:
// формат общий для всех провайдеров такого типа. Проверка идёт по сырому
// ответу ручки, а не по структурам: так тест собирается и на коде до правки
// и ловит именно её (regcheck).
func TestQuotaRubSnapshot(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }
	writeQuota(t, e.home, "harness-one",
		"taken = 2026-08-11T13:23\n"+
			"balance_all = 10%\n"+
			"window5h_rub = 119 руб\n"+
			"balance_rub = 4312 руб\n")

	c := e.loggedClient(t)
	resp, err := c.Get(e.srv.URL + "/api/quota")
	if err != nil {
		t.Fatal(err)
	}
	raw := body(t, resp)
	if strings.Contains(raw, "\"warns\"") {
		t.Fatalf("рублёвые строки поданы предупреждением:\n%s", raw)
	}
	for _, want := range []string{
		`"name":"balance_all","used_pct":10`,
		`"name":"window5h_rub"`,
		`"rub":119`,
		`"is_rub":true`,
		`"name":"balance_rub"`,
		`"rub":4312`,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("в ответе ручки нет %q:\n%s", want, raw)
		}
	}
}

func TestQuotaNeedsLogin(t *testing.T) {
	e := newTestEnv(t)
	resp, err := plainClient().Get(e.srv.URL + "/api/quota")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("квота без входа отдала %d", resp.StatusCode)
	}
}

// Ни одного имени харнеса в коде: список подписок это содержимое каталога, и
// стоит завести новую, она появится на экране без правки дашборда. Имена
// берутся из профилей репозитория, поэтому новый профиль попадает под проверку
// сам; список рядом держит рубеж и там, где профили не под рукой.
//
// Исключение одно: слова протоколов. Это язык профилей, а не находка подписок:
// родное семейство дашборд узнаёт по слову и гасит его в раскладке, чужой
// протокол приезжает словом раскладки agentctl. Экрану (static/) слова по
// прежнему запрещены: там дорога чата выбирается по наличию поля protocol, а не
// по его значению, и литерал означал бы ветвление по чужому имени.
func TestQuotaNoHarnessNamesInCode(t *testing.T) {
	names := map[string]bool{"claude-code": true, "codex": true, "glm-code": true}
	if entries, err := os.ReadDir(filepath.FromSlash("../../kit/harness")); err == nil {
		for _, e := range entries {
			if n := strings.TrimSuffix(e.Name(), ".toml"); !e.IsDir() && n != e.Name() {
				names[n] = true
			}
		}
	}
	protocolWords := map[string]bool{"claude-code": true}
	for _, dir := range []string{".", "static"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			if dir == "." && e.Name() == "README.md" {
				// Инструкция включения называет имя профиля в примере enabled:
				// человек включает профиль по имени, и взять его неоткуда, кроме
				// текста. Источник тот же, откуда сторож собирает список имён
				// (kit/harness), а код и экраны имена по-прежнему не называют.
				continue
			}
			path := filepath.Join(dir, e.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for name := range names {
				if dir == "." && protocolWords[name] {
					continue
				}
				if strings.Contains(string(data), name) {
					t.Errorf("%s называет харнес %q: подписки берутся из каталога снимков", path, name)
				}
			}
		}
	}
}

// Живой случай пользователя: снимок квоты стоял трёхчасовой давности, а в
// журнале каждые десять минут повторялось «claude спрашивает про доверие
// каталогу». Обновление шло из рабочего каталога демона, а под launchd он к
// дереву пользователя отношения не имеет, и клиент упирался в вопрос доверия
// вместо панели остатка.

// quotaCatch подменяет вызов обновления и запоминает каталог, из которого
// звали. Настоящий agentctl тут не поднимается: предмет проверки это каталог.
func quotaCatch(t *testing.T, err error) *string {
	t.Helper()
	dir := new(string)
	was := quotaRefreshRun
	quotaRefreshRun = func(got, _ string, _ quotaRefreshPart) (string, string, error) {
		*dir = got
		return "", "", err
	}
	t.Cleanup(func() { quotaRefreshRun = was })
	return dir
}

func TestQuotaFailKeepsOrdinaryOutcomeAfterFrequentRecovery(t *testing.T) {
	home := t.TempDir()
	swapClientHome(t, home)
	s := newServer(&Config{Home: home}, nil, nil)
	s.now = func() time.Time { return quotaNow }
	s.recordQuotaOutcome(quotaFrequent, "частый съём не завершился", "")
	s.now = func() time.Time { return quotaNow.Add(2 * time.Minute) }
	s.recordQuotaOutcome(quotaOrdinary, "обычный обход не завершился", "")
	s.now = func() time.Time { return quotaNow.Add(4 * time.Minute) }
	if got := s.quotaFail(); got == nil || got.Detail != "частый съём не завершился\nобычный обход не завершился" || got.Age != "2м" {
		t.Fatalf("ждали оба отказа с давностью последнего: %+v", got)
	}
	s.recordQuotaOutcome(quotaFrequent, "", "")
	if got := s.quotaFail(); got == nil || got.Detail != "обычный обход не завершился" || got.Age != "2м" {
		t.Fatalf("ждали прежний отказ обычного обхода с его давностью: %+v", got)
	}
}

// quotaTrustSays подменяет чтение доверия клиента: список машины, на которой
// гоняют тест, к предмету проверки отношения не имеет.
func quotaTrustSays(t *testing.T, dirs ...string) {
	t.Helper()
	was := quotaTrust
	quotaTrust = func(string) map[string]bool {
		out := map[string]bool{}
		for _, d := range dirs {
			out[d] = true
		}
		return out
	}
	t.Cleanup(func() { quotaTrust = was })
}

// Каталог вызова не зависит от того, откуда запущен демон: он один и тот же до
// и после смены рабочего каталога, и рабочим каталогом процесса не является.
// Берётся дерево, доверие которому клиент уже помнит, иначе он спросит про
// доверие вместо панели остатка.
func TestQuotaRefreshDirNotCwd(t *testing.T) {
	e := newTestEnv(t)
	quotaTrustSays(t, e.proj)
	dir := quotaCatch(t, nil)

	e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)
	first := *dir
	if first == "" {
		t.Fatal("обновление зовётся с пустым каталогом: вызов уйдёт в рабочий каталог демона")
	}
	if !filepath.IsAbs(first) {
		t.Fatalf("каталог вызова не абсолютный: %q", first)
	}
	if first != e.proj {
		t.Fatalf("обновление зовётся не из доверенного дерева: %q, доверено %q", first, e.proj)
	}

	t.Chdir(t.TempDir())
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)
	if *dir != first {
		t.Fatalf("каталог вызова уехал вместе с рабочим: было %q, стало %q", first, *dir)
	}
	if *dir == wd {
		t.Fatalf("обновление зовётся из рабочего каталога демона: %q", wd)
	}
}

// Недоверенное дерево не берётся: вызов из него упёрся бы в вопрос про доверие,
// и снимок остался бы вчерашним. Откат тут служебный пустой каталог под домом,
// а не сам дом и не каталог демона: поднятый в доме клиент обходит Рабочий
// стол, Документы и медиатеку, и macOS спрашивает разрешение на каждую папку у
// дашборда (DK-1163).
func TestQuotaRefreshDirSkipsUntrusted(t *testing.T) {
	e := newTestEnv(t)
	quotaTrustSays(t)
	home := e.home
	dir := quotaCatch(t, nil)

	e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)
	if *dir == e.proj {
		t.Fatalf("вызов ушёл в дерево, доверия которому у клиента нет: %q", *dir)
	}
	if err := raiseDirCheck(*dir, home); err != nil {
		t.Fatalf("каталог отката не годится под подъём клиента: %v", err)
	}
	if want := serviceDirOf(home); *dir != want {
		t.Fatalf("откатом взят %q, ждали служебный каталог %q", *dir, want)
	}
	if fi, err := os.Stat(*dir); err != nil || !fi.IsDir() {
		t.Fatalf("служебный каталог не заведён: %v", err)
	}
}

// Доверие читается из конфига клиента, а не угадывается по списку проектов.
func TestClientTrustedReadsConfig(t *testing.T) {
	home := t.TempDir()
	conf := `{"projects":{"/a/trusted":{"hasTrustDialogAccepted":true},` +
		`"/a/asked":{"hasTrustDialogAccepted":false},"/a/plain":{}}}`
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	got := clientTrusted(home)
	if !got["/a/trusted"] {
		t.Fatalf("подтверждённое доверие не прочиталось: %+v", got)
	}
	if got["/a/asked"] || got["/a/plain"] {
		t.Fatalf("недоверенное дерево сошло за доверенное: %+v", got)
	}
	// Ни файла, ни разбора: доверенных каталогов просто нет, и падать тут нечему.
	if len(clientTrusted(t.TempDir())) != 0 {
		t.Fatal("без конфига клиента взялись доверенные каталоги")
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte("не json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(clientTrusted(home)) != 0 {
		t.Fatal("битый конфиг клиента дал доверенные каталоги")
	}
}

// Причина отказа доезжает до плашки квоты: ручка отдаёт её вместе со снимками,
// коротко и с каталогом вызова, чтобы человек не гадал, почему снимок старый.
func TestQuotaFailReachesPlate(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }
	writeQuota(t, e.home, "harness-one", quotaFixtureA)
	quotaTrustSays(t, e.proj)
	quotaCatch(t, fmt.Errorf("ошибка: claude спрашивает про доверие каталогу, панель за этим "+
		"вопросом недоступна: подтвердить доверие руками (claude в этом каталоге) либо "+
		"гонять refresh из каталога, которому клиент уже доверяет"))

	if view := getQuota(t, e); view.Fail != nil {
		t.Fatalf("отказ взялся до единой попытки: %+v", view.Fail)
	}

	e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)
	view := getQuota(t, e)
	if view.Fail == nil {
		t.Fatal("плашка молчит об отказе: человек остаётся со старым снимком без объяснения")
	}
	// На экране несколько слов, причина отдельным полем: абзац того, кто
	// отказал, в строку панели не лезет (замечание пользователя).
	if view.Fail.Reason != quotaFailSaid {
		t.Fatalf("на экран уехала не короткая строка, а %q", view.Fail.Reason)
	}
	if len([]rune(view.Fail.Reason)) > 40 {
		t.Fatalf("строка отказа длиной в %d знаков: %q", len([]rune(view.Fail.Reason)), view.Fail.Reason)
	}
	if !strings.Contains(view.Fail.Detail, "доверие каталогу") {
		t.Fatalf("причина отказа не названа: %q", view.Fail.Detail)
	}
	if strings.Contains(view.Fail.Detail, "подтвердить доверие руками") {
		t.Fatalf("в причину уехал совет с командами: %q", view.Fail.Detail)
	}
	if view.Fail.Dir != e.proj {
		t.Fatalf("отказ не назвал каталог вызова: %q", view.Fail.Dir)
	}
	if view.Fail.Age == "" {
		t.Fatal("отказ без возраста: свежая попытка неотличима от вчерашней")
	}
	// Снимки при этом на месте: отказ обновления не отменяет того, что уже снято.
	if len(view.Harnesses) != 1 {
		t.Fatalf("снимки пропали вместе с отказом: %+v", view.Harnesses)
	}

	// Обновление прошло, отказ снят: старая причина не висит на экране вечно.
	quotaCatch(t, nil)
	e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)
	if view := getQuota(t, e); view.Fail != nil {
		t.Fatalf("отказ остался после удачного обновления: %+v", view.Fail)
	}
}

// Журнал пишется сменой исхода, а не каждым тиком: тик десятиминутный, и одна
// и та же строка про доверие каталогу росла в журнале часами.
func TestQuotaFailLoggedOnce(t *testing.T) {
	e := newTestEnv(t)
	said := []string{}
	e.s.logf = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	quotaTrustSays(t, e.proj)
	quotaCatch(t, fmt.Errorf("ошибка: claude спрашивает про доверие каталогу, панель за этим вопросом недоступна"))

	for i := 0; i < 3; i++ {
		e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)
	}
	if len(said) != 1 {
		t.Fatalf("одна и та же причина написана %d раз: %q", len(said), said)
	}
	if !strings.Contains(said[0], "доверие каталогу") || !strings.Contains(said[0], e.proj) {
		t.Fatalf("в журнале нет ни причины, ни каталога вызова: %q", said[0])
	}

	// Сменившаяся причина это новость, её журнал называет.
	quotaCatch(t, fmt.Errorf("ошибка: claude не залогинен, снимать нечего"))
	e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)
	if len(said) != 2 {
		t.Fatalf("сменившаяся причина не попала в журнал: %q", said)
	}

	// Как и возвращение к работе: молчание тут неотличимо от «всё ещё стоит».
	quotaCatch(t, nil)
	e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)
	e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)
	if len(said) != 3 {
		t.Fatalf("возвращение к работе написано %d строками: %q", len(said)-2, said)
	}
}

// Плашка отличает поломку разметки от неотвечающего клиента: цифры устаревают
// по обеим причинам, а чинятся они по-разному, и человеку видно, какая из них.
func TestQuotaFailPanelVsClient(t *testing.T) {
	panel := quotaFailWords("ошибка: панель /usage не узналась за 25s, разметка могла измениться " +
		"(у бакета week_max в панели нет даты сброса); снимок не тронут, образцы панели лежат в tools/agentctl/testdata")
	client := quotaFailWords("ошибка: claude не отрисовал строку ввода за 20s, снимок не тронут")
	if panel == client {
		t.Fatalf("обе причины в плашке выглядят одинаково: %q", panel)
	}
	if !strings.Contains(panel, "разметка") || !strings.Contains(panel, "week_max") {
		t.Fatalf("в плашке нет ни разметки, ни бакета, на котором споткнулись: %q", panel)
	}
	if !strings.Contains(client, "не отрисовал строку ввода") {
		t.Fatalf("молчание клиента в плашке не названо: %q", client)
	}
}

// Сжатие причины: в плашку идёт первая фраза, а совет с командами остаётся
// журналу. Голое «ошибка» причиной не считается.
func TestQuotaFailWords(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ошибка: claude не залогинен, снимать нечего: пройти вход и повторить",
			"claude не залогинен, снимать нечего"},
		{"agentctl не ответил за 2m0s и снят по сроку", "agentctl не ответил за 2m0s и снят по сроку"},
		{"  ошибка: короткая\nвторая строка  ", "короткая"},
	}
	for _, c := range cases {
		if got := quotaFailWords(c.in); got != c.want {
			t.Fatalf("причина сжалась не так: %q -> %q, ждали %q", c.in, got, c.want)
		}
	}
	long := "ошибка: " + strings.Repeat("длинн", 60)
	if got := quotaFailWords(long); len([]rune(got)) > quotaFailMax+3 {
		t.Fatalf("длинная причина не подрезана: %d знаков", len([]rune(got)))
	}
}

func TestQuotaRefreshDetail(t *testing.T) {
	long := strings.Repeat("длинн", 60)
	out := fmt.Appendf(nil, `{"failures":[{"harness":"stub","reason":%q},{"harness":"other","reason":"запрос не прошёл: срок истёк\nподробности"}]}`, long)
	detail, err := quotaRefreshDetail(out, true)
	if err != nil {
		t.Fatal(err)
	}
	first, second, _ := strings.Cut(detail, "\n")
	if len([]rune(first)) != quotaFailMax+3 || !strings.HasPrefix(first, "харнес stub: длинн") ||
		!strings.HasSuffix(first, "...") || second != "харнес other: запрос не прошёл: срок истёк" {
		t.Fatalf("ждали обе причины, подробности и длинный хвост должны быть обрезаны: %q", detail)
	}
	for _, tc := range []struct {
		out    string
		failed bool
	}{
		{`{}`, false},
		{`{"failures":[]}`, true},
		{`{"failures":[{"reason":"отказ"}]}`, false},
		{`{"failures":[{"harness":"stub","reason":" "}]}`, true},
		{`{"failures":[`, true},
	} {
		if detail, err := quotaRefreshDetail([]byte(tc.out), tc.failed); detail != "" || err == nil {
			t.Errorf("негодный ответ принят: %q, %v -> %q, %v", tc.out, tc.failed, detail, err)
		}
	}
}

// Экран плашки квоты сторожит стенд testdata/poc_quotafail.mjs: строка отказа
// короткая, причина приходит нажатием, час снимка стоит рядом с давностью.
func TestStaticQuotaFailLine(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node не найден: стенд плашки квоты пропущен")
	}
	out, err := exec.Command(node, filepath.Join("testdata", "poc_quotafail.mjs"),
		filepath.Join("static", "app.js")).CombinedOutput()
	if err != nil {
		t.Fatalf("строка отказа в плашке квоты: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}

// Экран блока Token Plan сторожит стенд testdata/poc_quotaplan.mjs: обе строки
// показа несут числа снимка, а не строковое приведение узла. Живой случай:
// вторая строка карточки mimo печатала вместо процента "[object HTMLElement]".
func TestStaticQuotaPlanLine(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node не найден: стенд блока Token Plan пропущен")
	}
	out, err := exec.Command(node, filepath.Join("testdata", "poc_quotaplan.mjs"),
		filepath.Join("static", "app.js")).CombinedOutput()
	if err != nil {
		t.Fatalf("строки блока Token Plan: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}

// Абзац отказа не уезжает на экран целиком: строка панели говорит, что снимок
// не обновился, а фразы того, кто отказал, лежат причиной за нажатием. Живой
// случай: agentctl объясняет человеку в терминале правильно и целыми
// предложениями, а панель квоты шириной с ладонь, и объяснение вставало в неё
// портянкой (замечание пользователя).
func TestQuotaFailSaidShort(t *testing.T) {
	e := newTestEnv(t)
	quotaTrustSays(t, e.proj)
	quotaCatch(t, fmt.Errorf("клиент упёрся в частоту обращений к панели /usage и цифр не "+
		"показал. Снимок встанет следующей попыткой, лимит подписки тут ни при чём. "+
		"Кадр панели лежит в /tmp/usage.txt, по нему видно, что съёмщик прочитал с экрана. "+
		"Снимок не тронут."))
	e.s.quotaRefreshOne(e.s.quotaRefreshDir(), "agentctl", quotaFrequent)

	fail := getQuota(t, e).Fail
	if fail == nil {
		t.Fatal("плашка молчит об отказе")
	}
	if n := len([]rune(fail.Reason)); n > 40 {
		t.Fatalf("на экран уехала строка в %d знаков: %q", n, fail.Reason)
	}
	for _, word := range []string{"/usage", "Кадр", "частоту обращений"} {
		if strings.Contains(fail.Reason, word) {
			t.Fatalf("причина развёрнута прямо в строке экрана (%q): %q", word, fail.Reason)
		}
	}
	if !strings.Contains(fail.Detail, "частоту обращений") {
		t.Fatalf("причина потерялась вовсе: %q", fail.Detail)
	}
	// Путь к кадру и советы остаются журналу: причину читают с одного взгляда.
	if strings.Contains(fail.Detail, "/tmp/usage.txt") {
		t.Fatalf("в причину уехал путь к кадру: %q", fail.Detail)
	}
}

// Разницу в возрасте снимков дашборд словами не называет: давность подписана у
// каждой подписки цифрой, и сравнение человек делает сам. Прежде тут стояла
// плашка на весь блок, потом приписка «раньше остальных» у старшего снимка, и
// оба раза лишнее слово мешало (решение пользователя).
func TestQuotaAgePerHarnessWithoutSpread(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return quotaNow }
	writeQuota(t, e.home, "свежая", "taken = 2026-08-11T13:28\nweek_all = 6% сброс 2026-08-17T15:00\n")
	writeQuota(t, e.home, "старая", "taken = 2026-08-11T10:30\nweek_all = 31% сброс 2026-08-17T15:00\n")

	view := getQuota(t, e)
	if len(view.Harnesses) != 2 {
		t.Fatalf("подписок в ответе %d, жду две: %+v", len(view.Harnesses), view.Harnesses)
	}
	// Давность есть у каждой подписки и своя.
	for _, h := range view.Harnesses {
		if h.Age == "" || h.AgeSec <= 0 {
			t.Errorf("подписка %s приехала без давности снимка: %+v", h.Name, h)
		}
	}
	if view.Harnesses[0].AgeSec == view.Harnesses[1].AgeSec {
		t.Errorf("давность у подписок совпала, стенд ничего не проверяет: %+v", view.Harnesses)
	}
	// Слов о разъезде в ответе нет ни в каком виде.
	raw := getQuotaRaw(t, e)
	for _, gone := range []string{"spread", "разное время", "раньше остальных"} {
		if strings.Contains(raw, gone) {
			t.Errorf("в ответе квоты осталось %q: %s", gone, raw)
		}
	}
}

// getQuotaRaw отдаёт ответ ручки текстом: по нему видно и то, чего в нём быть
// не должно.
func getQuotaRaw(t *testing.T, e *testEnv) string {
	t.Helper()
	c := e.loggedClient(t)
	resp, err := c.Get(e.srv.URL + "/api/quota")
	if err != nil {
		t.Fatal(err)
	}
	return body(t, resp)
}

// Тик переснимает Codex, даже если снимок ещё годится. Остальные подписки
// переснимаются по порогу свежести.
func TestQuotaRefreshRunCoversAllSubscriptions(t *testing.T) {
	old := procTimeout
	procTimeout = 0
	t.Cleanup(func() { procTimeout = old })
	dir := t.TempDir()
	bin := filepath.Join(dir, "agentctl")
	got := filepath.Join(dir, "args")
	writeScript(t, dir, "agentctl", "printf '%s ' \"$@\" > "+got+"\nprintf '%s\\n' '{\"failures\":[]}'")
	for _, part := range []quotaRefreshPart{quotaFrequent, quotaOrdinary} {
		if detail, _, err := quotaRefreshRun(dir, bin, part); detail != "" || err != nil {
			t.Fatalf("вызов подставного бинаря: %q, %v", detail, err)
		}
		data, err := os.ReadFile(got)
		if err != nil {
			t.Fatalf("подставной бинарь не позван: %v", err)
		}
		want := "quota refresh --all --if-stale --dashboard --dashboard-part=" + string(part) + " --dashboard-json"
		if args := strings.TrimSpace(string(data)); args != want {
			t.Fatalf("аргументы тика %q, ждали %q", args, want)
		}
	}
}

func TestQuotaRefreshCannotStartAgentctl(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	swapClientHome(t, home)
	s := newServer(&Config{Home: home}, nil, nil)
	s.quotaRefreshOne(dir, filepath.Join(dir, "absent-agentctl"), quotaFrequent)
	if got := s.quotaFail(); got == nil || !strings.Contains(got.Detail, "no such file or directory") {
		t.Fatalf("ждали причину ошибки запуска agentctl: %+v", got)
	}
}

func TestQuotaRefreshDeadlineAllowsCleanup(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agentctl")
	writeScript(t, dir, "agentctl", `
trap 'touch cleanup; exit 1' TERM
while :; do sleep 0.05; done
`)
	_, err := runProcQuietWithin(context.Background(), dir, dir, true, time.Second, quotaRefreshStopGrace, nil, bin)
	if err == nil || !strings.Contains(err.Error(), "снят по сроку") {
		t.Fatalf("ожидали отказ по сроку: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cleanup")); err != nil {
		t.Fatalf("агент не завершил уборку после сигнала: %v", err)
	}
}

func TestQuotaHomeRefreshBrowser(t *testing.T) {
	chrome := findChrome()
	if chrome == "" {
		t.Fatal("для проверки обновления квоты нужен браузер стенда")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	if !needPlaywright(t, node) {
		t.Fatal("для проверки обновления квоты нужен Playwright")
	}
	for _, width := range []string{"390", "1280"} {
		t.Run(width, func(t *testing.T) {
			e := newTestEnv(t)
			today := time.Now()
			start := time.Date(today.Year(), today.Month(), today.Day(), 13, 30, 0, 0, today.Location())
			var elapsed atomic.Int64
			e.s.now = func() time.Time { return start.Add(time.Duration(elapsed.Load()) * time.Minute) }
			writeQuota(t, e.home, "codex", "taken = "+start.Format("2006-01-02T15:04")+"\nweek_all = 12%\n")
			const fixture = "quota-refresh-fixture"
			writeScript(t, e.bin, fixture, `
case "$6" in
    --dashboard-part=frequent)
        echo '{"failures":[{"harness":"codex","reason":"источник квоты недоступен"}]}'
        echo 'ошибка: харнес codex: съёмщик /stub/snap/codex отказал (exit status 1): источник квоты недоступен; снимок не тронут' >&2 ;;
    --dashboard-part=ordinary)
        echo '{"failures":[{"harness":"other","reason":"соседний источник недоступен"}]}'
        echo 'ошибка: харнес other: съёмщик /stub/snap/other отказал (exit status 1): соседний источник недоступен; снимок не тронут' >&2 ;;
esac
exit 1
`)
			mux := http.NewServeMux()
			mux.Handle("/", e.s.handler())
			mux.HandleFunc("POST /test-quota/fail", func(w http.ResponseWriter, r *http.Request) {
				elapsed.Add(10)
				e.s.quotaRefresh(filepath.Join(e.bin, fixture))
				w.WriteHeader(http.StatusNoContent)
			})
			mux.HandleFunc("POST /test-quota/recover", func(w http.ResponseWriter, r *http.Request) {
				elapsed.Add(10)
				if err := os.WriteFile(filepath.Join(quotaDir(e.home), "codex.local"),
					[]byte("taken = "+start.Add(30*time.Minute).Format("2006-01-02T15:04")+"\nweek_all = 24%\n"), 0o644); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				e.s.recordQuotaOutcome(quotaFrequent, "", "")
				w.WriteHeader(http.StatusNoContent)
			})
			mux.HandleFunc("POST /test-quota/recover-ordinary", func(w http.ResponseWriter, r *http.Request) {
				e.s.recordQuotaOutcome(quotaOrdinary, "", "")
				w.WriteHeader(http.StatusNoContent)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			out, err := exec.CommandContext(ctx, node, "testdata/quota_home_browser.mjs",
				srv.URL, chrome, e.cfg.Token, width).CombinedOutput()
			if err != nil {
				t.Fatalf("открытая главная с квотой: %v\n%s", err, out)
			}
		})
	}
}

// Бакет со временем сброса в прошлом помечается expired (замечание 2 приёмки
// DK-633): окно уже сбросилось, процент в снимке со времени до сброса, и без
// пометки экран рисовал его наравне с живым («37% до 31.08» после сброса
// недели). По пометке строка показа подписывает дату словом «сброшен» и глушит
// процент.
func TestQuotaBucketExpired(t *testing.T) {
	now := time.Date(2026, 8, 31, 16, 0, 0, 0, time.Local)
	text := "taken = 2026-08-31T15:30\n" +
		"week_all = 5% сброс 2026-09-07T15:00\n" +
		"week_max = 37% сброс 2026-08-31T14:59\n"
	h := parseQuotaSnapshot("claude-code", text, now, quotaconf.Default)
	if len(h.Buckets) != 2 {
		t.Fatalf("бакетов %d: %+v", len(h.Buckets), h.Buckets)
	}
	if h.Buckets[0].Expired {
		t.Fatalf("живой бакет помечен сброшенным: %+v", h.Buckets[0])
	}
	if !h.Buckets[1].Expired {
		t.Fatalf("бакет с прошедшим сбросом не помечен: %+v", h.Buckets[1])
	}
	if !strings.Contains(readFile(t, "static/app.js"), "сброшен ") {
		t.Fatal("строка показа не подписывает прошедший сброс словом «сброшен»")
	}
}

// planNow это «сейчас» тестов плана: 25 дней до конца календарного месяца,
// чтобы ровный расход остатка считался на длинном плече и не шатался от
// минуты теста.
var planNow = time.Date(2026, 10, 6, 18, 30, 0, 0, time.Local)

// planFixture это снимок пакета кредитов: месячный бакет для корректора и три
// строки чисел, из которых показ собирает свои две строки. Израсходованное и
// остаток дают процент 42.7096...: грубые 43% бакета рядом видны как(rounded)
// огрубление ответа эндпоинта.
const planFixture = "taken = 2026-10-06T18:05\n" +
	"month_plan = 43% сброс 2026-10-31T23:59\n" +
	"window5h_cred = 123456789 кред 5ч\n" +
	"balance_cred = 876543211 кред\n" +
	"spent_cred = 653456789 кред\n"

// planWith меняет строку окна трат: от неё зависит слово темпа и подпись
// размера окна.
func planWith(windowLine string) string {
	var b strings.Builder
	for _, ln := range strings.Split(planFixture, "\n") {
		if strings.HasPrefix(ln, "window5h_cred") {
			if windowLine == "" {
				continue
			}
			fmt.Fprintln(&b, windowLine)
			continue
		}
		if ln != "" {
			fmt.Fprintln(&b, ln)
		}
	}
	return b.String()
}

// TestQuotaPlanSnapshot: снимок пакета кредитов собирается в показ плана из
// двух строк макета: числа кредитов разбираются строками «N кред», процент
// пересчитывается из израсходованного и лимита тремя знаками, темп словом.
// Траты окна в 17 раз быстрее ровного расхода остатка, и слово «быстро» здесь
// говорит именно об отношении скоростей, а не о величине числа.
func TestQuotaPlanSnapshot(t *testing.T) {
	h := parseQuotaSnapshot("cred-plan", planFixture, planNow, quotaconf.Default)
	if h.Plan == nil {
		t.Fatalf("показ плана не собрался: %+v", h)
	}
	p := h.Plan
	if p.Spent5h != 123456789 || p.Window != "5ч" {
		t.Fatalf("траты окна разобраны не так: %+v", p)
	}
	if p.Left != 876543211 {
		t.Fatalf("остаток из лимита разобран не так: %+v", p)
	}
	if math.Abs(p.Pct-42.7096) > 0.001 {
		t.Fatalf("процент подписки %f, жду 42.7096", p.Pct)
	}
	if p.Tempo != "быстро" {
		t.Fatalf("темп %q, жду «быстро»", p.Tempo)
	}
	if p.Note != "" {
		t.Fatalf("у полного снимка собрались слова: %+v", p)
	}
	var haveCred bool
	for _, b := range h.Buckets {
		if b.Name == "window5h_cred" && b.IsCred && b.Cred == 123456789 && b.Window == "5ч" {
			haveCred = true
		}
	}
	if !haveCred {
		t.Fatalf("кредитная строка не разобралась бакетом: %+v", h.Buckets)
	}
}

// TestQuotaPlanTempoWords: слово темпа это отношение скорости последних часов
// к ровному расходу остатка до сброса, и все три слова собираются на одном и
// том же снимке с разной строкой окна. Короткая история подписывается своим
// размером, а не прикидывается полным окном.
func TestQuotaPlanTempoWords(t *testing.T) {
	cases := []struct {
		line string
		word string
	}{
		{"window5h_cred = 1000000 кред 5ч", "медленно"},
		{"window5h_cred = 7300000 кред 5ч", "в темпе"},
		{"window5h_cred = 123456789 кред 5ч", "быстро"},
		{"window5h_cred = 3000000 кред 2ч 15м", "в темпе"},
	}
	for _, c := range cases {
		h := parseQuotaSnapshot("cred-plan", planWith(c.line), planNow, quotaconf.Default)
		if h.Plan == nil || h.Plan.Tempo != c.word {
			t.Fatalf("строка %q дала темп %q, жду %q", c.line, h.Plan.Tempo, c.word)
		}
	}
	// Первая строка истории даёт окно нулевой длины: траты честный ноль, а
	// слова темпа на нулевом окне нет, и это молчание честное.
	h := parseQuotaSnapshot("cred-plan", planWith("window5h_cred = 0 кред 0м"), planNow, quotaconf.Default)
	if h.Plan.Tempo != "" || h.Plan.Spent5h != 0 || h.Plan.Window != "0м" {
		t.Fatalf("нулевое окно дало темп %q и траты %d: %+v", h.Plan.Tempo, h.Plan.Spent5h, h.Plan)
	}
}

// TestQuotaPlanMissingWords: отсутствующие числа называются словами, а не
// молчанием: ноль у остатка читался бы «лимит исчерпан», а ноль у окна
// «ничего не потрачено». Снимок без чисел оставляет грубый процент бакета и
// подпись, что точного пересчёта не было.
func TestQuotaPlanMissingWords(t *testing.T) {
	text := "taken = 2026-10-06T18:05\n" +
		"month_plan = 43% сброс 2026-10-31T23:59\n"
	h := parseQuotaSnapshot("cred-plan", text, planNow, quotaconf.Default)
	if h.Plan == nil {
		t.Fatalf("показ плана не собрался: %+v", h)
	}
	if p := h.Plan; p.Pct != 43 || p.Spent5h != 0 || p.Left != 0 || p.Tempo != "" {
		t.Fatalf("грубый запас не собрался: %+v", p)
	}
	for _, want := range []string{"траты окна в снимке нет", "остатка из лимита в снимке нет", "процент грубый"} {
		if !strings.Contains(h.Plan.Note, want) {
			t.Fatalf("в словах плана нет %q: %q", want, h.Plan.Note)
		}
	}

	// Прошедший сброс глушит темп: ровный расход до даты в прошлом не
	// считается, и слово врало бы увереннее молчания.
	h = parseQuotaSnapshot("cred-plan", planFixture, planNow.Add(26*24*time.Hour), quotaconf.Default)
	if h.Plan.Tempo != "" {
		t.Fatalf("после сброса темп остался: %q", h.Plan.Tempo)
	}
}

// TestQuotaPlanReachesAPI: показ плана доезжает до ответа ручки целиком:
// фронт рисует готовые числа, и пропажа любого поля в JSON это тихо пустая
// строка блока.
func TestQuotaPlanReachesAPI(t *testing.T) {
	e := newTestEnv(t)
	e.s.now = func() time.Time { return planNow }
	writeQuota(t, e.home, "cred-plan", planFixture)
	view := getQuota(t, e)
	if len(view.Harnesses) != 1 || view.Harnesses[0].Plan == nil {
		t.Fatalf("план не доехал до ответа ручки: %+v", view.Harnesses)
	}
	if p := view.Harnesses[0].Plan; p.Tempo != "быстро" || p.Window != "5ч" {
		t.Fatalf("план доехал не целиком: %+v", p)
	}
}

// TestFmtCredOrder: числа сжимаются до порядка с одним знаком, как в макете
// DK-1304: 12.4M, 820.5M, 2.3B. Числа меньше миллиона остаются как есть, и
// это тоже часть договора: траты окна в тысячах читаются полными.
func TestFmtCredOrder(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, "0"},
		{1234, "1234"},
		{999999, "999999"},
		{1000000, "1.0M"},
		{12400000, "12.4M"},
		{820500000, "820.5M"},
		{1000000000, "1.0B"},
		{2300000000, "2.3B"},
		{5000000000, "5.0B"},
	}
	for _, c := range cases {
		if got := fmtCred(c.n); got != c.want {
			t.Fatalf("fmtCred(%d) = %q, жду %q", c.n, got, c.want)
		}
	}
	if got := credPair(2300000000, 5000000000); got != "2.3B/5.0B" {
		t.Fatalf("credPair = %q, жду «2.3B/5.0B»", got)
	}
	if got := credPair(12400000, 820500000); got != "12.4M/820.5M" {
		t.Fatalf("credPair = %q, жду «12.4M/820.5M»", got)
	}
}

// TestQuotaPlanTexts: готовые строки макета собираются на стороне ручки:
// сжатое трат окна, пара «осталось/лимит» и процент тремя знаками. Фронт их
// только рисует, и проверка формата живёт здесь, а не в браузере.
func TestQuotaPlanTexts(t *testing.T) {
	h := parseQuotaSnapshot("cred-plan", planFixture, planNow, quotaconf.Default)
	if h.Plan == nil {
		t.Fatalf("показ плана не собрался: %+v", h)
	}
	p := h.Plan
	if p.SpentText != "123.5M" {
		t.Fatalf("траты окна сжаты в %q, жду «123.5M»", p.SpentText)
	}
	if p.PairText != "876.5M/1.5B" {
		t.Fatalf("пара «осталось/лимит» %q, жду «876.5M/1.5B»", p.PairText)
	}
	if p.PctText != "42.710%" {
		t.Fatalf("процент %q, жду «42.710%%»", p.PctText)
	}
	if p.Limit != 1530000000 {
		t.Fatalf("лимит %d, жду 1530000000", p.Limit)
	}
}

// TestQuotaPlanShortWindow: короткая история сокращает окно трат и подписывает
// его размером. Разность снимков считается от базового сэмпла на краю окна, и
// подпись «2ч 15м» честнее, чем прикидка полных пяти часов.
func TestQuotaPlanShortWindow(t *testing.T) {
	h := parseQuotaSnapshot("cred-plan", planWith("window5h_cred = 3000000 кред 2ч 15м"), planNow, quotaconf.Default)
	if h.Plan == nil {
		t.Fatalf("показ плана не собрался: %+v", h)
	}
	if h.Plan.Window != "2ч 15м" {
		t.Fatalf("окно %q, жду «2ч 15м»", h.Plan.Window)
	}
	if h.Plan.SpentText != "3.0M" {
		t.Fatalf("траты окна сжаты в %q, жду «3.0M»", h.Plan.SpentText)
	}
	// Окно нулевой длины: траты честный ноль, размер подписан «0м».
	h = parseQuotaSnapshot("cred-plan", planWith("window5h_cred = 0 кред 0м"), planNow, quotaconf.Default)
	if h.Plan.Window != "0м" || h.Plan.SpentText != "0" {
		t.Fatalf("нулевое окно дало %q и %q: %+v", h.Plan.Window, h.Plan.SpentText, h.Plan)
	}
}

// TestQuotaPlanStale: протухший снимок пакета кредитов не молчит: возраст
// едет словами рядом с показом, и тишина в блоке на штатную работу не похожа.
func TestQuotaPlanStale(t *testing.T) {
	h := parseQuotaSnapshot("cred-plan", planFixture, planNow.Add(3*time.Hour), quotaconf.Default)
	if h.Plan == nil {
		t.Fatalf("показ плана не собрался: %+v", h)
	}
	if !h.Stale {
		t.Fatalf("трёхчасовой снимок не помечен протухшим: %+v", h)
	}
	if h.Age == "" {
		t.Fatalf("возраст протухшего снимка молчит: %+v", h)
	}
	// Показ плана при этом остаётся: протухание это про возраст данных, а не
	// про пропажу чисел.
	if h.Plan.PctText == "" || h.Plan.SpentText == "" {
		t.Fatalf("протухший снимок потерял числа плана: %+v", h.Plan)
	}
}

// Порог свежести на экране настраивается тем же ~/.devkit/quota.local, что и в
// agentctl (DK-633): источник один, пакет internal/quotaconf. Кривое значение
// демону валить нечего, поэтому причина едет словами в Note при действующем
// умолчании, а не молчит.
func TestQuotaStaleThresholdConfigured(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 8, 31, 16, 0, 0, 0, time.Local)
	dir := filepath.Join(home, ".devkit", "quota")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	snap := "taken = " + now.Add(-10*time.Minute).Format(quotaTimeLayout) +
		"\nweek_all = 10% сброс 2099-01-01T00:00\n"
	if err := os.WriteFile(filepath.Join(dir, "claude-code.local"), []byte(snap), 0o644); err != nil {
		t.Fatal(err)
	}

	if v := readQuota(home, now); len(v.Harnesses) != 1 || v.Harnesses[0].Stale {
		t.Fatalf("десятиминутный снимок без настройки должен быть свежим: %+v", v.Harnesses)
	}

	conf := filepath.Join(home, ".devkit", "quota.local")
	if err := os.WriteFile(conf, []byte("stale = 5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := readQuota(home, now); len(v.Harnesses) != 1 || !v.Harnesses[0].Stale {
		t.Fatalf("порог из quota.local не подействовал на пометку свежести: %+v", v.Harnesses)
	}

	if err := os.WriteFile(conf, []byte("stale = сорок\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v := readQuota(home, now)
	for _, part := range []string{"quota.local", "умолчание"} {
		if !strings.Contains(v.Note, part) {
			t.Fatalf("кривое значение не названо в Note (%q): %+v", part, v)
		}
	}
	if len(v.Harnesses) != 1 || v.Harnesses[0].Stale {
		t.Fatalf("при кривом значении должно действовать умолчание: %+v", v.Harnesses)
	}
}
