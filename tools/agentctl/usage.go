package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/quotareport"
)

// Съёмщик панели /usage: одноразовая tmux-сессия, claude по абсолюту пути из
// PATH процесса, команда, ожидание отрисовки, capture-pane, парсинг, запись
// снимка, уборка сессии.
// Дорога эта запасная: первым делом снимок читает кеш расхода самого клиента
// (usagecache.go), и разбор нарисованного текста остаётся для машин, где кеша
// нет. Своего эндпоинта у devkit по-прежнему нет, расчёт серверный, поэтому обе
// дороги ведут к тому же, что видит человек на экране.
const (
	usageReadyTimeout = 20 * time.Second
	usageEchoTimeout  = 5 * time.Second
	usagePollEvery    = 400 * time.Millisecond
	// Потолок ожидания панели. Прежние двадцать пять секунд отмеряли только
	// отрисовку, а ждать теперь приходится и запрос за цифрами: клиент даёт ему
	// пять секунд, повторяет после обновления токена и рисует разбивку по
	// моделям уже по ответу. Сорок пять это те же двадцать пять плюс две
	// попытки запроса с запасом на медленную сеть. Потолок тут страховка, а не
	// рабочий путь: ожидание кончается словом самой панели, и на живой машине
	// съёмка занимает прежние секунды.
	usagePanelTimeout = 45 * time.Second
	// Клавиша повтора у отказа по частоте обращений: панель подписывает её «r
	// to retry» сама.
	usageRetryKey = "r"
)

// usageRetryPauses это паузы перед повторами отказа по частоте обращений.
// Растут, чтобы вторая попытка не пришлась на ту же занятую минуту, что первая,
// и обрываются на трёх: панель, отказавшая полторы минуты подряд, за полминуты
// не передумает, а снимок к этому времени уже ушёл на запасную дорогу.
var usageRetryPauses = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second}

// Размер окна съёмщика. Панель /usage подросла, под бакетами клиент рисует
// разбор расхода за сутки, и на шестидесяти строках недельный бакет уезжал выше
// видимой части, а capture-pane отдаёт только её. Высота взята с запасом на
// дальнейший рост разбора, лишние строки окна ничего не стоят.
const (
	usagePaneCols = 200
	usagePaneRows = 200
)

// usageCommand это то, что набирается в строке ввода клиента.
const usageCommand = "/usage"

// ansiRe снимает управляющие последовательности: capture-pane отдаёт текст
// панели вместе с ними, а парсеру нужны только буквы.
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

var percentRe = regexp.MustCompile(`(\d{1,3})\s*%`)

var monthRe = regexp.MustCompile(`(?i)\b(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})\b`)

// Время с суффиксом am/pm и оно же в 24-часовом виде: панель показывает первое,
// но локаль может дать и второе.
var clock12Re = regexp.MustCompile(`(?i)(\d{1,2})(?::(\d{2}))?\s*(am|pm)`)

var clock24Re = regexp.MustCompile(`(\d{1,2}):(\d{2})`)

// Обратный отсчёт до сброса: «in 4d 19h», «in 1h 43m», «in 6 days».
var countdownRe = regexp.MustCompile(`(?i)\bin\s+((?:\d+\s*[dhm][a-z]*\s*)+)`)

var countdownPartRe = regexp.MustCompile(`(?i)(\d+)\s*([dhm])`)

// Имя пояса в скобках: «(America/Los_Angeles)». Слэш обязателен, иначе под
// правило попали бы обычные скобки вроде «(all models)».
var tzRe = regexp.MustCompile(`\(([A-Za-z]+(?:/[A-Za-z_+-]+)+)\)`)

var months = map[string]time.Month{
	"jan": time.January, "feb": time.February, "mar": time.March,
	"apr": time.April, "may": time.May, "jun": time.June,
	"jul": time.July, "aug": time.August, "sep": time.September,
	"oct": time.October, "nov": time.November, "dec": time.December,
}

// parseUsagePanel вытаскивает недельные бакеты из текста панели. Разметка
// панели не контракт, она может измениться при редизайне, поэтому парсер ищет
// метки по ключевым словам и отказывает, не найдя ожидаемого: лучше отказ, чем
// записанный мусор.
func parseUsagePanel(q *quotaSpec, text string, now time.Time) (snapshot, error) {
	s := snapshot{Taken: now}
	found := map[string]*bucket{}
	// Признак «процент уже снят» держится отдельно: у нетронутого бакета
	// честные 0% used, и по самому полю первое значение от пустого не отличить,
	// а следующий процент в той же секции затёр бы его.
	gotPercent := map[string]bool{}
	current := ""
	for _, raw := range strings.Split(text, "\n") {
		line := ansiRe.ReplaceAllString(raw, "")
		low := strings.ToLower(line)
		if key, ok := panelSection(low); ok {
			current = key
			if key != "" {
				if _, seen := found[key]; !seen {
					found[key] = &bucket{Name: key}
				}
			}
		}
		if current == "" {
			continue
		}
		b := found[current]
		if !gotPercent[current] {
			if used, ok := panelUsed(line, low); ok {
				b.Used = used
				gotPercent[current] = true
			}
		}
		if b.Reset.IsZero() && strings.Contains(low, "reset") {
			if t, err := parseResetTime(line, now); err == nil {
				b.Reset = t
			}
		}
	}
	inheritReset(q, found, gotPercent)
	// Обязателен только общий бакет: дорогой показывают не все панели, у
	// клиента 2.1.220 вместо Opus идёт Fable, а на другом тарифе может не
	// оказаться и его.
	for _, name := range q.Buckets {
		b, ok := found[name]
		if !ok {
			continue
		}
		if b.Reset.IsZero() {
			return snapshot{}, fmt.Errorf("у бакета %s в панели нет даты сброса", name)
		}
		// Молча записанный ноль читался бы как нетронутый бакет, то есть как
		// профицит: непрочитанный процент честнее превратить в отказ.
		if !gotPercent[name] {
			return snapshot{}, fmt.Errorf("у бакета %s в панели не нашлось процента", name)
		}
		s.Buckets = append(s.Buckets, *b)
	}
	if _, ok := s.bucket(q.Required); !ok {
		return snapshot{}, fmt.Errorf("в панели не нашлось бакета %s", q.Required)
	}
	return s, nil
}

// inheritReset достраивает дату сброса дорогому бакету по общему. Клиент
// 2.1.235 перестал печатать строку сброса у недельного бакета, которого человек
// ещё не касался: секция есть, полоска и «0% used» есть, а «Resets ...» под ними
// нет (живой случай пользователя, снимок встал на четыре часа). Отказывать
// целой панели из-за этого нечестно: недельные бакеты живут одним окном и
// сбрасываются вместе, что видно на панелях, где строка есть у обоих. Поэтому
// дата берётся у общего бакета, и только у него: на бакет с другим окном
// (месячный потокенный бюджет) она не переносится, там pace соврал бы всемеро.
func inheritReset(q *quotaSpec, found map[string]*bucket, gotPercent map[string]bool) {
	donor, ok := found[q.Required]
	if !ok || donor.Reset.IsZero() {
		return
	}
	for name, b := range found {
		if name == q.Required || !b.Reset.IsZero() || !gotPercent[name] {
			continue
		}
		if bucketPrefix(name) != bucketPrefix(q.Required) {
			continue
		}
		b.Reset = donor.Reset
	}
}

// panelSection узнаёт заголовок бакета. Слово «current» в заголовке
// обязательно: без него на роль заголовка проходят соседние строки панели, где
// «week» тоже встречается (промо «+50% weekly limits promo», подсказка
// «w to week»), и процент промо уехал бы в бакет вместо настоящего.
// Пятичасовая сессия узнаётся тоже, но сбрасывает разбор в пустой ключ: в
// снимок она не пишется. Имена бакетов тут уже каноничные, ярусные: панель
// называет добавочный бакет моделью, а снимок пишется именами профиля.
func panelSection(low string) (string, bool) {
	if !strings.Contains(low, "current") {
		return "", false
	}
	switch {
	case strings.Contains(low, "week"):
		if name, ok := usageModelBucket(low); ok {
			return name, true
		}
		return "week_all", true
	case strings.Contains(low, "session"):
		return "", true
	}
	return "", false
}

// panelUsed достаёт долю потраченного. Процент берётся только со строки полоски
// («41% used»), а не с любой, где есть знак процента: панель печатает внутри
// секции и посторонние проценты вроде промо на недельные лимиты. Панель может
// показывать и остаток, тогда процент переворачивается.
func panelUsed(line, low string) (float64, bool) {
	if !strings.Contains(low, "used") && !strings.Contains(low, "left") && !strings.Contains(low, "remain") {
		return 0, false
	}
	m := percentRe.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 0 || n > 100 {
		return 0, false
	}
	if strings.Contains(low, "left") || strings.Contains(low, "remain") {
		n = 100 - n
	}
	return float64(n) / 100, true
}

// panelLocation достаёт явный пояс из хвоста строки сброса. Панель показывает
// время в поясе аккаунта, а он не обязан совпадать с поясом машины: без этого
// сброс уезжает на часы. Зона не грузится (нет базы поясов), значит считаем
// местным временем, это ближе к правде, чем отказ от целого бакета.
func panelLocation(line string) *time.Location {
	m := tzRe.FindStringSubmatch(line)
	if m == nil {
		return time.Local
	}
	loc, err := time.LoadLocation(m[1])
	if err != nil {
		return time.Local
	}
	return loc
}

// parseResetTime разбирает строку сброса. Форм две: календарная («Resets Aug 4
// at 10:00am») и обратный отсчёт («Resets in 4d 19h»), панель показывала обе.
// Года в календарной форме нет, он достраивается ближайшим будущим: сброс
// недельного бакета всегда впереди, а окно короче года.
func parseResetTime(line string, now time.Time) (time.Time, error) {
	m := monthRe.FindStringSubmatch(line)
	if m == nil {
		if d, ok := parseCountdown(line); ok {
			return now.Add(d).Truncate(time.Minute), nil
		}
		return time.Time{}, fmt.Errorf("в строке сброса нет даты: %q", strings.TrimSpace(line))
	}
	hour, min, ok := parseClock(line)
	if !ok {
		return time.Time{}, fmt.Errorf("в строке сброса нет времени: %q", strings.TrimSpace(line))
	}
	day, err := strconv.Atoi(m[2])
	if err != nil {
		return time.Time{}, err
	}
	t := time.Date(now.Year(), months[strings.ToLower(m[1][:3])], day, hour, min, 0, 0, panelLocation(line))
	if t.Before(now.Add(-24 * time.Hour)) {
		t = t.AddDate(1, 0, 0)
	}
	return t, nil
}

// parseCountdown складывает обратный отсчёт вида «in 4d 19h» в длительность.
func parseCountdown(line string) (time.Duration, bool) {
	m := countdownRe.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	var d time.Duration
	for _, part := range countdownPartRe.FindAllStringSubmatch(m[1], -1) {
		n, err := strconv.Atoi(part[1])
		if err != nil {
			return 0, false
		}
		switch strings.ToLower(part[2]) {
		case "d":
			d += time.Duration(n) * 24 * time.Hour
		case "h":
			d += time.Duration(n) * time.Hour
		case "m":
			d += time.Duration(n) * time.Minute
		}
	}
	return d, d > 0
}

func parseClock(line string) (hour, min int, ok bool) {
	if m := clock12Re.FindStringSubmatch(line); m != nil {
		hour, _ = strconv.Atoi(m[1])
		if m[2] != "" {
			min, _ = strconv.Atoi(m[2])
		}
		half := strings.ToLower(m[3])
		if half == "pm" && hour != 12 {
			hour += 12
		}
		if half == "am" && hour == 12 {
			hour = 0
		}
		return hour, min, hour < 24 && min < 60
	}
	if m := clock24Re.FindStringSubmatch(line); m != nil {
		hour, _ = strconv.Atoi(m[1])
		min, _ = strconv.Atoi(m[2])
		return hour, min, hour < 24 && min < 60
	}
	return 0, 0, false
}

func tmuxRun(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "tmux", args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// cmdQuotaRefresh снимает остаток и пишет снимок. Чем снимать, говорит [quota]
// snap профиля: usage-pane это встроенный цикл над панелью /usage, script это
// съёмщик рядом с профилем. Отказ честный в обоих случаях: файл не тронут, и
// pick живёт по прежнему снимку либо без корректора. Флаг ifStale это режим для
// хука старта сессии: снимать на каждой сессии незачем, а порог свежести
// остаётся здесь же, второй копии в хуке нет.
//
// Второй результат равен true, когда съём освежил снимок или --if-stale
// пропустил съём из-за свежего снимка. Если съём записал протухший кеш
// или сторож отката оставил прежние цифры, результат равен false даже
// при отсутствии ошибки (DK-633).
func cmdQuotaRefresh(ctx context.Context, q *quotaSpec, now time.Time, ifStale bool) (string, bool, error) {
	r := refreshQuotaSpec(ctx, q, now, time.Now(), ifStale)
	return r.out, r.skipped || r.freshened, r.err
}

type quotaRefreshResult struct {
	out         string
	err         error
	fallbackErr error
	freshened   bool
	skipped     bool
}

func quotaFreshMessage(q *quotaSpec, now time.Time) string {
	s, err := q.read()
	if err != nil || s.empty() || !s.fresh(now) {
		return ""
	}
	return fmt.Sprintf("снимок свежий (возраст %s при пороге %s), не снимаем",
		humanAge(now.Sub(s.Taken)), humanAge(snapshotMaxAge))
}

func refreshQuotaSpec(ctx context.Context, q *quotaSpec, now, started time.Time, ifStale bool) quotaRefreshResult {
	if ifStale {
		if out := quotaFreshMessage(q, now); out != "" {
			return quotaRefreshResult{out: out, skipped: true}
		}
	}
	if q.Harness == "codex" {
		lock, err := lockCodexQuota(ctx)
		if err != nil {
			return quotaRefreshResult{err: err}
		}
		defer lock.Close()
		if ifStale {
			if out := quotaFreshMessage(q, now.Add(time.Since(started))); out != "" {
				return quotaRefreshResult{out: out, skipped: true}
			}
		}
	}
	return captureQuota(ctx, q, now.Add(time.Since(started)))
}

func captureQuota(ctx context.Context, q *quotaSpec, now time.Time) quotaRefreshResult {
	if err := ctx.Err(); err != nil {
		return quotaRefreshResult{err: fmt.Errorf("съём квоты отменён: %w", err)}
	}
	var snap snapshot
	var notes []string
	var fallbackErr, err error
	started := time.Now()
	switch q.Snap {
	case snapUsagePane:
		snap, notes, fallbackErr, err = snapClaudeUsage(ctx, q, now)
	case snapScript:
		snap, err = snapByScript(ctx, q, now)
	default:
		err = fmt.Errorf("харнес %s объявил snap = %q, снимать таким способом devkit не умеет", q.Harness, q.Snap)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		cancelled := fmt.Errorf("съём квоты отменён: %w", ctxErr)
		if err == nil {
			return quotaRefreshResult{err: cancelled}
		}
		if !errors.Is(err, ctxErr) {
			err = fmt.Errorf("%w\n%w", cancelled, err)
		}
		return quotaRefreshResult{err: &quotaCaptureError{err: err, reason: cancelled.Error()}}
	}
	if err != nil {
		return quotaRefreshResult{err: err}
	}
	// Скрипт ставит время по полученному ответу, в том числе после смены минуты.
	if q.Snap == snapScript {
		now = now.Add(time.Since(started))
	}
	snap, back := q.keepNewer(snap, now)
	if back != "" {
		notes = append(notes, back)
	}
	if err := q.write(snap); err != nil {
		if fallbackErr != nil {
			writeFailure := "не удалось записать резервный снимок"
			if back != "" {
				writeFailure = "не удалось записать прежний снимок"
			}
			panelReason := "панель не вернула снимок"
			if panelErr, ok := errors.AsType[*quotaCaptureError](fallbackErr); ok {
				panelReason = panelErr.reason
			}
			err = &quotaCaptureError{
				err:    fmt.Errorf("%s: %w\n%w", writeFailure, err, fallbackErr),
				reason: panelReason + ", затем " + writeFailure,
			}
		}
		return quotaRefreshResult{err: err}
	}
	out, err := cmdQuota(q, now)
	if err != nil {
		return quotaRefreshResult{err: err}
	}
	if len(notes) > 0 {
		out = strings.Join(notes, "\n") + "\n" + out
	}
	return quotaRefreshResult{out: out, fallbackErr: fallbackErr, freshened: back == "" && snap.fresh(now)}
}

func quotaDashboardSpecs(specs []*quotaSpec, part string) []*quotaSpec {
	if part == "" {
		return specs
	}
	return slices.DeleteFunc(specs, func(q *quotaSpec) bool {
		return (q.Harness == "codex") != (part == "frequent")
	})
}

type quotaRefreshAllError struct {
	report   string
	failures []quotareport.Failure
}

func (e *quotaRefreshAllError) Error() string { return e.report }

const quotaKeptMessage = "снимок не посвежел, съём будет повторён следующим тиком"

// cmdQuotaRefreshAll освежает снимки переданных подписок машины: на этом
// режиме стоит периодический съём (тик сторожка цикла цели и демон дашборда),
// которому активный харнес не указ. Замок обычного обхода общий с SessionStart-хуком
// (hooks/quota-refresh.sh): съём первой подписки поднимает клиента, старт
// клиента дёргает хук, и без замка вышла бы воронка. Дашборд снимает
// Codex параллельно обходу под отдельным замком, общим для всех съёмов Codex.
// Снимки записываются по мере съёма. Ошибка содержит текстовый отчёт и причины
// по подпискам для машинного вызова дашборда.
// Текстовый отчёт об успешном обходе начинается со счёта исходов.
//
// Исходов у подписки четыре, и «оставлено» среди них своё (DK-633): съём
// вернул данные без свежего снимка на диске. Так бывает при срабатывании
// сторожа отката. Ручная команда также оставляет просроченный кеш, если
// панель отказала. Тик дашборда сообщает об этом отказе вместе с резервом.
// Для Codex на тике прежний снимок также считается отказом.
func cmdQuotaRefreshAll(ctx context.Context, specs []*quotaSpec, now time.Time, ifStale, dashboard bool) (string, error) {
	forced := -1
	if dashboard {
		forced = slices.IndexFunc(specs, func(q *quotaSpec) bool { return q.Harness == "codex" })
	}
	results := make([]quotaRefreshResult, len(specs))
	var refresh sync.WaitGroup
	if forced >= 0 {
		refresh.Go(func() {
			results[forced] = refreshQuotaSpec(ctx, specs[forced], now, time.Now(), false)
		})
	}
	skip, ordinaryErr := refreshOrdinaryQuotaSpecs(ctx, specs, results, now, ifStale, dashboard, forced)
	refresh.Wait()
	if skip != "" || (forced < 0 && ordinaryErr != nil) {
		return skip, ordinaryErr
	}

	var oks, fails []string
	var failures []quotareport.Failure
	var snapped, fresh, kept int
	for i, r := range results {
		if i != forced && ordinaryErr != nil {
			continue
		}
		name := specs[i].Harness
		failureErr := r.err
		if failureErr == nil && dashboard {
			failureErr = r.fallbackErr
		}
		switch {
		case failureErr != nil:
			diagnostic := failureErr.Error()
			fails = append(fails, fmt.Sprintf("харнес %s: %s", name, diagnostic))
			failure := quotareport.Failure{Harness: name, Reason: diagnostic}
			if captureErr, ok := errors.AsType[*quotaCaptureError](failureErr); ok {
				failure.Reason = captureErr.reason
				failure.Diagnostic = diagnostic
			}
			failures = append(failures, failure)
		case r.skipped:
			fresh++
			oks = append(oks, fmt.Sprintf("харнес %s: %s", name, r.out))
		case r.freshened:
			snapped++
			oks = append(oks, fmt.Sprintf("харнес %s:\n%s", name, r.out))
		case i == forced:
			fails = append(fails, fmt.Sprintf("харнес %s: %s\n%s", name, quotaKeptMessage, r.out))
			failures = append(failures, quotareport.Failure{Harness: name, Reason: quotaKeptMessage})
		default:
			kept++
			oks = append(oks, fmt.Sprintf("харнес %s: %s\n%s", name, quotaKeptMessage, r.out))
		}
	}
	refused := len(fails)
	if ordinaryErr != nil {
		fails = append(fails, ordinaryErr.Error())
		failures = append(failures, quotareport.Failure{Reason: ordinaryErr.Error()})
		refused += len(specs) - 1
	}
	head := fmt.Sprintf("подписок %d: снято %d, свежих %d, оставлено %d, отказов %d",
		len(specs), snapped, fresh, kept, refused)
	if len(fails) > 0 {
		return "", &quotaRefreshAllError{
			report:   strings.Join(append(append(fails, head), oks...), "\n"),
			failures: failures,
		}
	}
	return strings.Join(append([]string{head}, oks...), "\n"), nil
}

func refreshOrdinaryQuotaSpecs(ctx context.Context, specs []*quotaSpec, results []quotaRefreshResult, now time.Time, ifStale, dashboard bool, forced int) (string, error) {
	if len(specs) == 0 || (forced >= 0 && len(specs) == 1) {
		return "", nil
	}
	lock := refreshLockPath()
	if !takeRefreshLock(lock, now) {
		if !dashboard {
			return fmt.Sprintf("съём уже идёт (замок %s), второй раз не снимаем", lock), nil
		}
		if err := waitQuotaRefreshLock(ctx, lock); err != nil {
			if forced >= 0 {
				err = fmt.Errorf("остальные подписки: %w", err)
			}
			return "", err
		}
		now = timeNow()
	}
	defer os.Remove(lock)
	started := time.Now()
	for i, q := range specs {
		if i != forced {
			results[i] = refreshQuotaSpec(ctx, q, now, started, ifStale)
		}
	}
	return "", nil
}

const quotaRefreshLockWait = 2 * time.Minute

func waitQuotaRefreshLock(ctx context.Context, lock string) error {
	deadline := time.NewTimer(quotaRefreshLockWait)
	defer deadline.Stop()
	retry := time.NewTicker(time.Second)
	defer retry.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("ожидание замка съёма квоты отменено: %w", ctx.Err())
		case <-deadline.C:
			return fmt.Errorf("не удалось получить замок съёма квоты за %s (%s)", quotaRefreshLockWait, lock)
		case <-retry.C:
			if takeRefreshLock(lock, time.Now()) {
				return nil
			}
		}
	}
}

// Файл не удаляется: flock освобождается при закрытии дескриптора или выходе
// процесса. У всех съёмщиков Codex остаётся один и тот же замок.
func lockCodexQuota(ctx context.Context) (*os.File, error) {
	path := filepath.Join(filepath.Dir(refreshLockPath()), "quota-refresh-codex.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("не удалось открыть замок съёма Codex: %w", err)
	}
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть замок съёма Codex: %w", err)
	}
	deadline := time.NewTimer(quotaRefreshLockWait)
	defer deadline.Stop()
	retry := time.NewTicker(time.Second)
	defer retry.Stop()
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return lock, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			break
		}
		select {
		case <-ctx.Done():
			continue
		case <-deadline.C:
			lock.Close()
			return nil, fmt.Errorf("не удалось получить замок съёма Codex за %s (%s)", quotaRefreshLockWait, path)
		case <-retry.C:
		}
	}
	lock.Close()
	return nil, fmt.Errorf("не удалось получить замок съёма Codex (%s): %w", path, err)
}

// snapByScript зовёт сменный съёмщик из kit/harness/snap/. Контракт разобран в
// docs/lld/DK-033-universal-kit.md, раздел «Контракт съёмщика»: stdin не даётся,
// в окружении имя харнеса, бюджет и каталог машинного хозяйства, stdout это
// готовый текст снимка, а отказ это ненулевой код с человеческой причиной в
// stderr. Файл пишет не скрипт: вывод разбирается тем же парсером, которым
// читается снимок, и негодный отказывает громко, оставляя прежний снимок на
// месте.
func snapByScript(ctx context.Context, q *quotaSpec, now time.Time) (snapshot, error) {
	path := filepath.Join(q.Dir, q.Script)
	if _, err := os.Stat(path); err != nil {
		reason := "файл съёмщика недоступен"
		if statErr, ok := errors.AsType[*os.PathError](err); ok {
			reason += ": " + statErr.Err.Error()
		}
		return snapshot{}, &quotaCaptureError{
			err:    fmt.Errorf("съёмщика %s нет (%w), снимок не тронут", path, err),
			reason: reason,
		}
	}
	if q.BudgetBased && q.Budget <= 0 {
		return snapshot{}, &quotaCaptureError{
			err: fmt.Errorf("расход харнеса %s считается в деньгах, а бюджета в машинном конфиге нет; вписать budget в секцию [%s] файла %s",
				q.Harness, q.Harness, machineConfigPath()),
			reason: "нет бюджета съёмщика в машинном конфиге",
		}
	}
	cmd := exec.CommandContext(ctx, path)
	if ctx.Done() != nil {
		// Скрипт может ждать дочерний клиент, поэтому отмена снимает всю группу.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
		cmd.WaitDelay = time.Second
	}
	// Каталог съёмщика называется тем же правилом, что и каталог панели
	// (panelDir): доверенное дерево, иначе служебный пустой каталог под домом.
	// Наследуемый каталог раньше уходил скрипту молча, а launchd-обёртка
	// поднимала его в корне файловой системы, и поднименное дерево обходило
	// весь диск с диалогами доступа macOS на имя дашборда (DK-1373).
	dir, err := panelDir(q)
	if err != nil {
		return snapshot{}, &quotaCaptureError{
			err:    fmt.Errorf("каталог для съёмщика %s не выбран (%w), снимок не тронут", path, err),
			reason: "рабочий каталог съёмщика недоступен",
		}
	}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEVKIT_HARNESS="+q.Harness)
	if q.Home != "" {
		cmd.Env = append(cmd.Env, "DEVKIT_HARNESS_HOME="+q.Home)
	}
	if q.BudgetBased {
		cmd.Env = append(cmd.Env, "DEVKIT_QUOTA_BUDGET="+strconv.Itoa(q.Budget))
	}
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		why := strings.TrimSpace(errs.String())
		if why == "" {
			why = "причины в stderr нет"
		}
		reason := why
		if launchErr, ok := errors.AsType[*os.PathError](err); ok {
			reason = launchErr.Err.Error()
		}
		return snapshot{}, &quotaCaptureError{
			err:    fmt.Errorf("съёмщик %s отказал (%w): %s; снимок не тронут", path, err, why),
			reason: reason,
		}
	}
	s := q.parse(out.String())
	// Разбор снимка прощает битую строку, а вывод съёмщика нет: файл на диске
	// пишется руками и переживает смену панели, а тут говорит машина, и её
	// «почти снимок» лучше отбросить целиком, чем записать наполовину.
	if len(s.Warns) > 0 {
		return snapshot{}, &quotaCaptureError{
			err:    fmt.Errorf("вывод съёмщика %s не разобран (%s), снимок не тронут", path, strings.Join(s.Warns, "; ")),
			reason: "вывод съёмщика не разобран: " + s.Warns[0],
		}
	}
	if s.Taken.IsZero() {
		return snapshot{}, &quotaCaptureError{
			err:    fmt.Errorf("в выводе съёмщика %s нет момента снятия (строка taken =), снимок не тронут", path),
			reason: "в выводе съёмщика нет момента снятия",
		}
	}
	if _, ok := s.bucket(q.Required); !ok {
		return snapshot{}, &quotaCaptureError{
			err:    fmt.Errorf("в выводе съёмщика %s нет обязательного бакета %s, снимок не тронут", path, q.Required),
			reason: "в выводе съёмщика нет обязательного бакета " + q.Required,
		}
	}
	return s, nil
}

type quotaCaptureError struct {
	err    error
	reason string
}

func (e *quotaCaptureError) Error() string { return e.err.Error() }

func (e *quotaCaptureError) Unwrap() error { return e.err }

var usageSessionRe = regexp.MustCompile(`^agentctl-usage-(\d+)$`)

// ownerAlive говорит, жив ли agentctl с таким pid. Одного сигнала 0 мало:
// pid переиспользуется, и чужой процесс на нём сделал бы сироту «живой», поэтому
// имя процесса сверяется отдельно.
func ownerAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	out, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	return isAgentctlComm(string(out))
}

// isAgentctlComm сверяет имя процесса: pid мог уйти чужому процессу.
func isAgentctlComm(comm string) bool {
	return strings.Contains(filepath.Base(strings.TrimSpace(comm)), "agentctl")
}

// reapUsageOrphans убирает одноразовые окна съёмки, чей agentctl погиб: жёсткий
// сигнал по потолку времени обходит отложенный kill-session, и клиент claude
// (~250 МБ) остаётся жить (DK-1263). Сирота опознаётся по владельцу из pid в
// имени сессии, а не по маске или возрасту: замок quota-refresh считается
// брошенным раньше потолка съёмки, и рядом может идти живая съёмка второго
// agentctl, которую трогать нельзя. Своё окно и окна живых владельцев остаются.
func reapUsageOrphans(run func(args ...string) (string, error), alive func(pid int) bool) int {
	out, err := run("list-sessions", "-F", "#{session_name}")
	if err != nil {
		return 0
	}
	killed := 0
	for _, name := range strings.Fields(out) {
		m := usageSessionRe.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		pid, _ := strconv.Atoi(m[1])
		if pid == os.Getpid() || alive(pid) {
			continue
		}
		if _, err := run("kill-session", "-t", name); err == nil {
			killed++
		}
	}
	return killed
}

// snapUsagePanel это встроенный съёмщик Claude Code: одноразовая tmux-сессия с
// клиентом, панель /usage, capture-pane.
func snapUsagePanel(ctx context.Context, q *quotaSpec, now time.Time) (snapshot, error) {
	return snapUsagePanelWithin(ctx, q, now, usagePanelTimeout)
}

func snapUsagePanelWithin(ctx context.Context, q *quotaSpec, now time.Time, panelTimeout time.Duration) (snapshot, error) {
	path := q.Path
	if _, err := exec.LookPath("tmux"); err != nil {
		return snapshot{}, fmt.Errorf("tmux в PATH нет, снимать панель /usage нечем; снимок пишется и руками: %s", path)
	}
	// Путь клиента разрешается здесь, в процессе съёмщика, и уезжает в tmux
	// абсолютом. Сессию поднимает логин-оболочка, её профиль ставит свои префиксы
	// PATH вперёд всего остального, и клиент по имени доставался не тот, которого
	// выбрал съёмщик (DK-1307): профиль не участвует в выборе клиента. LookPath
	// с относительной компонентой PATH возвращает относительный путь с ErrDot, а
	// сессия стартует с каталогом «-c» отличным от cwd съёмщика: относительный
	// клиент там не находился бы, поэтому ErrDot пропускается, а абсолют
	// достраивается здесь же.
	client, err := exec.LookPath("claude")
	if err != nil && !errors.Is(err, exec.ErrDot) {
		return snapshot{}, fmt.Errorf("claude в PATH нет, снимать панель /usage нечем; снимок пишется и руками: %s", path)
	}
	absClient, err := filepath.Abs(client)
	if err != nil {
		return snapshot{}, fmt.Errorf("клиент %s не готов к съёму: путь не приведён к абсолютному (%v), снимок не тронут", client, err)
	}
	client = absClient
	run := func(args ...string) (string, error) { return tmuxRun(ctx, args...) }
	reapUsageOrphans(run, ownerAlive)
	session := fmt.Sprintf("agentctl-usage-%d", os.Getpid())
	args := []string{"new-session", "-d", "-s", session, "-x", strconv.Itoa(usagePaneCols), "-y", strconv.Itoa(usagePaneRows)}
	// Каталог подъёма называется всегда (panelDir): доверенное дерево, иначе
	// служебный пустой каталог под домом харнеса. Без «-c» клиент брал рабочий
	// каталог agentctl, а под launchd это корень файловой системы, и обход
	// дерева поднимал диалоги доступа macOS (DK-1163).
	dir, err := panelDir(q)
	if err != nil {
		return snapshot{}, fmt.Errorf("каталог подъёма клиента не выбран (%v), снимок не тронут", err)
	}
	args = append(args, "-c", dir)
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		tmuxRun(cleanup, "kill-session", "-t", session)
	}()
	if out, err := run(append(args, client)...); err != nil {
		return snapshot{}, fmt.Errorf("tmux не поднял сессию: %v %s", err, out)
	}

	send := func(reason string, keys ...string) error {
		out, err := run(append([]string{"send-keys", "-t", session}, keys...)...)
		if err == nil {
			return nil
		}
		diagnostic := fmt.Errorf("%s: %w", reason, err)
		if out != "" {
			diagnostic = fmt.Errorf("%w\n%s", diagnostic, out)
		}
		return &quotaCaptureError{err: diagnostic, reason: reason}
	}

	var pane string
	if err := waitPane(ctx, session, usageReadyTimeout, func(text string) bool {
		pane = text
		return paneReady(text) || paneBlocker(text) != ""
	}); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return snapshot{}, fmt.Errorf("ожидание строки ввода панели отменено: %w", ctxErr)
		}
		return snapshot{}, fmt.Errorf("claude не отрисовал строку ввода за %s, снимок не тронут", usageReadyTimeout)
	}
	if why := paneBlocker(pane); why != "" {
		return snapshot{}, errors.New(why)
	}
	if err := send("не удалось набрать команду", "-l", usageCommand); err != nil {
		return snapshot{}, err
	}
	// Enter уходит только после того, как набранное видно в панели. Слэш
	// открывает список команд, и в пустой список Enter попал бы мимо; а на
	// незнакомом экране, который перехватил ввод, он подтвердил бы подсвеченное
	// там, что бы это ни было.
	if err := waitPane(ctx, session, usageEchoTimeout, func(text string) bool {
		return strings.Contains(text, usageCommand)
	}); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return snapshot{}, fmt.Errorf("ожидание эха команды %s отменено: %w", usageCommand, ctxErr)
		}
		return snapshot{}, fmt.Errorf("клиент не принял набранное %s за %s: Enter не отправлен, снимок не тронут", usageCommand, usageEchoTimeout)
	}
	if err := send("не удалось отправить команду", "Enter"); err != nil {
		return snapshot{}, err
	}

	var w panelWaiter
	var why error
	// Отказ по частоте обращений панель предлагает пережать сама («r to
	// retry»), и уходить с него с первого раза нельзя: эндпоинт расхода общий на
	// все живые сессии машины, попасть в занятую минуту легко, а платит за это
	// человек застывшим экраном. Пауза растёт, попыток немного: жать без конца
	// значит держать ту же очередь, из-за которой отказ и пришёл.
	for attempt := 0; ; attempt++ {
		w, pane, why = panelWaiter{}, "", nil
		err = waitPane(ctx, session, panelTimeout, func(text string) bool {
			pane = text
			// Отказ клиента ждать бессмысленно, он держится до нажатия «r», так
			// что ожидание обрывается на нём и не съедает весь свой потолок.
			// Подтвердить его вторым кадром всё равно надо: разовое совпадение
			// отбросило бы годный снимок.
			if panelBlocked(text) != "" {
				return w.blocked(text)
			}
			s, perr := parseUsagePanel(q, text, now)
			why = perr
			if perr != nil {
				w.miss(text)
				return false
			}
			return w.accept(s, text)
		})
		if ctxErr := ctx.Err(); ctxErr != nil {
			return snapshot{}, fmt.Errorf("ожидание данных панели %s отменено: %w", usageCommand, ctxErr)
		}
		if err != nil || !panelRateLimited(pane) || attempt >= len(usageRetryPauses) {
			break
		}
		if err := pauseQuotaPanel(ctx, usageRetryPauses[attempt]); err != nil {
			return snapshot{}, fmt.Errorf("ожидание повторного запроса панели %s отменено: %w", usageCommand, err)
		}
		if err := send("не удалось повторить запрос панели "+usageCommand, usageRetryKey); err != nil {
			return snapshot{}, err
		}
	}
	if panelBlocked(pane) != "" {
		if err != nil {
			why = err
		}
		return snapshot{}, panelFailure(q, pane, why, panelTimeout)
	}
	if err != nil {
		// Панель так и не досчитала за отпущенное время. Разобранный кадр с
		// общим бакетом всё равно лучше отказа: без снимка корректор выключен
		// целиком, а про неполноту снимок теперь говорит сам.
		if len(w.snap.Buckets) == 0 {
			return snapshot{}, panelFailure(q, pane, why, panelTimeout)
		}
		return w.snap.markPartial(q, fmt.Sprintf("панель не досчитала разбивку за %s", panelTimeout)), nil
	}
	return w.snap.markPartial(q, w.gap(pane)), nil
}

// panelFailure объясняет, почему съёмщик ушёл ни с чем. Отказ по одному
// таймауту бесполезен, разбор спотыкается о живой экран, которого в отказе не
// видно. Поэтому последний кадр панели ложится файлом рядом со снимком, путь к
// нему называется прямо в отказе, и дальше разбор чинится по кадру.
//
// Случай «панель ни разу не отозвалась знакомым словом» не сводится к одной
// причине: за тем же кадром прячется и смена разметки, и отрисовка, не
// успевшая за отведённый срок, и чужой экран, перехвативший ввод, и Enter,
// не долетевший до клиента. Разбор 27.08 (DK-457) это как раз показал: три
// захода реконструкции ушли на то, что отказ назвал одну версию из четырёх
// как установленную. Сообщение поэтому перечисляет версии, а разбор по кадру
// уже выбирает между ними.
func panelFailure(q *quotaSpec, pane string, why error, limit time.Duration) error {
	var b strings.Builder
	switch blocked := panelBlocked(pane); {
	case blocked != "" && errors.Is(why, context.DeadlineExceeded):
		fmt.Fprintf(&b, "истёк срок чтения данных панели %s за %s, отказ не подтвердился вторым кадром.", usageCommand, limit)
	case blocked != "":
		b.WriteString(blocked)
	case !panelSeen(pane):
		fmt.Fprintf(&b, "панель %s не подала ни одного знакомого слова за %s. Причина не установлена, версий несколько: разметка панели могла смениться, отрисовка не успела уложиться в срок, экран перехватило что-то ещё, либо Enter не долетел до клиента.", usageCommand, limit)
	case why == nil:
		fmt.Fprintf(&b, "панель %s открылась, но так и не устоялась за %s.", usageCommand, limit)
	default:
		fmt.Fprintf(&b, "панель %s открылась, но за %s разобрать её не вышло, потому что %v.", usageCommand, limit, why)
	}
	if panelCropped(pane) {
		b.WriteString(" Верх панели не поместился в окно съёмщика, и строки бакетов ушли выше видимой части.")
	}
	if path, err := saveFrame(q, pane); err == nil {
		fmt.Fprintf(&b, " Кадр панели лежит в %s, по нему видно, что съёмщик прочитал с экрана.", path)
	} else {
		fmt.Fprintf(&b, " Кадр панели сохранить не удалось (%v).", err)
	}
	b.WriteString(" Снимок не тронут.")
	return errors.New(b.String())
}

// panelBlocked узнаёт отказ, который клиент печатает вместо цифр, и переводит
// его на человеческий. Слова берутся точные. Строку про частоту обращений
// панель печатает и внутри целого экрана, когда не дождалась одной только
// разбивки по моделям, и там она отказом не является.
func panelBlocked(pane string) string {
	low := lowPane(pane)
	switch {
	case panelRateLimited(pane):
		return "клиент упёрся в частоту обращений к панели /usage и цифр не показал, пережать её съёмщик уже пробовал. Снимок встанет следующей попыткой, лимит подписки тут ни при чём."
	case strings.Contains(low, "showing last-known usage"):
		// Панель тут рисует цифры прошлого раза и честно это подписывает.
		// Записать их снимком нельзя: свежий момент снятия над старыми цифрами
		// это ровно та молчащая ложь, ради которой снимок и заводился.
		return "клиент показал цифры прошлого раза, а свежих не получил: писать их снимком нельзя, прежний снимок остаётся на месте. Повторить через минуту."
	}
	return ""
}

// panelRateLimited отвечает, упёрся ли клиент в частоту обращений к эндпоинту
// расхода. Отказ этот единственный из известных, который панель предлагает
// пережать на месте, и потому у него своё имя: остальные ждут не нажатия, а
// следующего захода.
func panelRateLimited(pane string) bool {
	return strings.Contains(lowPane(pane), "usage endpoint is rate limited")
}

// lowPane чистит кадр от управляющих последовательностей и приводит к нижнему
// регистру: узнают панель по словам, а capture-pane отдаёт их вперемешку с
// разметкой цвета.
func lowPane(pane string) string {
	return strings.ToLower(ansiRe.ReplaceAllString(pane, ""))
}

// panelSeen отвечает, дорисовалась ли вообще панель расхода. Слова взяты те,
// что панель печатает и в целом виде, и когда верх уехал за край окна.
func panelSeen(pane string) bool {
	low := lowPane(pane)
	for _, mark := range []string{"current week", "current session", "of your usage", "your limits usage"} {
		if strings.Contains(low, mark) {
			return true
		}
	}
	return false
}

// panelCropped отвечает, срезан ли верх панели. Панель начинается полосой
// вкладок, и когда её на экране нет, а разбор расхода под бакетами есть, значит
// панель длиннее окна и бакеты уехали вверх.
func panelCropped(pane string) bool {
	if !panelSeen(pane) {
		return false
	}
	for _, raw := range strings.Split(pane, "\n") {
		low := lowPane(raw)
		if strings.Contains(low, "settings") && strings.Contains(low, "usage") && strings.Contains(low, "stats") {
			return false
		}
	}
	return true
}

// saveFrame кладёт кадр панели рядом со снимком, под своим именем. Снимок
// читают утилиты, кадр читает человек, и путать их нельзя.
func saveFrame(q *quotaSpec, pane string) (string, error) {
	if q.Path == "" {
		return "", errors.New("в профиле нет пути снимка")
	}
	if strings.TrimSpace(pane) == "" {
		return "", errors.New("экран оказался пустым")
	}
	path := strings.TrimSuffix(q.Path, filepath.Ext(q.Path)) + ".pane.txt"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(ansiRe.ReplaceAllString(pane, "")), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// panelWaiter решает, когда разобранной панели можно верить. Панель приезжает
// не одним кадром: сначала общий бакет из того, что клиент помнит с прошлого
// раза, разбивка по моделям позже, по ответу на запрос. Первый же успешный
// разбор дал бы снимок без разбивки, и такой снимок хуже отказа: он выглядит
// целым, а корректор по нему молча теряет сдвиг вверх.
//
// Мерить это временем значит гадать. Панель говорит о себе сама: пока запрос
// идёт, внизу висит «Refreshing», а как он сел, строка пропадает и на её месте
// оказывается либо разбивка, либо строка о том, что разбивки не будет.
// Ожидание кончается на этом слове.
//
// Правило подтверждения одно на весь цикл: ни один исход не принимается с
// одного кадра, ни готовая панель, ни отказной экран. capture-pane снимает
// экран в любой момент и может застать панель на середине перерисовки, и
// разовое совпадение стоит одинаково дорого в обе стороны.
//
// Отдельно waiter помнит, услышал ли он от панели хоть одно знакомое слово о
// её состоянии. Ожидание держится на словах клиента, а слова эти меняются с
// версией, и «ни refreshing, ни loading не нашлось» значит либо «панель
// досчитала», либо «панель заговорила по-другому». Различить эти два случая
// внутри кадра нечем, поэтому неуслышанная панель оставляет след в снимке.
type panelWaiter struct {
	snap  snapshot
	last  string
	same  int
	heard bool
}

const panelConfirmFrames = 2

// confirm считает подряд идущие кадры с одним исходом. Смена исхода сбрасывает
// счёт, и цикл начинает считать заново.
func (w *panelWaiter) confirm(kind string) bool {
	if w.last != kind {
		w.last, w.same = kind, 0
	}
	w.same++
	return w.same >= panelConfirmFrames
}

// hear отмечает, что панель назвала своё состояние знакомым словом.
func (w *panelWaiter) hear(pane string) {
	if panelSpeaking(pane) {
		w.heard = true
	}
}

// accept решает по кадру готовой панели, miss по кадру, который не разобрался,
// blocked по отказному экрану. Все трое идут через одно правило подтверждения.
func (w *panelWaiter) accept(s snapshot, pane string) bool {
	w.hear(pane)
	if !panelSettled(pane) {
		w.confirm("draw")
		return false
	}
	w.snap = s
	return w.confirm("ready")
}

func (w *panelWaiter) miss(pane string) {
	w.hear(pane)
	w.confirm("miss")
}

func (w *panelWaiter) blocked(pane string) bool {
	w.hear(pane)
	if panelRateLimited(pane) {
		return w.confirm("rate-limited")
	}
	return w.confirm("stale")
}

// gap объясняет, почему в снимке может не хватать разбивки по моделям. Слова
// панели идут первыми, они точные. Не услышав от панели ни одного знакомого
// слова, съёмщик про её состояние не знает ничего: снимок уходит с оговоркой,
// а не молча.
func (w *panelWaiter) gap(pane string) string {
	if why := panelNoBreakdown(pane); why != "" {
		return why
	}
	if !w.heard {
		return "панель не сказала о себе ни одного знакомого слова, разметка могла смениться"
	}
	return ""
}

// panelSpeaking отвечает, назвала ли панель своё состояние. Слова берутся
// точные, оба из самой панели: «Loading usage data» она пишет вместо бакетов,
// пока показывать нечего, «Refreshing» подписывает уже нарисованным, пока
// уточняющий запрос в пути. Отсюда же берёт слова panelSettled: словарь один,
// и разъехаться двум местам негде.
func panelSpeaking(pane string) bool {
	low := lowPane(pane)
	return strings.Contains(low, "loading usage data") || strings.Contains(low, "refreshing")
}

// panelSettled отвечает, досчитал ли клиент цифры панели.
func panelSettled(pane string) bool {
	return !panelSpeaking(pane)
}

// panelNoBreakdown переводит на человеческий строку, которой панель объявляет,
// что разбивки по моделям в этом кадре не будет. Пустая строка значит, что
// панель ни о чём таком не заявляла, и отсутствие дорогого бакета в ней надо
// понимать буквально: его нет у подписки.
func panelNoBreakdown(pane string) string {
	low := lowPane(pane)
	switch {
	case strings.Contains(low, "per-model breakdown unavailable"):
		// Цифры по моделям приходят одним запросом с общими, и отказ по частоте
		// обращений уносит только их: общий бакет клиент достаёт из заголовков
		// собственных ответов. Долгоживущая панель в этот момент рисует разбивку
		// из кеша прошлого удачного запроса (~/.claude.json,
		// cachedUsageUtilization), и человек видит на экране цифру, которой у
		// съёмщика нет.
		return "свежей разбивки клиент не получил, на панели она из его кеша"
	case strings.Contains(low, "could not refresh usage data"):
		return "панель не обновила цифры"
	}
	return ""
}

func waitPane(ctx context.Context, session string, limit time.Duration, ready func(string) bool) error {
	phase, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		text, err := tmuxRun(phase, "capture-pane", "-p", "-t", session)
		if phaseErr := phase.Err(); phaseErr != nil {
			return phaseErr
		}
		if err == nil && ready(text) {
			return nil
		}
		if err := pauseQuotaPanel(phase, usagePollEvery); err != nil {
			return err
		}
	}
}

func pauseQuotaPanel(ctx context.Context, pause time.Duration) error {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// paneReady отвечает, принимает ли клиент ввод. «В панели что-то появилось» на
// этот вопрос не отвечает: пока клиент дорисовывается, набранная команда
// пропадает без следа, и refresh уходит ждать панель, которую никто не
// открывал. Признак берётся структурный: строка ввода это непустая строка между
// двумя сплошными линейками, такой рамкой клиент обводит только её. Одной
// линейки мало, ею начинается и диалог доверия каталогу, а слова подсказок под
// рамкой не годятся тем более, клиент крутит их по очереди.
func paneReady(pane string) bool {
	lines := strings.Split(pane, "\n")
	for i := 0; i+2 < len(lines); i++ {
		if solidRule(lines[i]) && solidRule(lines[i+2]) && strings.TrimSpace(paneLine(lines[i+1])) != "" {
			return true
		}
	}
	return false
}

func paneLine(line string) string {
	return strings.TrimSpace(ansiRe.ReplaceAllString(line, ""))
}

func solidRule(line string) bool {
	r := []rune(paneLine(line))
	if len(r) < 40 {
		return false
	}
	for _, c := range r {
		if c != r[0] {
			return false
		}
	}
	return true
}

// paneBlocker узнаёт экраны, которые перехватывают ввод до того, как появится
// строка ввода, и возвращает человеческую причину отказа. Узнавать их надо
// именно поимённо: на таком экране набранная команда никуда не доедет, а Enter
// подтвердит подсвеченный там пункт (доверие каталогу, тему оформления), то
// есть тихо изменит настройки пользователя вместо съёма панели. Экраны
// узнаются по словам интерфейса, и это осознанная ставка: сменится
// формулировка, refresh отвалится по таймауту с отказом, а не нажмёт Enter
// вслепую.
func paneBlocker(pane string) string {
	low := strings.ToLower(pane)
	switch {
	case strings.Contains(low, "/login"), strings.Contains(low, "sign in"), strings.Contains(low, "log in to"):
		return "claude не залогинен, снимать нечего: пройти вход и повторить"
	case strings.Contains(low, "trust this folder"), strings.Contains(low, "trust the files"):
		return "claude спрашивает про доверие каталогу, панель за этим вопросом недоступна: подтвердить доверие руками (claude в этом каталоге) либо гонять refresh из каталога, которому клиент уже доверяет"
	case strings.Contains(low, "let's get started"):
		return "claude показывает мастер первого запуска, до панели он не пускает: пройти мастер руками и повторить"
	}
	return ""
}
