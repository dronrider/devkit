package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dronrider/devkit/internal/clientdir"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestParseUsagePanel(t *testing.T) {
	// Панели старых клиентов с бакетом Opus разбираются по-прежнему: у разных
	// версий клиента и тарифов панель своя, и новая не отменяет старую.
	t.Run("обратный отсчёт до сброса", func(t *testing.T) {
		s, err := parseUsagePanel(specAt(t, ""), readFixture(t, "usage-panel-countdown.txt"), testNow)
		if err != nil {
			t.Fatalf("панель не разобрана: %v", err)
		}
		if len(s.Buckets) != 2 {
			t.Fatalf("бакеты: %+v", s.Buckets)
		}
		all, _ := s.bucket("week_all")
		opus, _ := s.bucket("week_opus")
		if all.Used != 0.34 || opus.Used != 0.78 {
			t.Fatalf("проценты разобраны как %.2f и %.2f", all.Used, opus.Used)
		}
		// Пятичасовая сессия в снимок не идёт, её процент не должен утечь в
		// первый недельный бакет.
		want := testNow.Add(4*24*time.Hour + 19*time.Hour)
		if !all.Reset.Equal(want) || !opus.Reset.Equal(want) {
			t.Fatalf("сброс %v и %v, жду %v", all.Reset, opus.Reset, want)
		}
		if !s.Taken.Equal(testNow) {
			t.Fatalf("момент снятия %v", s.Taken)
		}
	})

	t.Run("календарная дата сброса", func(t *testing.T) {
		s, err := parseUsagePanel(specAt(t, ""), readFixture(t, "usage-panel-dates.txt"), testNow)
		if err != nil {
			t.Fatalf("панель не разобрана: %v", err)
		}
		all, _ := s.bucket("week_all")
		opus, _ := s.bucket("week_opus")
		if all.Used != 0.91 || opus.Used != 0.62 {
			t.Fatalf("проценты разобраны как %.2f и %.2f", all.Used, opus.Used)
		}
		// Панель показывает пояс аккаунта, и момент сброса от пояса машины не
		// зависит: 10:00 в Лос-Анджелесе это не местные 10:00.
		want := time.Date(2026, 8, 4, 10, 0, 0, 0, mustLoad(t, "America/Los_Angeles"))
		if !all.Reset.Equal(want) {
			t.Fatalf("сброс %v, жду %v", all.Reset, want)
		}
	})

	t.Run("панель клиента 2.1.220: вместо opus бакет fable", func(t *testing.T) {
		s, err := parseUsagePanel(specAt(t, ""), readFixture(t, "usage-panel-fable.txt"), testNow)
		if err != nil {
			t.Fatalf("панель не разобрана: %v", err)
		}
		if len(s.Buckets) != 2 {
			t.Fatalf("бакеты: %+v", s.Buckets)
		}
		all, _ := s.bucket("week_all")
		fable, _ := s.bucket("week_max")
		// Промо-строка «+50% weekly limits promo» стоит внутри секции всех
		// моделей, и её процент не должен подменить настоящий.
		if all.Used != 0.41 || fable.Used != 0.70 {
			t.Fatalf("проценты разобраны как %.2f и %.2f", all.Used, fable.Used)
		}
		if _, ok := s.bucket("week_opus"); ok {
			t.Fatal("бакет opus выдуман на панели, где его нет")
		}
		want := time.Date(2026, 8, 3, 15, 0, 0, 0, mustLoad(t, "Europe/Moscow"))
		if !all.Reset.Equal(want) || !fable.Reset.Equal(want) {
			t.Fatalf("сброс %v и %v, жду %v", all.Reset, fable.Reset, want)
		}
	})

	t.Run("промо-строка секции не притворяется заголовком", func(t *testing.T) {
		// Слово «weekly» есть и в промо, и в подсказке внизу панели: пройди они
		// за заголовок, в бакет уехал бы процент промо.
		panel := "Current week (all models)\n +50% weekly limits promo through Aug 19\n 41% used\n Resets in 2d\n" +
			" d to day   w to week\n"
		s, err := parseUsagePanel(specAt(t, ""), panel, testNow)
		if err != nil {
			t.Fatalf("панель не разобрана: %v", err)
		}
		if all, _ := s.bucket("week_all"); all.Used != 0.41 {
			t.Fatalf("в бакет уехал %.2f вместо 0.41", all.Used)
		}
	})

	t.Run("дорогого бакета в панели может не быть", func(t *testing.T) {
		panel := "Current session\n 48% used\n Resets in 1h 43m\n" +
			"Current week (all models)\n 34% used\n Resets in 2d\n"
		s, err := parseUsagePanel(specAt(t, ""), panel, testNow)
		if err != nil {
			t.Fatalf("панель с одним недельным бакетом это не отказ: %v", err)
		}
		if len(s.Buckets) != 1 || s.Buckets[0].Name != "week_all" {
			t.Fatalf("бакеты: %+v", s.Buckets)
		}
	})

	t.Run("без общего бакета снимок не пишется", func(t *testing.T) {
		panel := "Current week (Fable)\n 70% used\n Resets in 2d\n"
		_, err := parseUsagePanel(specAt(t, ""), panel, testNow)
		if err == nil {
			t.Fatal("жду отказ: общий бакет обязателен")
		}
		if !strings.Contains(err.Error(), "week_all") {
			t.Fatalf("отказ не называет недостающий бакет: %v", err)
		}
	})

	t.Run("панель клиента 2.1.235: у нетронутого бакета нет строки сброса", func(t *testing.T) {
		// Живой образец: секция Fable есть, «0% used» есть, а «Resets ...» под
		// ними клиент не печатает. На прежнем разборе панель отказывала целиком,
		// и снимок пользователя вставал на часы.
		s, err := parseUsagePanel(specAt(t, ""), readFixture(t, "usage-panel-noreset.txt"), testNow)
		if err != nil {
			t.Fatalf("панель не разобрана: %v", err)
		}
		if len(s.Buckets) != 2 {
			t.Fatalf("бакеты: %+v", s.Buckets)
		}
		all, _ := s.bucket("week_all")
		fable, _ := s.bucket("week_max")
		if all.Used != 0.02 || fable.Used != 0 {
			t.Fatalf("проценты разобраны как %.2f и %.2f", all.Used, fable.Used)
		}
		// Недельные бакеты сбрасываются вместе, поэтому дата берётся у общего.
		want := time.Date(2026, 8, 31, 15, 0, 0, 0, mustLoad(t, "Europe/Moscow"))
		if !all.Reset.Equal(want) || !fable.Reset.Equal(want) {
			t.Fatalf("сброс %v и %v, жду %v", all.Reset, fable.Reset, want)
		}
	})

	t.Run("дорогой бакет без строки сброса берёт дату у общего", func(t *testing.T) {
		panel := "Current week (all models)\n 34% used\n Resets in 2d\n" +
			"Current week (Fable)\n 70% used\n"
		s, err := parseUsagePanel(specAt(t, ""), panel, testNow)
		if err != nil {
			t.Fatalf("панель не разобрана: %v", err)
		}
		all, _ := s.bucket("week_all")
		fable, _ := s.bucket("week_max")
		if !fable.Reset.Equal(all.Reset) || fable.Reset.IsZero() {
			t.Fatalf("сброс дорогого бакета %v при общем %v", fable.Reset, all.Reset)
		}
	})

	t.Run("без сброса у общего бакета достраивать нечем", func(t *testing.T) {
		panel := "Current week (all models)\n 34% used\n" +
			"Current week (Fable)\n 70% used\n"
		if _, err := parseUsagePanel(specAt(t, ""), panel, testNow); err == nil {
			t.Fatal("жду отказ: даты сброса нет ни у одного бакета")
		}
	})

	t.Run("бакет без процента это отказ, а не нетронутый бакет", func(t *testing.T) {
		panel := "Current week (all models)\n [полоска без цифр]\n Resets in 2d\n"
		if _, err := parseUsagePanel(specAt(t, ""), panel, testNow); err == nil {
			t.Fatal("непрочитанный процент записался нулём, то есть профицитом")
		}
	})

	t.Run("нетронутый бакет не перезаписывается соседним процентом", func(t *testing.T) {
		// Честные 0% used ничем не отличаются от пустого поля, если считать
		// признаком само значение: следующий процент секции затирал бы ноль.
		panel := "Current week (all models)\n 0% used\n Resets in 2d\n Extra usage: 15% of monthly cap\n" +
			"Current week (Opus)\n 0% used\n Resets in 2d\n"
		s, err := parseUsagePanel(specAt(t, ""), panel, testNow)
		if err != nil {
			t.Fatalf("панель не разобрана: %v", err)
		}
		if all, _ := s.bucket("week_all"); all.Used != 0 {
			t.Fatalf("нетронутый бакет разобран как %.2f потраченного", all.Used)
		}
	})

	t.Run("панель без недельных лимитов это отказ", func(t *testing.T) {
		_, err := parseUsagePanel(specAt(t, ""), readFixture(t, "usage-panel-nolimits.txt"), testNow)
		if err == nil {
			t.Fatal("жду отказ: записывать в снимок нечего")
		}
		if !strings.Contains(err.Error(), "week_all") {
			t.Fatalf("отказ не называет недостающий бакет: %v", err)
		}
	})

	t.Run("цвета панели разбору не мешают", func(t *testing.T) {
		raw := readFixture(t, "usage-panel-countdown.txt")
		colored := strings.ReplaceAll(raw, "%", "\x1b[0m%\x1b[38;5;208m")
		s, err := parseUsagePanel(specAt(t, ""), colored, testNow)
		if err != nil {
			t.Fatalf("панель с управляющими последовательностями не разобрана: %v", err)
		}
		if all, _ := s.bucket("week_all"); all.Used != 0.34 {
			t.Fatalf("процент из раскрашенной панели %.2f", all.Used)
		}
	})

	t.Run("остаток вместо потраченного переворачивается", func(t *testing.T) {
		panel := "Current week (all models)\n 66% left\n Resets in 2d\n" +
			"Current week (Opus)\n 10% left\n Resets in 2d\n"
		s, err := parseUsagePanel(specAt(t, ""), panel, testNow)
		if err != nil {
			t.Fatalf("панель не разобрана: %v", err)
		}
		if all, _ := s.bucket("week_all"); all.Used != 0.34 {
			t.Fatalf("остаток не перевёрнут: %.2f", all.Used)
		}
	})
}

// TestPaneReady: команду набирают только когда клиенту есть куда её принять.
// Образцы сняты живьём с клиента 2.1.220 в трёх окружениях, потому что цена
// ошибки тут не таймаут: на экране, где ввод перехвачен, Enter подтверждает
// подсвеченный пункт, то есть меняет настройки пользователя.
func TestPaneReady(t *testing.T) {
	if !paneReady(readFixture(t, "pane-ready.txt")) {
		t.Fatal("строка ввода нарисована, а клиент не сочтён готовым")
	}
	// У диалога доверия и у мастера первого запуска сплошные линейки тоже есть,
	// но строки ввода они не рисуют: по признаку «линейка есть» refresh набирал
	// бы команду прямо в них.
	for _, name := range []string{"pane-trust-dialog.txt", "pane-first-run.txt"} {
		if paneReady(readFixture(t, name)) {
			t.Fatalf("%s сочтён готовым к вводу", name)
		}
	}
	// Заставка без строки ввода: клиент ещё дорисовывается.
	splash := "\n Claude Code v2.1.220\n Opus 5 (1M context) with high effort\n ~/projects/devkit\n"
	for _, pane := range []string{"", splash} {
		if paneReady(pane) {
			t.Fatalf("недорисованный клиент сочтён готовым: %q", pane)
		}
	}
	// Подсказку под рамкой клиент меняет от запуска к запуску, признаком
	// готовности она быть не может.
	swapped := strings.ReplaceAll(readFixture(t, "pane-ready.txt"), "? for shortcuts", "install gh for PR status")
	if !paneReady(swapped) {
		t.Fatal("готовность зависит от того, какую подсказку клиент показал")
	}
}

// TestPaneBlocker: экраны, которые перехватывают ввод, узнаются поимённо и
// отказывают по-человечески, иначе refresh давит Enter в чужой диалог.
func TestPaneBlocker(t *testing.T) {
	cases := []struct {
		fixture string
		want    string
	}{
		{"pane-trust-dialog.txt", "доверие каталогу"},
		{"pane-first-run.txt", "мастер первого запуска"},
	}
	for _, c := range cases {
		why := paneBlocker(readFixture(t, c.fixture))
		if !strings.Contains(why, c.want) {
			t.Fatalf("%s: отказ %q, жду упоминание %q", c.fixture, why, c.want)
		}
	}
	if why := paneBlocker(readFixture(t, "pane-ready.txt")); why != "" {
		t.Fatalf("готовый клиент принят за перехваченный экран: %q", why)
	}
	if why := paneBlocker("Welcome to Claude Code\n Please sign in to continue\n"); !strings.Contains(why, "не залогинен") {
		t.Fatalf("экран входа не узнан: %q", why)
	}
}

// TestPanelWaiter: панель приезжает не одним кадром, и первый успешный разбор
// это ещё не повод писать снимок. Ждём не секунды, а слово самой панели.
func TestPanelWaiter(t *testing.T) {
	partialPane := readFixture(t, "usage-panel-partial.txt")
	fullPane := readFixture(t, "usage-panel-fable.txt")
	partial, err := parseUsagePanel(specAt(t, ""), partialPane, testNow)
	if err != nil {
		t.Fatalf("недорисованный кадр панели не разобран: %v", err)
	}
	if len(partial.Buckets) != 1 {
		t.Fatalf("в кадре ждали один общий бакет, вижу %+v", partial.Buckets)
	}
	full, err := parseUsagePanel(specAt(t, ""), fullPane, testNow)
	if err != nil {
		t.Fatalf("дорисованная панель не разобрана: %v", err)
	}

	t.Run("кадр с недосчитанной панелью в снимок не идёт", func(t *testing.T) {
		var w panelWaiter
		for i := 0; i < 20; i++ {
			if w.accept(partial, partialPane) {
				t.Fatalf("снимок записан по кадру, где панель ещё считает (проход %d)", i)
			}
		}
		w.accept(full, fullPane)
		if !w.accept(full, fullPane) {
			t.Fatal("дорисованная панель не принята")
		}
		if _, ok := w.snap.bucket("week_max"); !ok {
			t.Fatalf("в снимок ушёл кадр без дорогого бакета: %+v", w.snap.Buckets)
		}
	})

	t.Run("одного досчитанного кадра мало", func(t *testing.T) {
		// capture-pane снимает экран в любой момент и может застать панель на
		// середине перерисовки.
		var w panelWaiter
		if w.accept(full, fullPane) {
			t.Fatal("снимок записан по первому же кадру")
		}
		if !w.accept(full, fullPane) {
			t.Fatal("вторым кадром панель так и не принята")
		}
	})

	t.Run("недосчитанный кадр посреди досчитанных сбрасывает счёт", func(t *testing.T) {
		var w panelWaiter
		w.accept(full, fullPane)
		if w.accept(partial, partialPane) {
			t.Fatal("кадр с недосчитанной панелью принят")
		}
		if w.accept(full, fullPane) {
			t.Fatal("счёт досчитанных кадров не сброшен")
		}
	})

	t.Run("досчитанная панель без разбивки принимается", func(t *testing.T) {
		// Такая панель бывает и настоящей: свой тариф, своя версия клиента.
		// Ждать её вечно нельзя, иначе refresh отказывает там, где данные есть.
		pane := readFixture(t, "usage-panel-settled.txt")
		s, err := parseUsagePanel(specAt(t, ""), pane, testNow)
		if err != nil {
			t.Fatalf("панель не разобрана: %v", err)
		}
		var w panelWaiter
		w.accept(s, pane)
		if !w.accept(s, pane) {
			t.Fatal("панель без дорогого бакета не принята")
		}
	})
}

// TestPanelConfirm: правило подтверждения одно на весь цикл, отказной экран
// принимается не с первого кадра, как и готовая панель.
func TestPanelConfirm(t *testing.T) {
	stale := readFixture(t, "usage-panel-laststale.txt")
	full := readFixture(t, "usage-panel-fable.txt")
	snap, err := parseUsagePanel(specAt(t, ""), full, testNow)
	if err != nil {
		t.Fatalf("панель не разобрана: %v", err)
	}

	t.Run("отказной экран подтверждается вторым кадром", func(t *testing.T) {
		var w panelWaiter
		if w.blocked(stale) {
			t.Fatal("отказ принят с одного кадра")
		}
		if !w.blocked(stale) {
			t.Fatal("отказ не принят и со второго кадра")
		}
	})

	t.Run("согласованы два кадра с одной причиной", func(t *testing.T) {
		rate := readFixture(t, "usage-panel-ratelimit.txt")
		var w panelWaiter
		if w.blocked(stale) || w.blocked(rate) {
			t.Fatal("причина подтверждена кадрами о разных отказах")
		}
		if !w.blocked(rate) {
			t.Fatal("второй одинаковый отказ не подтвердил причину")
		}
	})

	t.Run("разовый отказной кадр посреди готовых счёта не даёт", func(t *testing.T) {
		var w panelWaiter
		w.accept(snap, full)
		if w.blocked(stale) {
			t.Fatal("отказ принят по кадру, который сменил исход")
		}
		if w.accept(snap, full) {
			t.Fatal("готовая панель принята, хотя счёт сбросил отказной кадр")
		}
	})
}

// TestPanelUnheard: ожидание держится на словах клиента, а слова меняются с его
// версией. Не услышав ни одного знакомого, съёмщик не знает про панель ничего,
// и снимок уходит с оговоркой вместо тихого «всё на месте».
func TestPanelUnheard(t *testing.T) {
	q := specAt(t, "")
	settled := readFixture(t, "usage-panel-settled.txt")
	drawing := readFixture(t, "usage-panel-partial.txt")
	snap, err := parseUsagePanel(q, settled, testNow)
	if err != nil {
		t.Fatalf("панель не разобрана: %v", err)
	}

	t.Run("незнакомый словарь оставляет след в снимке", func(t *testing.T) {
		var w panelWaiter
		w.accept(snap, settled)
		w.accept(snap, settled)
		why := w.gap(settled)
		if !strings.Contains(why, "знакомого слова") {
			t.Fatalf("молчание панели ничем не помечено: %q", why)
		}
		marked := w.snap.markPartial(q, why)
		if got := marked.partial("week_max"); got != why {
			t.Fatalf("след до снимка не доехал: %+v", marked.Partial)
		}
	})

	t.Run("услышанное слово оговорку снимает", func(t *testing.T) {
		var w panelWaiter
		w.accept(snap, drawing)
		w.accept(snap, settled)
		w.accept(snap, settled)
		if why := w.gap(settled); why != "" {
			t.Fatalf("панель говорила знакомо, а снимок с оговоркой: %q", why)
		}
	})

	t.Run("слова панели идут раньше оговорки", func(t *testing.T) {
		var w panelWaiter
		v2251 := readFixture(t, "usage-panel-v2251.txt")
		w.accept(snap, v2251)
		if why := w.gap(v2251); !strings.Contains(why, "из его кеша") {
			t.Fatalf("точная причина заменена оговоркой: %q", why)
		}
	})
}

// TestPanelSettled: признак ожидания это слово панели, а не счёт секунд.
func TestPanelSettled(t *testing.T) {
	if panelSettled(readFixture(t, "usage-panel-partial.txt")) {
		t.Fatal("кадр со строкой Refreshing принят за досчитанный")
	}
	if panelSettled("   Loading usage data\u2026\n   Esc to cancel\n") {
		t.Fatal("кадр без цифр принят за досчитанный")
	}
	for _, name := range []string{"usage-panel-fable.txt", "usage-panel-v2251.txt"} {
		if !panelSettled(readFixture(t, name)) {
			t.Fatalf("досчитанная панель %s принята за недосчитанную", name)
		}
	}
}

// TestPanelNoBreakdown: неполный кадр называет себя неполным словами панели, и
// это отличимо от подписки, у которой дорогого бакета нет вовсе.
func TestPanelNoBreakdown(t *testing.T) {
	why := panelNoBreakdown(readFixture(t, "usage-panel-v2251.txt"))
	if !strings.Contains(why, "из его кеша") {
		t.Fatalf("причина неполноты не названа: %q", why)
	}
	if why := panelNoBreakdown(readFixture(t, "usage-panel-fable.txt")); why != "" {
		t.Fatalf("целая панель помечена неполной: %q", why)
	}
	if why := panelNoBreakdown(readFixture(t, "usage-panel-settled.txt")); why != "" {
		t.Fatalf("панель без дорогого бакета помечена неполной: %q", why)
	}
	if why := panelNoBreakdown("   Could not refresh usage data\n"); !strings.Contains(why, "не обновила") {
		t.Fatalf("отказ обновления не узнан: %q", why)
	}
}

// TestMarkPartial: пометка ложится на бакеты лестницы трат и только тогда,
// когда панель сама сказала, что разбивки не будет.
func TestMarkPartial(t *testing.T) {
	q := specAt(t, "")
	s, err := parseUsagePanel(q, readFixture(t, "usage-panel-v2251.txt"), testNow)
	if err != nil {
		t.Fatalf("панель не разобрана: %v", err)
	}
	marked := s.markPartial(q, panelNoBreakdown(readFixture(t, "usage-panel-v2251.txt")))
	if why := marked.partial("week_max"); !strings.Contains(why, "из его кеша") {
		t.Fatalf("week_max не помечен: %+v", marked.Partial)
	}
	if why := marked.partial("week_all"); why != "" {
		t.Fatalf("помечен бакет, который в снимке есть: %q", why)
	}
	if why := marked.partial("week_opus"); why != "" {
		t.Fatalf("помечен бакет вне лестницы трат: %q", why)
	}
	if len(s.markPartial(q, "").Partial) != 0 {
		t.Fatal("пометка легла без слов панели")
	}
}

func TestParseResetTime(t *testing.T) {
	cases := []struct {
		line string
		want time.Time
	}{
		{"Resets Tue Aug 4 at 10:00am", time.Date(2026, 8, 4, 10, 0, 0, 0, time.Local)},
		{"Resets Aug 4, 10:00 AM", time.Date(2026, 8, 4, 10, 0, 0, 0, time.Local)},
		{"Resets August 4 at 10:00", time.Date(2026, 8, 4, 10, 0, 0, 0, time.Local)},
		{"Resets Aug 4 at 7pm", time.Date(2026, 8, 4, 19, 0, 0, 0, time.Local)},
		{"Resets Aug 4 at 12am", time.Date(2026, 8, 4, 0, 0, 0, 0, time.Local)},
		{"Resets in 4d 19h", testNow.Add(4*24*time.Hour + 19*time.Hour)},
		{"Resets in 6 days", testNow.Add(6 * 24 * time.Hour)},
		{"Resets in 1h 43m", testNow.Add(time.Hour + 43*time.Minute)},
	}
	for _, c := range cases {
		got, err := parseResetTime(c.line, testNow)
		if err != nil {
			t.Fatalf("%q: %v", c.line, err)
		}
		if !got.Equal(c.want) {
			t.Fatalf("%q разобрано как %v, жду %v", c.line, got, c.want)
		}
	}
	for _, line := range []string{"Resets soon", "Resets", "Resets Aug"} {
		if _, err := parseResetTime(line, testNow); err == nil {
			t.Fatalf("%q: жду отказ, а не выдуманную дату", line)
		}
	}
}

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("на машине нет базы часовых поясов: %v", err)
	}
	return loc
}

// TestParseResetTimeZone: пояс в скобках считается явным указанием, а не
// украшением. Тест не зависит от пояса машины: сравниваются моменты, а не
// показания часов.
func TestParseResetTimeZone(t *testing.T) {
	la := mustLoad(t, "America/Los_Angeles")
	got, err := parseResetTime("Resets Tue Aug 4 at 10:00am (America/Los_Angeles)", testNow)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 8, 4, 10, 0, 0, 0, la)
	if !got.Equal(want) {
		t.Fatalf("сброс %v, жду %v", got, want)
	}
	// Незнакомая зона это не повод терять бакет: считаем местным временем.
	got, err = parseResetTime("Resets Tue Aug 4 at 10:00am (Nowhere/Middle_Of)", testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(time.Date(2026, 8, 4, 10, 0, 0, 0, time.Local)) {
		t.Fatalf("незнакомая зона разобрана как %v", got)
	}
}

// TestParseResetYearRollover: года панель не показывает, и на стыке лет он
// обязан достроиться следующим, а не текущим.
func TestParseResetYearRollover(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local)
	got, err := parseResetTime("Resets Jan 3 at 10:00am", now)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2027, 1, 3, 10, 0, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Fatalf("сброс %v, жду %v", got, want)
	}
}

// TestCmdQuotaRefreshIfStale: на этом режиме стоит хук старта сессии, и он
// зовётся на каждой сессии. Свежий снимок он трогать не должен, иначе клиент в
// tmux поднимался бы по десятку раз в день впустую.
func TestCmdQuotaRefreshIfStale(t *testing.T) {
	q := specAt(t, filepath.Join(t.TempDir(), ".devkit", "quota", "claude-code.local"))
	// Дом у стенда подставной (specAt), кеша клиента в нём нет, и за порогом
	// съёмщик уходит на панель. Пустой PATH обрывает эту дорогу сразу: иначе
	// стенд поднимал бы на машине разработчика настоящую сессию tmux с
	// настоящим клиентом и ждал её таймаутом.
	t.Setenv("PATH", t.TempDir())
	fresh := snapOf(freshAge, bucketAt("week_all", 40, halfWindow))
	if err := q.write(fresh); err != nil {
		t.Fatal(err)
	}
	out, _, err := cmdQuotaRefresh(context.Background(), q, testNow, true)
	if err != nil {
		t.Fatalf("свежий снимок не должен ронять refresh: %v", err)
	}
	if !strings.Contains(out, "не снимаем") {
		t.Fatalf("на свежем снимке refresh полез за панелью: %q", out)
	}
	// Порог живёт в agentctl, а не в хуке: за порогом тот же вызов уходит
	// снимать панель и упирается уже в окружение (tmux, claude), а не в возраст.
	stale := snapOf(snapshotMaxAge+time.Minute, bucketAt("week_all", 40, halfWindow))
	if err := q.write(stale); err != nil {
		t.Fatal(err)
	}
	out, _, err = cmdQuotaRefresh(context.Background(), q, testNow, true)
	if err == nil && strings.Contains(out, "не снимаем") {
		t.Fatalf("протухший снимок не пошёл на съём панели: %q", out)
	}
}

// Съёмщик проверяется подложными скриптами: живого инструмента с [quota] snap =
// "script" на машине нет, а контракт (stdin не даётся, окружение с именем
// харнеса и бюджетом, stdout это текст снимка, отказ это ненулевой код с
// причиной в stderr) от инструмента не зависит.
func scriptSpec(t *testing.T, body string) *quotaSpec {
	t.Helper()
	home := t.TempDir()
	q := specAt(t, filepath.Join(home, ".devkit", "quota", "sometool.local"))
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "snap"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join("snap", "sometool.sh")
	if err := os.WriteFile(filepath.Join(dir, script), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	q.Harness, q.Dir, q.Snap, q.Script = "sometool", dir, snapScript, script
	return q
}

func TestQuotaRefreshScript(t *testing.T) {
	snapText := "taken = " + at(testNow) + "\nweek_all = 40% сброс " + at(testNow.Add(halfWindow)) + "\n"

	t.Run("валидный вывод ложится в файл", func(t *testing.T) {
		q := scriptSpec(t, "#!/bin/sh\nprintf '%s' \""+snapText+"\"\n")
		out, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false)
		if err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if !strings.Contains(out, "week_all: потрачено 40%") {
			t.Fatalf("снятое не показано: %q", out)
		}
		s, err := q.read()
		if err != nil {
			t.Fatalf("снимок не прочитан: %v", err)
		}
		if b, ok := s.bucket("week_all"); !ok || b.Used != 0.4 {
			t.Fatalf("в файле не то, что напечатал съёмщик: %+v", s.Buckets)
		}
	})

	t.Run("окружение съёмщика", func(t *testing.T) {
		// Имя харнеса и бюджет съёмщик получает переменными: свой конфиг он не
		// читает, иначе машинный конфиг пришлось бы разбирать каждому скрипту.
		q := scriptSpec(t, "#!/bin/sh\n[ \"$DEVKIT_HARNESS\" = sometool ] || { echo \"чужое имя харнеса: $DEVKIT_HARNESS\" >&2; exit 1; }\n"+
			"printf 'taken = %s\\n' \""+at(testNow)+"\"\n"+
			"printf 'week_all = %s%% сброс %s\\n' \"$DEVKIT_QUOTA_BUDGET\" \""+at(testNow.Add(halfWindow))+"\"\n")
		q.BudgetBased, q.Budget = true, 20
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		data, err := os.ReadFile(q.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "week_all = 20%") {
			t.Fatalf("бюджет до съёмщика не доехал:\n%s", data)
		}
	})

	t.Run("каталог харнеса доезжает до съёмщика", func(t *testing.T) {
		// Токен подписки лежит в настройках клиента внутри каталога машинного
		// хозяйства, и съёмщик получает каталог переменной: своего пути к токену
		// у него нет, иначе машинный конфиг разбирал бы каждый скрипт сам.
		home := t.TempDir()
		q := scriptSpec(t, "#!/bin/sh\n[ \"$DEVKIT_HARNESS_HOME\" = \""+home+"\" ] || { echo \"каталог харнеса не доехал: $DEVKIT_HARNESS_HOME\" >&2; exit 1; }\n"+
			"printf '%s' \""+snapText+"\"\n")
		q.Home = home
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("refresh: %v", err)
		}
	})

	t.Run("бюджет не задан", func(t *testing.T) {
		q := scriptSpec(t, "#!/bin/sh\nprintf '%s' \""+snapText+"\"\n")
		q.BudgetBased = true
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "бюджета в машинном конфиге нет") {
			t.Fatalf("расход в деньгах без бюджета прошёл молча: %v", err)
		}
	})

	t.Run("мусор на stdout файл не трогает", func(t *testing.T) {
		q := scriptSpec(t, "#!/bin/sh\necho 'Traceback (most recent call last):'\n")
		before := seedSnapshot(t, q, snapText)
		_, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false)
		if err == nil || !strings.Contains(err.Error(), "не разобран") {
			t.Fatalf("мусор принят за снимок: %v", err)
		}
		sameFile(t, q.Path, before)
	})

	t.Run("вывод без обязательного бакета файл не трогает", func(t *testing.T) {
		q := scriptSpec(t, "#!/bin/sh\nprintf 'taken = %s\\n' \""+at(testNow)+"\"\n")
		before := seedSnapshot(t, q, snapText)
		_, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false)
		if err == nil || !strings.Contains(err.Error(), "нет обязательного бакета week_all") {
			t.Fatalf("снимок без общего бакета принят: %v", err)
		}
		sameFile(t, q.Path, before)
	})

	t.Run("вывод без момента снятия файл не трогает", func(t *testing.T) {
		// Снимок без taken читается, но вверх по нему корректор не двигает:
		// принять такой от съёмщика значит молча потерять половину его работы.
		q := scriptSpec(t, "#!/bin/sh\nprintf 'week_all = 40%% сброс %s\\n' \""+at(testNow.Add(halfWindow))+"\"\n")
		before := seedSnapshot(t, q, snapText)
		_, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false)
		if err == nil || !strings.Contains(err.Error(), "нет момента снятия") {
			t.Fatalf("снимок без момента снятия принят: %v", err)
		}
		sameFile(t, q.Path, before)
	})

	t.Run("ненулевой выход: причина видна, файл не тронут", func(t *testing.T) {
		q := scriptSpec(t, "#!/bin/sh\necho 'токен протух, обновить: sometool login' >&2\n"+
			"printf '%s'\nexit 3\n")
		before := seedSnapshot(t, q, snapText)
		_, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false)
		if err == nil {
			t.Fatal("отказ съёмщика прошёл как успех")
		}
		if !strings.Contains(err.Error(), "токен протух") {
			t.Fatalf("причина из stderr потерялась: %v", err)
		}
		sameFile(t, q.Path, before)
	})

	t.Run("stdin съёмщику не даётся", func(t *testing.T) {
		// При прямом запуске refresh скрипт получает пустой stdin.
		// Хук старта сессии отдельно перенаправляет свой stdin в /dev/null.
		q := scriptSpec(t, "#!/bin/sh\nif [ -n \"$(cat)\" ]; then echo 'мне дали stdin' >&2; exit 1; fi\n"+
			"printf '%s' \""+snapText+"\"\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("refresh: %v", err)
		}
	})

	t.Run("съёмщика нет на месте", func(t *testing.T) {
		q := scriptSpec(t, "#!/bin/sh\nexit 0\n")
		q.Script = filepath.Join("snap", "нет-такого.sh")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "снимок не тронут") {
			t.Fatalf("пропавший съёмщик прошёл молча: %v", err)
		}
	})
}

// TestGlmCodeSnapScript: съёмщик glm-code проверяется целиком, от settings.json
// до текста снимка. Живой z.ai не нужен: локальный сервер отвечает образцом,
// снятым с подписки живьём, и разбор едет по нему, а не по представлению о
// чужой разметке.
func TestGlmCodeSnapScript(t *testing.T) {
	const token = "подписной-токен"
	body := readFixture(t, "glm-quota.json")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/api/monitor/usage/quota/limit":
			http.NotFound(w, r)
		case r.Header.Get("Authorization") != "Bearer "+token:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	// Эндпоинт мониторинга чужой для API сообщений: base URL клиента кончается
	// на /api/anthropic, а съёмщик обязан дернуть origin, а не склеивать путь.
	settings := func(tok string) string {
		return `{"env": {"ANTHROPIC_BASE_URL": "` + srv.URL + `/api/anthropic", "ANTHROPIC_AUTH_TOKEN": "` + tok + `"}}`
	}
	quotaHome := func(t *testing.T, tok string) *quotaSpec {
		t.Helper()
		home := t.TempDir()
		writeFile(t, home, "settings.json", settings(tok))
		q := glmSpec(t, filepath.Join(t.TempDir(), "quota", "glm-code.local"))
		q.Home = home
		return q
	}

	t.Run("живой ответ ложится в снимок обеими шкалами", func(t *testing.T) {
		snap, err := snapByScript(context.Background(), quotaHome(t, token), testNow)
		if err != nil {
			t.Fatalf("съёмщик отказал: %v", err)
		}
		if len(snap.Warns) != 0 {
			t.Fatalf("вывод съёмщика не разобран начисто: %v", snap.Warns)
		}
		five, ok := snap.bucket("window5h_all")
		if !ok {
			t.Fatalf("пятичасового окна в снимке нет: %+v", snap.Buckets)
		}
		week, _ := snap.bucket("week_all")
		// Проценты берутся из сырых чисел, а не из поля percentage: панель z.ai
		// обрезает вниз (198 из 12000 это 1), снимок округляет до ближайшего.
		if five.Used != 0.02 || week.Used != 0.09 {
			t.Fatalf("проценты %.2f и %.2f, жду 0.02 и 0.09", five.Used, week.Used)
		}
	})

	t.Run("нетронутое окно с null вместо сброса ложится в снимок", func(t *testing.T) {
		// Пока из окна не потратили ни кредита, отсчёт до сброса не начат.
		// Поле при этом не всегда пропадает: живой ответ приезжал и с
		// "nextResetTime": null (случай выката), и обе формы читаются
		// одинаково, сбросом от длины окна.
		fresh := readFixture(t, "glm-quota-fresh-window.json")
		quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(fresh))
		}))
		defer quiet.Close()
		home := t.TempDir()
		writeFile(t, home, "settings.json",
			`{"env": {"ANTHROPIC_BASE_URL": "`+quiet.URL+`/api/anthropic", "ANTHROPIC_AUTH_TOKEN": "`+token+`"}}`)
		q := glmSpec(t, filepath.Join(t.TempDir(), "quota", "glm-code.local"))
		q.Home = home

		snap, err := snapByScript(context.Background(), q, testNow)
		if err != nil {
			t.Fatalf("нетронутое окно уронило весь снимок: %v", err)
		}
		five, ok := snap.bucket("window5h_all")
		if !ok {
			t.Fatalf("нетронутое окно выпало из снимка: %+v", snap.Buckets)
		}
		if five.Used != 0 {
			t.Errorf("у нетронутого окна расход %.2f, жду ноль", five.Used)
		}
		now := time.Now()
		if !five.Reset.After(now) || five.Reset.After(now.Add(6*time.Hour)) {
			t.Errorf("сброс нетронутого окна %v, жду примерно пять часов вперёд от %v", five.Reset, now)
		}
		// Соседнее окно при этом на месте со своим сбросом: null одного
		// поля не должен ронять весь снимок.
		week, ok := snap.bucket("week_all")
		if !ok || week.Reset.IsZero() {
			t.Errorf("недельное окно пострадало: %+v", snap.Buckets)
		}
	})

	t.Run("чужой токен это отказ, файл не тронут", func(t *testing.T) {
		q := quotaHome(t, "не-тот-токен")
		before := seedSnapshot(t, q, "taken = 2026-08-01T10:00\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "не прошёл") {
			t.Fatalf("отказ эндпоинта прошёл как снимок: %v", err)
		}
		sameFile(t, q.Path, before)
	})

	t.Run("незнакомое окно это отказ, а не догадка", func(t *testing.T) {
		// Разметка z.ai не контракт: сменились коды окон, съёмщик обязан
		// отказаться, потому что снимок с перепутанными окнами двигал бы
		// вердикты в обратную сторону.
		kept := body
		body = strings.Replace(kept, `"unit":3`, `"unit":9`, 1)
		defer func() { body = kept }()
		q := quotaHome(t, token)
		before := seedSnapshot(t, q, "taken = 2026-08-01T10:00\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "незнакомое окно") {
			t.Fatalf("незнакомая разметка принята за снимок: %v", err)
		}
		sameFile(t, q.Path, before)
	})

	t.Run("окно дважды это отказ, а не две строки", func(t *testing.T) {
		// Повторная запись того же окна молча дала бы вторую строку бакета,
		// и парсер снимка взял бы первую без единого предупреждения.
		kept := body
		body = strings.Replace(kept, `"unit":6,"number":1`, `"unit":3,"number":5`, 1)
		defer func() { body = kept }()
		q := quotaHome(t, token)
		before := seedSnapshot(t, q, "taken = 2026-08-01T10:00\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "дважды") {
			t.Fatalf("повтор окна принят за снимок: %v", err)
		}
		sameFile(t, q.Path, before)
	})

	// Нетронутому окну z.ai времени сброса не присылает вовсе: часы окна пускает
	// первая трата. Прежде этот штатный ответ уносил снимок целиком, и остаток
	// второй подписки застывал на сутки, а человек шёл смотреть его во второй
	// кабинет руками (живой случай пользователя).
	untouched := func(t *testing.T) func() {
		t.Helper()
		kept := body
		body = strings.Replace(kept, `"currentValue":198,"remaining":11801,"percentage":1,"nextResetTime":1787537529792`,
			`"currentValue":0,"remaining":12000,"percentage":0`, 1)
		if body == kept {
			t.Fatal("образец сменился, нетронутое окно из него не собирается")
		}
		return func() { body = kept }
	}

	t.Run("нетронутое окно снимок не уносит", func(t *testing.T) {
		defer untouched(t)()
		snap, err := snapByScript(context.Background(), quotaHome(t, token), testNow)
		if err != nil {
			t.Fatalf("окно без трат уронило снимок целиком: %v", err)
		}
		five, ok := snap.bucket("window5h_all")
		if !ok || five.Used != 0 {
			t.Fatalf("нетронутого окна в снимке нет: %+v", snap.Buckets)
		}
		if week, ok := snap.bucket("week_all"); !ok || week.Used != 0.09 {
			t.Fatalf("недельное окно уехало вместе с пятичасовым: %+v", snap.Buckets)
		}
		// Сброс считается от длины окна и от часов съёмщика: своих часов у
		// стенда тут нет, поэтому проверяется коридор, а не минута.
		now := time.Now()
		if !five.Reset.After(now) || five.Reset.After(now.Add(6*time.Hour)) {
			t.Fatalf("сброс нетронутого окна %v, жду примерно пять часов вперёд от %v", five.Reset, now)
		}
	})

	t.Run("потраченное окно без сброса это отказ", func(t *testing.T) {
		// Тратили, а сброса нет: подписка заговорила незнакомо, и считать дату
		// от длины окна больше не из чего.
		kept := body
		body = strings.Replace(kept, `,"nextResetTime":1787537529792`, "", 1)
		defer func() { body = kept }()
		q := quotaHome(t, token)
		before := seedSnapshot(t, q, "taken = 2026-08-01T10:00\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "window5h_all") {
			t.Fatalf("окно с тратами и без сброса разобралось молча: %v", err)
		}
		sameFile(t, q.Path, before)
	})
}

// TestRouteraiSnapScript гоняет съёмщик баланса routerai (DK-1272) на локальном
// сервере с ответом, снятым с сервиса живьём. Подписка платит с предоплаченного
// баланса, квотных окон у неё нет: съёмщик сам делит потраченное на бюджет из
// машинного слоя, и у бакета нет сброса.
func TestRouteraiSnapScript(t *testing.T) {
	const token = "подписной-токен"
	body := readFixture(t, "routerai-credits.json")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/api/v1/credits":
			http.NotFound(w, r)
		case r.Header.Get("Authorization") != "Bearer "+token:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	// Base URL профиля кончается на /api, эндпоинт баланса живёт под ним же:
	// съёмщик склеивает путь с base целиком, а не с голым хостом.
	settings := func(tok string) string {
		return `{"env": {"ANTHROPIC_BASE_URL": "` + srv.URL + `/api", "ANTHROPIC_AUTH_TOKEN": "` + tok + `"}}`
	}
	// Спец берётся из настоящего профиля репозитория, бюджет из машинного
	// слоя: копия здесь разъехалась бы с тем, по чему работает машина. Путь
	// снимка уезжает во временный каталог, как у glm-теста, иначе запись
	// прежнего снимка трогала бы настоящую машину.
	routeraiHome := func(t *testing.T, tok, budget string) *quotaSpec {
		t.Helper()
		home := t.TempDir()
		writeFile(t, home, "settings.json", settings(tok))
		machine := `default = "glm-code"
enabled = ["glm-code", "routerai"]

[routerai]
home = "` + home + `"
` + budget
		l, err := mergeLayers(filepath.Join(repoRoot(t), profileDirGroup, profileDirName),
			writeFile(t, t.TempDir(), "harness.local", machine), "")
		if err != nil {
			t.Fatalf("слои харнесов: %v", err)
		}
		q := quotaSpecOf(l, "routerai")
		if q == nil {
			t.Fatal("у routerai нет объявления квоты: профиль вернулся к пустой секции [quota]")
		}
		snapPath := filepath.Join(t.TempDir(), "quota", "routerai.local")
		q.Path, q.From = snapPath, snapPath
		return q
	}

	// История сэмплов баланса живёт в HOME съёмщика, а не рядом с временным
	// снимком: без изоляции прогон теста трогал бы машину разработчика.
	home := t.TempDir()
	t.Setenv("HOME", home)

	t.Run("живой ответ ложится в снимок долей бюджета", func(t *testing.T) {
		q := routeraiHome(t, token, "budget = 400\n")
		snap, err := snapByScript(context.Background(), q, testNow)
		if err != nil {
			t.Fatalf("съёмщик отказал: %v", err)
		}
		if len(snap.Warns) != 0 {
			t.Fatalf("вывод съёмщика не разобран начисто: %v", snap.Warns)
		}
		bal, ok := snap.bucket("balance_all")
		if !ok {
			t.Fatalf("бакета баланса в снимке нет: %+v", snap.Buckets)
		}
		// 269.5 потраченного из 400 это 67.375%, снимок округляет до ближайшего.
		if bal.Used != 0.67 {
			t.Fatalf("доля бюджета %.2f, жду 0.67", bal.Used)
		}
		if !bal.Reset.IsZero() {
			t.Fatalf("у бакета баланса появился сброс %v, а окна у подписки нет", bal.Reset)
		}
	})

	// Траты окном и остаток деньгами: у провайдера с оплатой с баланса нет
	// процентов подписки, и съёмщик пишет пары строк «N руб» сверх доли бюджета
	// для корректора. Окно считается по истории сэмплов в домашнем каталоге.
	// Эндпоинт отдаёт текущий баланс.
	t.Run("рублёвые строки окна и остатка", func(t *testing.T) {
		q := routeraiHome(t, token, "budget = 400\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("съёмщик отказал: %v", err)
		}
		// Истории нет, окно честно нулевое; остаток это сам баланс 130.5.
		file, err := os.ReadFile(q.Path)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"balance_all = 67%", "window5h_rub = 0 руб", "balance_rub = 131 руб"} {
			if !strings.Contains(string(file), want) {
				t.Fatalf("в снимке нет строки %q:\n%s", want, file)
			}
		}
		out, err := cmdQuota(q, testNow)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "window5h_rub: 0 руб") || !strings.Contains(out, "balance_rub: 131 руб") {
			t.Fatalf("печать снимка не назвала рублёвые строки:\n%s", out)
		}
	})

	t.Run("окно трат считается по истории сэмплов", func(t *testing.T) {
		// База окна шестичасовой давностью и свежий сэмпл внутри окна: съёмщик
		// держит одну базу и всё, что моложе пяти часов.
		old := time.Now().Add(-6 * time.Hour).Format("2006-01-02T15:04")
		mid := time.Now().Add(-2 * time.Hour).Format("2006-01-02T15:04")
		hist := filepath.Join(home, ".devkit", "quota", "routerai.history.local")
		if err := os.MkdirAll(filepath.Dir(hist), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(hist, []byte(old+" 350\n"+mid+" 200\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		q := routeraiHome(t, token, "budget = 400\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("съёмщик отказал: %v", err)
		}
		// Окно это база минус текущий баланс: 350 - 130.5 = 219.5, с округлением.
		file, err := os.ReadFile(q.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(file), "window5h_rub = 220 руб") {
			t.Fatalf("окно трат не сошлось с историей:\n%s", file)
		}
		kept, err := os.ReadFile(hist)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(strings.Fields(strings.TrimSpace(string(kept)))) / 2; n != 3 {
			t.Fatalf("в истории %d сэмплов, жду 3 (база и два свежих):\n%s", n, kept)
		}

		// Пополнение баланса выше базы не делает окно отрицательным.
		keptBody := body
		body = strings.Replace(keptBody, `"credits":130.5`, `"credits":420`, 1)
		defer func() { body = keptBody }()
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("съёмщик отказал: %v", err)
		}
		file, err = os.ReadFile(q.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(file), "window5h_rub = 0 руб") {
			t.Fatalf("пополнение ушло в минус по окну:\n%s", file)
		}
	})

	t.Run("чужой токен это отказ, файл не тронут", func(t *testing.T) {
		q := routeraiHome(t, "не-тот-токен", "budget = 400\n")
		before := seedSnapshot(t, q, "taken = 2026-08-01T10:00\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "не прошёл") {
			t.Fatalf("отказ эндпоинта прошёл как снимок: %v", err)
		}
		sameFile(t, q.Path, before)
	})

	t.Run("мусорный ответ это отказ, а не догадка", func(t *testing.T) {
		// Разметка сервиса не контракт: сменилось поле баланса, съёмщик обязан
		// отказаться, потому что снимок с придуманным остатком молча прятал бы
		// исчерпание подписки.
		kept := body
		body = strings.Replace(kept, `"credits":130.5`, `"balance":130.5`, 1)
		defer func() { body = kept }()
		q := routeraiHome(t, token, "budget = 400\n")
		before := seedSnapshot(t, q, "taken = 2026-08-01T10:00\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "не похож на баланс") {
			t.Fatalf("чужая разметка принята за снимок: %v", err)
		}
		sameFile(t, q.Path, before)
	})

	t.Run("край баланса клэмпится, а не уезжает за сотню", func(t *testing.T) {
		// Сервис держит минус за гранью нуля, а доплата сверх бюджета даёт
		// ноль потраченного: бакет обязан остаться в диапазоне 0-100, парсер
		// снимка большего не принимает.
		kept := body
		defer func() { body = kept }()
		for credits, want := range map[string]float64{`-12.5`: 1, `550`: 0} {
			body = strings.Replace(kept, `"credits":130.5`, `"credits":`+credits, 1)
			q := routeraiHome(t, token, "budget = 400\n")
			snap, err := snapByScript(context.Background(), q, testNow)
			if err != nil {
				t.Fatalf("баланс %s уронил съёмщик: %v", credits, err)
			}
			bal, _ := snap.bucket("balance_all")
			if bal.Used != want {
				t.Fatalf("баланс %s дал долю %.2f, жду %.2f", credits, bal.Used, want)
			}
		}
	})

	t.Run("без бюджета в машинном слое съёмщик не зовётся", func(t *testing.T) {
		q := routeraiHome(t, token, "")
		before := seedSnapshot(t, q, "taken = 2026-08-01T10:00\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "бюджета в машинном конфиге нет") {
			t.Fatalf("отсутствие бюджета прошло как снимок: %v", err)
		}
		sameFile(t, q.Path, before)
	})
}

// TestMimoSnapScript гоняет съёмщик Token Plan профиля mimo (DK-1304) на
// локальном сервере с ответом, снятым с кабинета платформы живьём. Эндпоинт
// использования открывается куками сессии кабинета, а не ключом модели, и тест
// кладёт куки переменной окружения съёмщика: перезапуска через secretctl в
// стенде нет, живое хранилище не трогается. Адрес кабинета и история сэмплов
// живут во временном HOME, как у съёмщика на машине.
func TestMimoSnapScript(t *testing.T) {
	body := readFixture(t, "mimo-tokenplan-usage.json")
	requests := 0
	var cookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/tokenPlan/usage":
			http.NotFound(w, r)
		case !strings.Contains(r.Header.Get("Cookie"), "api-platform_serviceToken="):
			w.WriteHeader(http.StatusUnauthorized)
		default:
			requests++
			cookie = r.Header.Get("Cookie")
			_, _ = w.Write([]byte(body))
		}
	}))
	defer srv.Close()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("mimo-cabinet-cookie", "api-platform_serviceToken=cabinet-session; userId=7")
	writeFile(t, filepath.Join(home, ".devkit"), "quota.local", "mimo-cabinet = "+srv.URL+"\n")

	// Спец из настоящего профиля репозитория, снимок во временный каталог:
	// копия профиля здесь разъехалась бы с тем, по чему работает машина.
	mimoHome := func(t *testing.T) *quotaSpec {
		t.Helper()
		q := quotaSpecOf(mimoLayers(t), "mimo")
		if q == nil {
			t.Fatal("у mimo нет объявления квоты: профиль вернулся к пустой секции [quota]")
		}
		snapPath := filepath.Join(t.TempDir(), "quota", "mimo.local")
		q.Path, q.From = snapPath, snapPath
		return q
	}

	t.Run("живой ответ ложится в снимок кредитами", func(t *testing.T) {
		q := mimoHome(t)
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("съёмщик отказал: %v", err)
		}
		file, err := os.ReadFile(q.Path)
		if err != nil {
			t.Fatal(err)
		}
		// Процент месячного пакета груб в самом ответе: съёмщик пересчитывает его
		// из израсходованного и лимита, 42.71 округляется в 43.
		for _, want := range []string{"month_plan = 43% сброс", "window5h_cred = 0 кред 0м",
			"balance_cred = 876543211 кред", "spent_cred = 653456789 кред"} {
			if !strings.Contains(string(file), want) {
				t.Fatalf("в снимке нет строки %q:\n%s", want, file)
			}
		}
		out, err := cmdQuota(q, testNow)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "window5h_cred: 0 кред 0м") {
			t.Fatalf("печать снимка не назвала кредовые строки:\n%s", out)
		}
		// Куки уходят заголовком одного запроса: серия подряд ловится платформой
		// ответом 429, и съёмщик не долбит эндпоинт.
		if requests != 1 {
			t.Fatalf("съёмщик сходил в эндпоинт %d раз, жду один", requests)
		}
		if !strings.Contains(cookie, "userId=7") {
			t.Fatalf("куки сессии не дошли до эндпоинта: %q", cookie)
		}
	})

	t.Run("окно трат считается от базового сэмпла истории", func(t *testing.T) {
		old := time.Now().Add(-6 * time.Hour).Format("2006-01-02T15:04")
		mid := time.Now().Add(-2 * time.Hour).Format("2006-01-02T15:04")
		hist := filepath.Join(home, ".devkit", "quota", "mimo.history.local")
		if err := os.WriteFile(hist, []byte(old+" 600000000\n"+mid+" 640000000\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		q := mimoHome(t)
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("съёмщик отказал: %v", err)
		}
		file, err := os.ReadFile(q.Path)
		if err != nil {
			t.Fatal(err)
		}
		// Окно это израсходованное минус базовый сэмпл, 653456789 - 600000000, и
		// размер окна снят с базы: целых пять часов.
		if !strings.Contains(string(file), "window5h_cred = 53456789 кред 5ч") {
			t.Fatalf("окно трат не сошлось с историей:\n%s", file)
		}
		kept, err := os.ReadFile(hist)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(strings.Fields(strings.TrimSpace(string(kept)))) / 2; n != 3 {
			t.Fatalf("в истории %d сэмплов, жду 3 (база и два свежих):\n%s", n, kept)
		}

		// Принесённые кредиты тратой не считаются: окно ждёт следующего расхода.
		keptBody := body
		body = strings.Replace(keptBody, `"used":653456789`, `"used":590000000`, 1)
		defer func() { body = keptBody }()
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("съёмщик отказал: %v", err)
		}
		file, err = os.ReadFile(q.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(file), "window5h_cred = 0 кред") {
			t.Fatalf("принесённые кредиты ушли в минус по окну:\n%s", file)
		}
	})

	t.Run("истёкшая сессия отказывает словами, файл не тронут", func(t *testing.T) {
		expired := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer expired.Close()
		writeFile(t, filepath.Join(home, ".devkit"), "quota.local", "mimo-cabinet = "+expired.URL+"\n")
		q := mimoHome(t)
		before := seedSnapshot(t, q, "taken = 2026-08-01T10:00\n")
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err == nil ||
			!strings.Contains(err.Error(), "сессия кабинета истекла") {
			t.Fatalf("истёкшая сессия прошла как снимок: %v", err)
		}
		sameFile(t, q.Path, before)
	})
}

// seedSnapshot кладёт прежний снимок и возвращает его содержимое: отказ съёмщика
// обязан оставить файл ровно таким, каким он был.
func seedSnapshot(t *testing.T, q *quotaSpec, text string) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(q.Path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(q.Path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return []byte(text)
}

func sameFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("прежний снимок пропал: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("снимок тронут отказавшим съёмщиком:\n%s", got)
	}
	dir := filepath.Dir(path)
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 {
		t.Fatalf("в %s остался мусор от записи: %v", dir, ents)
	}
}

// Панель клиента 2.1.251: недельный бакет на месте, а разбивки по моделям на
// экране нет, её клиент подтягивает отдельно и в этом кадре не дождался.
func TestParseUsagePanelV2251(t *testing.T) {
	s, err := parseUsagePanel(specAt(t, ""), readFixture(t, "usage-panel-v2251.txt"), testNow)
	if err != nil {
		t.Fatalf("панель не разобрана: %v", err)
	}
	if len(s.Buckets) != 1 {
		t.Fatalf("бакетов %d, ждали один: %+v", len(s.Buckets), s.Buckets)
	}
	b := s.Buckets[0]
	if b.Name != "week_all" || b.Used != 0.61 {
		t.Fatalf("бакет разобран неверно: %+v", b)
	}
	if got := b.Reset.Format("2006-01-02T15:04"); got != "2026-08-31T15:00" {
		t.Fatalf("сброс %s, ждали 2026-08-31T15:00", got)
	}
}

// Отказ съёмщика показывают человеку, и по нему должно быть видно, что делать.
func TestPanelFailure(t *testing.T) {
	snapPath := filepath.Join(t.TempDir(), "claude-code.local")
	framePath := filepath.Join(filepath.Dir(snapPath), "claude-code.pane.txt")

	t.Run("верх панели уехал за край окна", func(t *testing.T) {
		pane := readFixture(t, "usage-panel-cropped.txt")
		q := specAt(t, snapPath)
		_, err := parseUsagePanel(q, pane, testNow)
		if err == nil {
			t.Fatal("срезанная панель разобралась, тест бесполезен")
		}
		msg := panelFailure(q, pane, err, usagePanelTimeout).Error()
		for _, want := range []string{"week_all", "не поместился в окно", framePath, "Снимок не тронут"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("в отказе нет %q: %s", want, msg)
			}
		}
		frame, ferr := os.ReadFile(framePath)
		if ferr != nil {
			t.Fatalf("кадр панели не сохранён: %v", ferr)
		}
		if !strings.Contains(string(frame), "your limits usage") {
			t.Fatalf("в кадре не тот экран: %.80s", frame)
		}
	})

	t.Run("клиент упёрся в частоту обращений", func(t *testing.T) {
		pane := readFixture(t, "usage-panel-ratelimit.txt")
		msg := panelFailure(specAt(t, snapPath), pane, nil, usagePanelTimeout).Error()
		if !strings.Contains(msg, "частоту обращений") {
			t.Fatalf("отказ не называет причину: %s", msg)
		}
		if !strings.Contains(msg, framePath) {
			t.Fatalf("отказ не ведёт к кадру панели: %s", msg)
		}
	})

	t.Run("целая панель за отказ клиента не считается", func(t *testing.T) {
		// Про частоту обращений панель пишет и внутри рабочего экрана, когда не
		// дождалась одной только разбивки по моделям.
		if why := panelBlocked(readFixture(t, "usage-panel-v2251.txt")); why != "" {
			t.Fatalf("рабочая панель принята за отказ: %s", why)
		}
	})

	t.Run("панель с цифрами прошлого раза в снимок не идёт", func(t *testing.T) {
		// Кадр настоящий: клиент 2.1.251 с недоступной сетью нарисовал бакеты
		// из своей памяти и подписал их возрастом. Разбивка по моделям в кадре
		// есть, и тем опаснее записать его снимком: свежий момент снятия над
		// цифрами получасовой давности это молчащая ложь, а прежний снимок
		// хотя бы честно показывает свой возраст.
		pane := readFixture(t, "usage-panel-laststale.txt")
		if !strings.Contains(pane, "Current week (Fable)") {
			t.Fatal("в образце нет разбивки по моделям, случай не тот")
		}
		why := panelBlocked(pane)
		if !strings.Contains(why, "прошлого раза") {
			t.Fatalf("панель с прошлыми цифрами принята за рабочую: %q", why)
		}
		if panelBlocked(readFixture(t, "usage-panel-v2251.txt")) != "" {
			t.Fatal("свежая панель без разбивки принята за панель с прошлыми цифрами")
		}
	})

	t.Run("панель не открылась вовсе: версии причины, а не одна установленная", func(t *testing.T) {
		// DK-457: тот же симптом даёт и смена разметки, и медленная отрисовка,
		// и перехвативший экран, и недолетевший Enter. Отказ не вправе называть
		// один из них фактом, разбор по кадру выбирает между версиями сам.
		msg := panelFailure(specAt(t, snapPath), readFixture(t, "pane-ready.txt"), nil, usagePanelTimeout).Error()
		for _, want := range []string{"версий несколько", "разметка", "отрисовка", "перехватило", "Enter"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("в отказе нет версии %q: %s", want, msg)
			}
		}
		if strings.Contains(msg, "не поместился в окно") {
			t.Fatalf("отказ выдумал срезанный верх: %s", msg)
		}
	})

	t.Run("кадру некуда лечь: отказ виден, а не проглочен", func(t *testing.T) {
		// DK-457: месту следа тоже нужен видимый исход. Путь строится под
		// файлом, а не каталогом, MkdirAll отказывает по-настоящему, и это не
		// платформенная удача с правами доступа.
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("не каталог"), 0o644); err != nil {
			t.Fatal(err)
		}
		q := specAt(t, filepath.Join(blocker, "sub", "claude-code.local"))
		msg := panelFailure(q, readFixture(t, "pane-ready.txt"), nil, usagePanelTimeout).Error()
		if !strings.Contains(msg, "Кадр панели сохранить не удалось") {
			t.Fatalf("отказ сохранить кадр прошёл молча: %s", msg)
		}
		if !strings.Contains(msg, "Снимок не тронут") {
			t.Fatalf("отказ потерял хвост про снимок: %s", msg)
		}
	})

	t.Run("целая панель за срезанную не считается", func(t *testing.T) {
		if panelCropped(readFixture(t, "usage-panel-v2251.txt")) {
			t.Fatal("целая панель принята за срезанную")
		}
	})
}

// Окно съёмщика должно вмещать панель целиком: на шестидесяти строках недельный
// бакет уезжал выше видимой части, и снимок переставал вставать.
func TestUsagePaneRows(t *testing.T) {
	panel := strings.Count(readFixture(t, "usage-panel-v2251.txt"), "\n")
	if usagePaneRows < panel*2 {
		t.Fatalf("окно съёмщика %d строк при панели в %d, запаса на рост нет", usagePaneRows, panel)
	}
}

// TestQuotaRefreshKeepsNewer: источник расхода бывает откатным, и снятое иногда
// старше того, что уже лежит на диске. Записать такое значит откатить экран
// человека назад по времени и по процентам, а поводом объявить дашборд.
func TestQuotaRefreshKeepsNewer(t *testing.T) {
	older := testNow.Add(-2 * time.Hour)
	snapText := func(taken time.Time, pct int) string {
		return "#!/bin/sh\nprintf 'taken = %s\\nweek_all = " + strconv.Itoa(pct) + "%% сброс %s\\n' \"" +
			at(taken) + "\" \"" + at(testNow.Add(halfWindow)) + "\"\n"
	}

	t.Run("снятое старше лежащего в файл не идёт", func(t *testing.T) {
		q := scriptSpec(t, snapText(older, 79))
		if err := q.write(snapOf(0, bucketAt("week_all", 82, halfWindow))); err != nil {
			t.Fatalf("прежний снимок не лёг: %v", err)
		}
		out, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false)
		if err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if !strings.Contains(out, "откатился назад") {
			t.Fatalf("пропуск записи прошёл молча: %q", out)
		}
		s, err := q.read()
		if err != nil {
			t.Fatalf("снимок не прочитан: %v", err)
		}
		if b, _ := s.bucket("week_all"); b.Used != 0.82 {
			t.Fatalf("свежие цифры затёрты старыми: %+v", s.Buckets)
		}
		if !s.Taken.Equal(testNow) {
			t.Fatalf("момент снятия %v, жду прежний %v", s.Taken, testNow)
		}
	})

	t.Run("снятое свежее лежащего файл переписывает", func(t *testing.T) {
		q := scriptSpec(t, snapText(testNow, 79))
		if err := q.write(snapOf(2*time.Hour, bucketAt("week_all", 82, halfWindow))); err != nil {
			t.Fatalf("прежний снимок не лёг: %v", err)
		}
		out, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false)
		if err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if strings.Contains(out, "откатился назад") {
			t.Fatalf("свежее снятое приняли за откат: %q", out)
		}
		s, err := q.read()
		if err != nil {
			t.Fatalf("снимок не прочитан: %v", err)
		}
		if b, _ := s.bucket("week_all"); b.Used != 0.79 {
			t.Fatalf("свежее снятое в файл не легло: %+v", s.Buckets)
		}
	})

	t.Run("снимок из будущего обновление не запирает", func(t *testing.T) {
		// Метка будущего снимка может быть следствием расхождения часов.
		// Такой снимок заменяется, даже если его метка новее полученной.
		q := scriptSpec(t, snapText(testNow, 79))
		if err := q.write(snapOf(-3*time.Hour, bucketAt("week_all", 82, halfWindow))); err != nil {
			t.Fatalf("прежний снимок не лёг: %v", err)
		}
		if _, _, err := cmdQuotaRefresh(context.Background(), q, testNow, false); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		s, err := q.read()
		if err != nil {
			t.Fatalf("снимок не прочитан: %v", err)
		}
		if b, _ := s.bucket("week_all"); b.Used != 0.79 {
			t.Fatalf("снимок из будущего запер обновление: %+v", s.Buckets)
		}
	})
}

// TestSnapUsagePanelRetriesRateLimit: эндпоинт расхода общий на все живые
// сессии машины, и отказ по частоте обращений ловится легко. Панель предлагает
// пережать его на месте («r to retry»), а съёмщик уходил с первого раза, и
// человек оставался с застывшим экраном (живой случай пользователя). Стенд
// поднимает настоящую сессию tmux с подложным клиентом: разговор идёт клавишами
// через терминал, и проверять его иначе как терминалом нечем.
func TestSnapUsagePanelRetriesRateLimit(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux в PATH нет, панель снимать нечем")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 в PATH нет, подложного клиента поднять нечем")
	}
	bin := t.TempDir()
	screens := map[string]string{
		"ready": readFixture(t, "pane-ready.txt"),
		"rate":  readFixture(t, "usage-panel-ratelimit.txt"),
		"panel": readFixture(t, "usage-panel-v2251.txt"),
	}
	for name, text := range screens {
		if err := os.WriteFile(filepath.Join(bin, name+".screen"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	client := "#!/usr/bin/env python3\n" + `
import sys, termios, tty, pathlib

here = pathlib.Path(__file__).parent


def draw(name):
    sys.stdout.write("\x1b[2J\x1b[H" + (here / (name + ".screen")).read_text())
    sys.stdout.flush()


tty.setcbreak(sys.stdin.fileno())
draw("ready")
state, typed = "ready", ""
while True:
    c = sys.stdin.read(1)
    if not c:
        break
    if state == "ready":
        # Эхо набранного рисует сам клиент: cbreak его отключает, а съёмщик ждёт
        # набранное на экране, прежде чем отправить Enter.
        sys.stdout.write(c)
        sys.stdout.flush()
        typed += c
        if c in "\r\n" and "/usage" in typed:
            draw("rate")
            state = "blocked"
    elif state == "blocked" and c == "r":
        draw("panel")
        state = "panel"
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(client), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	q := specAt(t, filepath.Join(t.TempDir(), "quota.local"))
	s, err := snapUsagePanel(context.Background(), q, testNow)
	if err != nil {
		t.Fatalf("съёмщик ушёл с отказа по частоте обращений, не пережав его: %v", err)
	}
	if _, ok := s.bucket("week_all"); !ok {
		t.Fatalf("после повтора панель разобралась не до бакетов: %+v", s.Buckets)
	}
}

func TestUsagePanelRetryReport(t *testing.T) {
	t.Run("один кадр", func(t *testing.T) { testPanelRetryReport(t, false) })
	t.Run("ошибка отправки повтора", func(t *testing.T) { testPanelRetryReport(t, true) })
}

func testPanelRetryReport(t *testing.T, failRetry bool) {
	t.Helper()
	bin := t.TempDir()
	q := specAt(t, filepath.Join(t.TempDir(), "quota.local"))
	initial := "taken = " + at(testNow) + "\nweek_all = 12%\n"
	writeFile(t, filepath.Dir(q.Path), filepath.Base(q.Path), initial)
	writeFile(t, bin, "ready", readFixture(t, "pane-ready.txt"))
	for name, body := range map[string]string{
		"claude": "#!/bin/sh\nexit 0\n",
		"tmux": `#!/bin/sh
case "$1" in
  send-keys)
    for key do
      case "$key" in
        -l) : > "$PANEL_TEST_DIR/typed";;
        Enter) : > "$PANEL_TEST_DIR/entered";;
        r)
          : > "$PANEL_TEST_DIR/retried"
          if [ "$PANEL_TEST_RETRY_FAIL" = 1 ]; then
            echo 'tmux target disappeared' >&2
            exit 9
          fi;;
      esac
    done;;
  capture-pane)
    if [ -f "$PANEL_TEST_DIR/retried" ]; then
      echo 'Showing last-known usage'
    elif [ ! -f "$PANEL_TEST_DIR/entered" ]; then
      cat "$PANEL_TEST_DIR/ready"
      if [ -f "$PANEL_TEST_DIR/typed" ]; then echo /usage; fi
    elif [ "$PANEL_TEST_RETRY_FAIL" = 1 ] || [ ! -f "$PANEL_TEST_DIR/rate-shown" ]; then
      : > "$PANEL_TEST_DIR/rate-shown"
      echo 'Usage endpoint is rate limited'
    else
      : > "$PANEL_TEST_DIR/capture-blocked"
      exec sleep 15
    fi;;
esac
`,
	} {
		p := writeFile(t, bin, name, body)
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("PANEL_TEST_DIR", bin)
	if failRetry {
		t.Setenv("PANEL_TEST_RETRY_FAIL", "1")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	_, err := snapUsagePanelWithin(ctx, q, testNow, 2*time.Second)
	if failRetry {
		const stage = "не удалось повторить запрос панели /usage"
		diagnostic, ok := errors.AsType[*quotaCaptureError](err)
		if !ok || diagnostic.reason != stage || !strings.Contains(err.Error(), "tmux target disappeared") {
			t.Errorf("ждали этап отказа и вывод tmux: %v", err)
		}
		if _, err := os.Stat(filepath.Join(bin, "retried")); err != nil {
			t.Errorf("подтверждённый отказ не вызвал попытку повтора: %v", err)
		}
	} else {
		if err == nil || !strings.Contains(err.Error(), "истёк срок чтения данных") || ctx.Err() != nil {
			t.Errorf("ждали истечения срока этапа чтения: %v, тик: %v", err, ctx.Err())
		}
		if _, err := os.Stat(filepath.Join(bin, "capture-blocked")); err != nil {
			t.Errorf("второй захват не начался: %v", err)
		}
		if _, err := os.Stat(filepath.Join(bin, "retried")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("по одному отказному кадру отправлен повтор: %v", err)
		}
	}
	got, err := os.ReadFile(q.Path)
	if err != nil || string(got) != initial {
		t.Fatalf("прежний снимок изменился: %q, %v", got, err)
	}
}

func TestUsagePanelWaitReportsCancellationAndTimeout(t *testing.T) {
	for _, test := range []struct {
		name, phase, want string
		cancel            bool
	}{
		{"отмена ввода", "ready", "ожидание строки ввода панели отменено", true},
		{"отмена эха", "echo", "ожидание эха команды /usage отменено", true},
		{"истечение срока ввода", "ready", "не отрисовал строку ввода за", false},
		{"истечение срока эха", "echo", "не принял набранное /usage за", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			bin := t.TempDir()
			q := specAt(t, filepath.Join(t.TempDir(), "quota.local"))
			initial := "taken = " + at(testNow) + "\nweek_all = 12%\n"
			writeFile(t, filepath.Dir(q.Path), filepath.Base(q.Path), initial)
			writeFile(t, bin, "ready", readFixture(t, "pane-ready.txt"))
			for name, body := range map[string]string{
				"claude": "#!/bin/sh\nexit 0\n",
				"tmux": `#!/bin/sh
case "$1" in
  send-keys) : > "$PANEL_TEST_DIR/typed";;
  capture-pane)
    if [ "$PANEL_TEST_PHASE" = echo ] && [ ! -f "$PANEL_TEST_DIR/typed" ]; then
      cat "$PANEL_TEST_DIR/ready"
    else
      : > "$PANEL_TEST_DIR/waiting"
    fi;;
esac
`,
			} {
				p := writeFile(t, bin, name, body)
				if err := os.Chmod(p, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
			t.Setenv("PANEL_TEST_DIR", bin)
			t.Setenv("PANEL_TEST_PHASE", test.phase)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, _, err := cmdQuotaRefresh(ctx, q, testNow, false)
				result <- err
			}()
			if test.cancel {
				ticker := time.NewTicker(10 * time.Millisecond)
				defer ticker.Stop()
				watchdog := time.NewTimer(10 * time.Second)
				defer watchdog.Stop()
			waiting:
				for {
					select {
					case <-ticker.C:
						if _, err := os.Stat(filepath.Join(bin, "waiting")); err == nil {
							cancel()
							break waiting
						}
					case err := <-result:
						t.Fatalf("ожидание закончилось до команды отмены: %v", err)
					case <-watchdog.C:
						t.Fatal("панель не сообщила о начале ожидания")
					}
				}
			}
			select {
			case err := <-result:
				if err == nil || !strings.Contains(err.Error(), test.want) || errors.Is(err, context.Canceled) != test.cancel {
					t.Errorf("ошибка ожидания: %v, ждали %q", err, test.want)
				}
				if test.cancel && err != nil && strings.Count(err.Error(), context.Canceled.Error()) != 1 {
					t.Errorf("причина отмены должна встретиться один раз: %v", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("ожидание панели не закончилось")
			}
			got, err := os.ReadFile(q.Path)
			if err != nil || string(got) != initial {
				t.Fatalf("прежний снимок изменился: %q, %v", got, err)
			}
		})
	}
}

func TestWaitPaneStopsBlockedCapture(t *testing.T) {
	bin := t.TempDir()
	tmux := writeFile(t, bin, "tmux", `#!/bin/sh
: > "$PANEL_TEST_DIR/capture-started"
exec sleep 15
`)
	if err := os.Chmod(tmux, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("PANEL_TEST_DIR", bin)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := waitPane(ctx, "test", time.Second, func(string) bool { return false })
	if _, startedErr := os.Stat(filepath.Join(bin, "capture-started")); startedErr != nil {
		t.Fatalf("захват кадра не начался: %v", startedErr)
	}
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("ждали истечения срока этапа при действующем сроке тика: %v, тик: %v", err, ctx.Err())
	}
}

// TestQuotaRefreshAllKept: съём без ошибки, после которого свежего снимка на
// диске нет, идёт разрядом «оставлено», а не «снято» (замечание 2 приёмки
// DK-633). Живой случай: панель не далась, в файл поехал протухший кеш, сторож
// отката оставил цифры прежними, а тик отчитался «снято 2, отказов 0» и
// успокоился, хотя снимок протух по-прежнему и его надо переснимать.
func TestQuotaRefreshAllKept(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	t.Run("протухший источник это оставлено", func(t *testing.T) {
		stale := "taken = " + at(testNow.Add(-2*time.Hour)) +
			"\nweek_all = 40% сброс " + at(testNow.Add(halfWindow)) + "\n"
		q := scriptSpec(t, "#!/bin/sh\nprintf '%s' \""+stale+"\"\n")
		out, err := cmdQuotaRefreshAll(context.Background(), []*quotaSpec{q}, testNow, false, false)
		if err != nil {
			t.Fatalf("оставленный исход не отказ: %v", err)
		}
		for _, part := range []string{"снято 0", "оставлено 1", "отказов 0",
			"снимок не посвежел", "повторён следующим тиком"} {
			if !strings.Contains(out, part) {
				t.Fatalf("в счёте исходов нет %q:\n%s", part, out)
			}
		}
	})

	t.Run("оставленный сторожем отката диск тоже оставлено", func(t *testing.T) {
		older := "taken = " + at(testNow.Add(-3*time.Hour)) +
			"\nweek_all = 40% сброс " + at(testNow.Add(halfWindow)) + "\n"
		q := scriptSpec(t, "#!/bin/sh\nprintf '%s' \""+older+"\"\n")
		disk := "taken = " + at(testNow.Add(-time.Hour)) +
			"\nweek_all = 41% сброс " + at(testNow.Add(halfWindow)) + "\n"
		if err := os.MkdirAll(filepath.Dir(q.Path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(q.Path, []byte(disk), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := cmdQuotaRefreshAll(context.Background(), []*quotaSpec{q}, testNow, false, false)
		if err != nil {
			t.Fatalf("оставленный исход не отказ: %v", err)
		}
		if !strings.Contains(out, "оставлено 1") || !strings.Contains(out, "снято 0") {
			t.Fatalf("исход сторожа отката сошёл за снятый:\n%s", out)
		}
		data, err := os.ReadFile(q.Path)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != disk {
			t.Fatalf("сторож отката не удержал диск:\n%s", data)
		}
	})

	t.Run("свежий источник это по-прежнему снято", func(t *testing.T) {
		fresh := "taken = " + at(testNow) +
			"\nweek_all = 40% сброс " + at(testNow.Add(halfWindow)) + "\n"
		q := scriptSpec(t, "#!/bin/sh\nprintf '%s' \""+fresh+"\"\n")
		out, err := cmdQuotaRefreshAll(context.Background(), []*quotaSpec{q}, testNow, false, false)
		if err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if !strings.Contains(out, "снято 1") || !strings.Contains(out, "оставлено 0") {
			t.Fatalf("свежий съём перестал считаться снятым:\n%s", out)
		}
	})
}

func TestQuotaRefreshAllDashboardKeepsFreshnessThreshold(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tick := testNow.Add(10 * time.Minute)
	codex := scriptSpec(t, "#!/bin/sh\nprintf '%s\\n' 'taken = "+at(tick)+"' 'week_all = 24%'\n")
	codex.Harness = "codex"
	other := scriptSpec(t, "#!/bin/sh\nexit 1\n")
	initial := "taken = " + at(testNow) + "\nweek_all = 12%\n"
	seedSnapshot(t, codex, initial)
	otherBefore := seedSnapshot(t, other, initial)
	specs := []*quotaSpec{codex, other}

	if _, err := cmdQuotaRefreshAll(context.Background(), specs, tick, true, false); err != nil {
		t.Fatal(err)
	}
	sameFile(t, codex.Path, []byte(initial))

	out, err := cmdQuotaRefreshAll(context.Background(), specs, tick, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "снято 1, свежих 1") {
		t.Fatalf("на тике ожидали один новый снимок Codex: %s", out)
	}
	snap, err := codex.read()
	if err != nil {
		t.Fatal(err)
	}
	week, ok := snap.bucket("week_all")
	if !snap.Taken.Equal(tick) || !ok || week.Used != 0.24 {
		t.Fatalf("снимок Codex после тика: %+v", snap)
	}
	sameFile(t, other.Path, otherBefore)
	if !snap.fresh(tick.Add(30 * time.Minute)) {
		t.Fatal("снимок Codex должен быть пригоден для подбора модели через полчаса")
	}
}

func TestQuotaRefreshAllDashboardWithBusyOrdinaryLock(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		lock := refreshLockPath()
		if !takeRefreshLock(lock, time.Now()) {
			t.Fatal("не удалось занять замок стенда")
		}
		tick := time.Now()
		updated := "taken = " + at(tick) + "\nweek_all = 24%\n"
		codex := scriptSpec(t, "#!/bin/sh\nprintf '%s' '"+updated+"'\n")
		codex.Harness = "codex"
		seedSnapshot(t, codex, "taken = "+at(tick.Add(-10*time.Minute))+"\nweek_all = 12%\n")
		other := scriptSpec(t, "#!/bin/sh\nexit 1\n")
		otherBefore := seedSnapshot(t, other, "taken = "+at(tick.Add(-2*time.Hour))+"\nweek_all = 16%\n")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := cmdQuotaRefreshAll(ctx, []*quotaSpec{other, codex}, tick, true, true)
			done <- err
		}()
		synctest.Wait()
		sameFile(t, codex.Path, []byte(updated))
		sameFile(t, other.Path, otherBefore)
		time.Sleep(125 * time.Second)
		synctest.Wait()
		var err error
		select {
		case err = <-done:
		default:
			t.Fatal("тик не завершил ожидание общего замка")
		}
		if err == nil || !strings.Contains(err.Error(), "остальные подписки: не удалось получить замок съёма квоты") ||
			!strings.Contains(err.Error(), "снято 1, свежих 0, оставлено 0, отказов 1") {
			t.Fatalf("тик должен записать Codex и сообщить, чего ждала остальная квота: %v", err)
		}
		if err := os.Remove(lock); err != nil {
			t.Fatalf("тик снял замок соседнего съёмщика: %v", err)
		}
	})
}

func TestQuotaRefreshWaitsForCodexLock(t *testing.T) {
	tick := func(ctx context.Context, q *quotaSpec) error {
		_, err := cmdQuotaRefreshAll(ctx, []*quotaSpec{q}, time.Now(), true, true)
		return err
	}
	manual := func(ctx context.Context, q *quotaSpec) error {
		_, _, err := cmdQuotaRefresh(ctx, q, time.Now(), false)
		return err
	}
	for _, scenario := range []struct {
		name   string
		run    func(context.Context, *quotaSpec) error
		cancel bool
		wait   time.Duration
		want   string
	}{
		{name: "тот же тик после освобождения", run: tick, wait: time.Minute},
		{name: "зависший владелец", run: tick, wait: 125 * time.Second, want: "не удалось получить замок съёма Codex за 2m0s"},
		{name: "отмена ручного съёма", run: manual, wait: time.Minute, cancel: true, want: context.Canceled.Error()},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			dir := filepath.Join(home, ".devkit")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			lock, err := os.OpenFile(filepath.Join(dir, "quota-refresh-codex.lock"), os.O_RDWR|os.O_CREATE, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				tick := time.Now()
				updated := "taken = " + at(tick) + "\nweek_all = 24%\n"
				q := scriptSpec(t, "#!/bin/sh\nprintf '%s' '"+updated+"'\n")
				q.Harness = "codex"
				initial := seedSnapshot(t, q, "taken = "+at(tick.Add(-10*time.Minute))+"\nweek_all = 12%\n")
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				done := make(chan error, 1)
				go func() {
					done <- scenario.run(ctx, q)
				}()
				time.Sleep(scenario.wait)
				synctest.Wait()
				sameFile(t, q.Path, initial)
				switch {
				case scenario.cancel:
					cancel()
				case scenario.want == "":
					if err := lock.Close(); err != nil {
						t.Fatal(err)
					}
				}
				var err error
				if scenario.want != "" && !scenario.cancel {
					select {
					case err = <-done:
					default:
						t.Fatal("тик не завершил ожидание замка Codex")
					}
				} else {
					err = <-done
				}
				if scenario.want != "" {
					if err == nil || !strings.Contains(err.Error(), scenario.want) {
						t.Fatalf("ожидали %q, получили %v", scenario.want, err)
					}
					sameFile(t, q.Path, initial)
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				sameFile(t, q.Path, []byte(updated))
			})
		})
	}
}

// TestPanelDir: клиент для съёма панели поднимается в каталоге, которому он
// уже доверяет, иначе вместо панели встаёт вопрос про доверие. Живой случай
// DK-633: тик сторожка живёт под launchd с рабочим каталогом «/», клиент
// каталогу не доверял, панель не давалась никогда, и снимок бесконечно падал
// на протухший кеш.
func TestPanelDir(t *testing.T) {
	home := t.TempDir()
	trusted := t.TempDir()
	gone := filepath.Join(home, "снесённый")
	service := filepath.Join(home, clientdir.Base, clientdir.Name)
	q := specAt(t, filepath.Join(home, ".devkit", "quota", "claude-code.local"))
	q.Home = home

	t.Run("без файла клиента берётся служебный каталог", func(t *testing.T) {
		dir, err := panelDir(q)
		if err != nil {
			t.Fatalf("каталог не выбран: %v", err)
		}
		if dir != service {
			t.Fatalf("без .claude.json выбран %q, ждали служебный %q", dir, service)
		}
	})

	conf := `{"projects": {"` + gone + `": {"hasTrustDialogAccepted": true},
		"` + trusted + `": {"hasTrustDialogAccepted": true},
		"` + home + `": {"hasTrustDialogAccepted": false}}}`
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("берётся живой доверенный каталог", func(t *testing.T) {
		dir, err := panelDir(q)
		if err != nil {
			t.Fatalf("каталог не выбран: %v", err)
		}
		if dir != trusted {
			t.Fatalf("жду %q, получил %q", trusted, dir)
		}
	})

	t.Run("доверенный текущий каталог берётся первым", func(t *testing.T) {
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		conf := `{"projects": {"` + cwd + `": {"hasTrustDialogAccepted": true},
			"` + trusted + `": {"hasTrustDialogAccepted": true}}}`
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
		dir, err := panelDir(q)
		if err != nil {
			t.Fatalf("каталог не выбран: %v", err)
		}
		if dir != cwd {
			t.Fatalf("жду текущий каталог %q, получил %q", cwd, dir)
		}
	})

	// Доверенный дом под подъём не годится: обход дома и поднимает диалоги
	// доступа macOS, из-за которых каталог вообще стали называть (DK-1163).
	t.Run("доверенный дом меняется на служебный каталог", func(t *testing.T) {
		conf := `{"projects": {"` + home + `": {"hasTrustDialogAccepted": true}}}`
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
		dir, err := panelDir(q)
		if err != nil {
			t.Fatalf("каталог не выбран: %v", err)
		}
		if dir != service {
			t.Fatalf("выбран %q, ждали служебный %q", dir, service)
		}
	})
}

// Осиротевшие окна съёмки убираются по владельцу, живое окно второго agentctl,
// своё окно и чужие сессии остаются (DK-1263).
func TestReapUsageOrphans(t *testing.T) {
	self := os.Getpid()
	var killed []string
	run := func(args ...string) (string, error) {
		if args[0] == "list-sessions" {
			return fmt.Sprintf("work\nagentctl-usage-111\nagentctl-usage-222\nagentctl-usage-%d\nagentctl-usage-x\nagentctl-usage-333", self), nil
		}
		killed = append(killed, args[2])
		return "", nil
	}
	alive := func(pid int) bool { return pid == 222 }
	n := reapUsageOrphans(run, alive)
	if n != 2 || len(killed) != 2 || killed[0] != "agentctl-usage-111" || killed[1] != "agentctl-usage-333" {
		t.Fatalf("убрано %d %v, ждали сирот 111 и 333", n, killed)
	}
}

func TestReapUsageOrphansNoTmux(t *testing.T) {
	run := func(args ...string) (string, error) { return "", errors.New("no server") }
	if n := reapUsageOrphans(run, func(int) bool { return false }); n != 0 {
		t.Fatalf("без сервера tmux убрано %d", n)
	}
}

func TestOwnerAlive(t *testing.T) {
	if ownerAlive(0) || ownerAlive(-1) {
		t.Fatal("нулевой pid жив")
	}
	if !ownerAlive(os.Getpid()) {
		t.Fatal("процесс agentctl.test не признан владельцем")
	}
	if ownerAlive(1) {
		t.Fatal("живой pid с чужим именем принят за владельца")
	}
}

func TestIsAgentctlComm(t *testing.T) {
	for comm, want := range map[string]bool{
		"/usr/local/bin/agentctl\n": true, "agentctl": true, "agentctl.test": true,
		"launchd": false, "sleep": false, "": false,
	} {
		if got := isAgentctlComm(comm); got != want {
			t.Errorf("isAgentctlComm(%q) = %v", comm, got)
		}
	}
}
