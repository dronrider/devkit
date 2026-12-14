package taskhead

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/draftmeta"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/sessions"
	"github.com/dronrider/devkit/internal/taskstate"
)

// TaskRunRel это оболочка конвейера задачи внутри дерева devkit.
const TaskRunRel = "kit/skills/board-task/task-run.py"

// CodexAppProtocol задаёт протокол носителя задачи через app-server.
const CodexAppProtocol = "codex"

// NotifierRel это уведомитель, которым зовётся человек.
const NotifierRel = "hooks/notify.py"

// AdoptEnv подменяет срок передачи замка оболочке, в секундах. Нужен стенду:
// оболочка-стаб, не принявшая замок, иначе держала бы тест полминуты.
const AdoptEnv = "DEVKIT_RUN_ADOPT_WAIT"

// DefaultAdopt это срок, за который оболочка обязана принять замок. Принимает
// она его первым делом, до разговора с доской, и срок тут с запасом на
// холодный старт tmux-сервера под нагрузкой.
const DefaultAdopt = 30 * time.Second

// AdoptWait читает срок передачи замка из AdoptEnv. Ноль значит, что
// переменной нет, и Raise возьмёт DefaultAdopt.
func AdoptWait() (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(AdoptEnv))
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s ждёт число секунд, а пришло %q", AdoptEnv, v)
	}
	return time.Duration(n) * time.Second, nil
}

// Коды выхода команды подъёма.
const (
	CodeRaised = 0 // голова поднята либо реплика подана в живое окно
	CodeCalled = 1 // поднять нечем, позван человек
	CodeSetup  = 2 // ошибка вызова или раскладки
	CodeBusy   = 3 // замок занят, вторая голова не встаёт
)

// ExitClass даёт разряд кода выхода для строки журнала запусков: успех,
// штатный отворот либо поломка. Топ отказов по разряду отделяет нормальные
// ответы ворот и ожиданий от того, что чинить.
func ExitClass(code int) string {
	switch code {
	case CodeRaised:
		return "успех"
	case CodeCalled, CodeBusy:
		return "отворот"
	default:
		return "поломка"
	}
}

// Ступени лестницы, словом для вывода и журнала.
const (
	RungLock     = "замок"
	RungAppChat  = "рабочий чат Codex"
	RungLive     = "живое окно"
	RungWindow   = "новое окно"
	RungHeadless = "headless"
	RungCall     = "зов человеку"
)

// Слова источника привязки, по которым окно считается окном задачи: сессия
// поднята заказом задачи, родилась в её боковом дереве либо привязана к ней
// человеком. Запись по факту работы сюда не входит: командами доски двигает
// строку и диспетчер пачки, а заказ «продолжай» в его окне был бы чужим.
var ownSources = map[string]bool{sessions.ByOrder: true, sessions.ByTree: true, sessions.ByHand: true}

// Оболочки, в которые реплику не подают: панель жива, а клиент в ней уже
// вышел. Строка «продолжай» ушла бы командой в шелл.
var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "fish": true,
	"dash": true, "ksh": true, "tcsh": true, "csh": true, "login": true}

// Request это заказ подъёма.
type Request struct {
	Handoff         string
	HandoffGuard    func() error
	HandoffRetry    bool
	RecoveryAttempt string
	PreviousRun     string
	ExpectedRun     string
	DiagnosticRun   string // терминальный запуск из инцидента дежурного
	ContinueStopped bool
	runID           string
	ID              string // задача доски
	Root            string // корень проекта запуска
	BoardRoot       string // основной чекаут доски, если запуск из дерева задачи
	Project         string // имя проекта для журналов и уведомлений
	Home            string // дом, от которого считаются ~/.devkit и реестр
	Devkit          string // дерево devkit: оболочка, профили, уведомитель
	Harness         string // имя профиля харнеса
	Model           string // ярус моделью, пусто значит спросить Pick
	// Pick называет модель вердиктом, когда Model пуст. Зовётся только перед
	// стартом нового клиента. Отказ оставляет клиенту его умолчание.
	Pick   func() (string, error)
	Order  string // заказ первого прохода, пусто значит умолчание оболочки
	Again  string // заказ следующих проходов
	Hidden bool   // поднято без человека (DK-847)
	// Wanted значит явный заказ подъёма. Такую метку ставит команда run. Её
	// позвали руками, скриптом или обходом ждущих, и зовущий сам решил
	// поднять голову. Лестница поднимает headless-оболочку без окна только
	// по заказу или с другим носителем (DK-1562).
	Wanted bool
	Adopt  time.Duration
	// Prefix это готовая шелл-приставка зовущего перед оболочкой в новом окне:
	// чистка унаследованного окружения и свои пары. Стоит она после пар
	// команды и перекрывает их. Нужна дашборду (DK-935): его окно получает
	// настоящий дом, путь с утилитами кита и метку печатного режима, а собирает
	// их одна сборка на все его дороги подъёма.
	Prefix string
	// Name это отображаемое имя головы, ID задачи и роль словом («DK-1120
	// работа», «DK-1120 проверка»): им голова подписана в списке чатов, и той
	// же строкой её называет сам клиент флагом --name из секции [head]
	// (DK-879). Пусто значит, что профиль ключа name не назвал, и голова идёт
	// без него, как раньше.
	Name      string
	AppServer *AppServerCarrier
	// AutomaticContinuation distinguishes an automatic wake from a manual
	// launch using the same task order.
	AutomaticContinuation bool
	AllowUIPreparation    bool
	RetryUIOrder          bool
	prepareUI             bool
	pendingUI             bool
}

type AppServerCarrier struct {
	Command         []string
	ReplyOnce       bool
	Chat            string
	Recover         bool
	BeforeStart     func() error
	UIAfterSnapshot string
}

// Result это исход лестницы.
type Result struct {
	PID   int
	Code  int
	Rung  string
	Lines []string
}

func (r *Result) say(format string, a ...any) {
	r.Lines = append(r.Lines, fmt.Sprintf(format, a...))
}

// Word это реплика «продолжай» для живого окна.
func (q Request) Word() string {
	if q.Order != "" {
		return q.Order
	}
	return "Продолжай выполнение " + q.ID
}

// pickModel называет модель вердиктом, когда заказ её не назвал. Спрашивается
// он только перед стартом нового клиента: живому окну и занятому замку модель
// не нужна, а тик зовёт подъём на каждом заходе, и вердикт с записью этапа
// копил бы записи впустую. Исход ложится строкой вывода в обе стороны.
func (q *Request) pickModel(res *Result) {
	if q.Model != "" || q.Pick == nil {
		return
	}
	model, err := q.Pick()
	if err != nil {
		res.say("модель вердиктом не выбрана, клиент стартует на своём умолчании: %v", err)
		return
	}
	q.Model = model
	res.say("модель %s по вердикту agentctl pick", model)
}

// Raise выбирает носитель работы и сообщает исход в Result. Ошибка может
// возникнуть при проверке запуска, перед подъёмом и при записи состояния.
func Raise(q Request) (Result, error) {
	var res Result
	if err := GuardGroomRun(q.Root, os.Getenv("DEVKIT_GROOM_SOURCE"), os.Getenv("DEVKIT_GROOM_MODE"), q.ID); err != nil {
		return res, err
	}
	if err := draftmeta.GuardRecord(q.Root, q.ID); err != nil {
		return res, err
	}
	admission, err := q.admissionForWork()
	if err != nil {
		return res, err
	}
	q.prepareUI = q.AllowUIPreparation && admission != nil && !admission.Result.AllowsWork() && admission.Enforced
	if admission != nil {
		if err := admission.Confirm(); err != nil {
			return res, err
		}
	}
	head, err := q.readHead()
	if err != nil {
		return res, err
	}
	if q.Adopt <= 0 {
		q.Adopt = DefaultAdopt
	}
	state, err := taskstate.Acquire(q.Home, q.Root, q.ID)
	if err != nil {
		return res, err
	}
	defer state.Close()
	uiReply := strings.HasPrefix(q.Order, ReplyOrderPrefix) || q.AppServer != nil && q.AppServer.ReplyOnce
	resumeAfter := q.AppServer != nil && q.AppServer.UIAfterSnapshot != ""
	if resumeAfter {
		old := state.State.Run
		if old == nil || old.ID != q.ExpectedRun || old.AppChat != q.AppServer.Chat ||
			old.UIAfter == nil || old.UIAfter.Snapshot != q.AppServer.UIAfterSnapshot || len(old.UIAfter.Tasks) == 0 ||
			state.State.UIOrder == "" || state.State.Stopped || old.AppRecoveryTerminal || uiReply ||
			q.AppServer.Recover || q.AllowUIPreparation {
			return res, fmt.Errorf("ожидание зависимости сохранённого заказа UI изменилось")
		}
	}
	q.pendingUI = state.State.UIOrder != "" && (uiReply || q.AllowUIPreparation || resumeAfter)
	delivery := state.State.UIDelivery
	if q.RetryUIOrder && (!q.pendingUI || delivery == nil || delivery.LocalRun == "" || q.AppServer != nil || uiReply) {
		return res, fmt.Errorf("нет неопределённой передачи заказа UI в терминале для повтора")
	}
	if q.pendingUI && delivery != nil {
		if delivery.LocalRun != "" && !q.RetryUIOrder {
			return res, fmt.Errorf("приём заказа UI терминальным клиентом не подтверждён. Сверьте журнал хода и при необходимости запустите taskctl run %s --retry-ui-order", q.ID)
		}
		if delivery.Chat != "" && (q.AppServer == nil || q.AppServer.Chat != delivery.Chat) {
			return res, fmt.Errorf("прежняя передача заказа UI ждёт сверки в рабочем чате %s", delivery.Chat)
		}
	}
	if state.State.UIOrder != "" && !q.pendingUI && (q.automaticContinuation() || q.AppServer != nil && q.AppServer.Recover) {
		res.Code, res.Rung = CodeBusy, RungLock
		res.say("%s: сохранён ручной заказ, ожидается продолжение подготовки UI", q.ID)
		return res, nil
	}
	if q.ExpectedRun != "" && (state.State.Run == nil || state.State.Run.ID != q.ExpectedRun) {
		return res, fmt.Errorf("исходный запуск продолжения изменился")
	}
	if q.Handoff != "" && (q.ContinueStopped || q.RecoveryAttempt != "" || q.DiagnosticRun != "") {
		return res, fmt.Errorf("передача несовместима с повтором другого запуска")
	}
	if q.ContinueStopped && q.DiagnosticRun != "" {
		return res, fmt.Errorf("диагностика инцидента несовместима с явным продолжением")
	}
	if q.ContinueStopped && q.ExpectedRun == "" {
		if admission != nil {
			if err := admission.Confirm(); err != nil {
				return res, err
			}
		}
		state.State.Stopped = false
		state.State.Run = nil
		if err = state.Save(); err != nil {
			return res, err
		}
	}
	h, old := state.State.Handoff, state.State.Run
	retryBeforePass := false
	if q.Handoff != "" {
		acknowledged := h != nil && h.Run != ""
		retryBeforePass = acknowledged && q.AppServer == nil && old != nil &&
			old.AppChat == "" && old.Harness == h.Harness &&
			old.ID == h.Run && old.Handoff == h.Work && old.HandoffPending
		if h == nil || h.Work != q.Handoff || acknowledged && !q.HandoffRetry && !retryBeforePass || h.Returned == nil || h.Cancelled ||
			h.Harness != q.Harness || h.App != (q.AppServer != nil) {
			res.Code, res.Rung = CodeBusy, RungLock
			res.say("%s: передача %s уже принята либо сменилась", q.ID, q.Handoff)
			return res, nil
		}
		if retryBeforePass && (Alive(old.PID) || old.Group > 0 && !errors.Is(syscall.Kill(-old.Group, 0), syscall.ESRCH)) {
			res.Code, res.Rung = CodeBusy, RungLock
			res.say("%s: прежняя оболочка передачи ещё работает", q.ID)
			return res, nil
		}
		if q.HandoffRetry && (!acknowledged || q.AppServer == nil || old == nil || h.Run != old.ID ||
			q.ExpectedRun != old.ID || old.AppChat != q.AppServer.Chat || old.AppRecoveryTerminal ||
			Alive(old.PID) || old.Group > 0 && !errors.Is(syscall.Kill(-old.Group, 0), syscall.ESRCH)) {
			res.Code, res.Rung = CodeBusy, RungAppChat
			res.say("%s: прежний запуск передачи сменился либо ещё работает", q.ID)
			return res, nil
		}
	}
	dutyOrder := q.AppServer == nil && strings.HasPrefix(q.Order, "Разбери неизвестный отказ конвейера ")
	diagnostic := dutyOrder && old != nil && old.AppChat != "" && old.AppRecoveryTerminal
	if q.DiagnosticRun != "" && (!diagnostic || old.ID != q.DiagnosticRun || state.State.Stopped) {
		res.Code, res.Rung = CodeBusy, RungAppChat
		res.say("%s: терминальный запуск Codex из инцидента сменился либо задача остановлена", q.ID)
		return res, nil
	}
	if state.State.Stopped && !q.ContinueStopped {
		return res, fmt.Errorf("задача остановлена пользователем; используйте явное продолжение")
	}
	if q.AppServer != nil && q.AppServer.Recover {
		if old == nil || !old.AppRecovery || old.AppRecoveryTerminal || old.AppChat != q.AppServer.Chat || old.Harness != q.Harness || old.Model != q.Model ||
			Alive(old.PID) || old.Group > 0 && !errors.Is(syscall.Kill(-old.Group, 0), syscall.ESRCH) || Alive(Owner(LockPath(q.Home, q.ID))) {
			return res, fmt.Errorf("исходный конвейер Codex сменился либо ещё работает")
		}
	}
	if q.AppServer == nil && old != nil && !q.ContinueStopped && (q.automaticContinuation() || dutyOrder && !diagnostic) {
		reason := ""
		if old.AppChat != "" && (old.AppRecovery || old.AppRecoveryTerminal || dutyOrder) {
			reason = "запуск закреплён за рабочим разговором Codex"
		} else if old.AppChat == "" && old.PID > 0 && !retryBeforePass {
			status, err := ReadLegacyAppPassStatus(q.Devkit, q.Home, q.ID, old.Started)
			if err != nil {
				reason = err.Error()
			} else if status != LegacyAppPassNone {
				reason = "старый рабочий разговор Codex ждёт сверки запуска"
			}
		}
		if reason != "" {
			res.Code, res.Rung = CodeBusy, RungAppChat
			res.say("%s: %s", q.ID, reason)
			return res, nil
		}
	}
	if q.RecoveryAttempt != "" {
		if q.PreviousRun == "" || old == nil || old.ID != q.PreviousRun || old.PID <= 0 || old.Group <= 0 || !errors.Is(syscall.Kill(-old.Group, 0), syscall.ESRCH) || Owner(LockPath(q.Home, q.ID)) != old.PID || Alive(old.PID) || old.Harness == "" || old.Model == "" || old.Harness != q.Harness || old.Model != q.Model {
			return res, fmt.Errorf("исходный запуск восстановления не подтверждён либо изменился")
		}
	}
	lock, me := LockPath(q.Home, q.ID), os.Getpid()
	tx, err := drafttx.Acquire(q.Root)
	if err != nil {
		return res, err
	}
	if err = draftmeta.GuardRecordLocked(q.Root, q.ID); err != nil {
		tx.Close()
		return res, err
	}
	if admission != nil {
		if err := admission.Confirm(); err != nil {
			tx.Close()
			return res, err
		}
	}
	if err := Take(lock, me); err != nil {
		tx.Close()
		if busy, ok := err.(*BusyError); ok {
			res.Code, res.Rung = CodeBusy, RungLock
			res.say("%s: %s", q.ID, busy.Error())
			return res, nil
		}
		return res, fmt.Errorf("замок %s не взят: %v", lock, err)
	}
	// Замок, переданный оболочке, команде уже не принадлежит, и Release его не
	// тронет. Снимается он тут только на ступенях без подъёма.
	defer Release(lock, me)
	if err := tx.Close(); err != nil {
		return res, err
	}

	if q.Handoff != "" {
		if err := q.prepareHandoff(h); err != nil {
			res.Code, res.Rung = CodeBusy, RungLock
			res.say("%s: %v", q.ID, err)
			return res, nil
		}
	}

	if q.AppServer != nil && q.AppServer.BeforeStart != nil {
		if err := q.AppServer.BeforeStart(); err != nil {
			return res, err
		}
	}

	if admission != nil {
		if err := admission.Confirm(); err != nil {
			return res, err
		}
	}
	tmux, _ := exec.LookPath("tmux")
	if q.AppServer != nil {
		tmux = ""
	}
	if tmux == "" {
		res.say("tmux не нашёлся в PATH: живого и нового окна не будет, лестница начинается с headless")
	} else if q.Handoff == "" && !q.prepareUI && !q.pendingUI && q.replyLive(tmux, &res) {
		res.Code, res.Rung = CodeRaised, RungLive
		if q.RecoveryAttempt != "" {
			res.Code = CodeBusy
		}
		return res, nil
	}
	if q.RecoveryAttempt != "" && tmux != "" {
		if exec.Command(tmux, "has-session", "-t", "=task-"+q.ID).Run() == nil {
			res.Code, res.Rung = CodeBusy, RungLive
			res.say("окно task-%s уже существует, восстановление запрещено", q.ID)
			return res, nil
		}
	}
	runner := filepath.Join(q.Devkit, filepath.FromSlash(TaskRunRel))
	switch {
	case !isFile(runner):
		res.say("оболочки %s нет: поднимать голову нечем", runner)
	case !found(head.Bin):
		res.say("клиент %s не нашёлся в PATH: поднимать голову нечем", head.Bin)
	default:
		q.pickModel(&res)
		if !diagnostic {
			if q.HandoffRetry {
				q.runID = old.ID
			} else {
				q.runID = newSessionID()
			}
			if q.runID == "" {
				return res, fmt.Errorf("не удалось создать ID запуска")
			}
			if q.ContinueStopped {
				state.State.Stopped = false
			}
			run := taskstate.Run{ID: q.runID, Harness: q.Harness, Model: q.Model, Attempt: q.RecoveryAttempt,
				Handoff: q.Handoff, HandoffPending: q.Handoff != "" && q.AppServer == nil}
			if retryBeforePass {
				h.Run = ""
			}
			if q.AppServer != nil {
				run.AppChat, run.AppRecovery = q.AppServer.Chat, !q.AppServer.ReplyOnce
				if resumeAfter {
					run.UIAfter = old.UIAfter
					run.AppRecoveryAttempts = old.AppRecoveryAttempts + 1
				}
				if q.AppServer.Recover {
					run.AppRecoveryAttempts = old.AppRecoveryAttempts
				}
				if q.AppServer.ReplyOnce && old != nil && old.AppChat == run.AppChat && old.AppRecoveryTerminal {
					run.AppRecoveryAttempts = old.AppRecoveryAttempts
					run.AppRecoveryTerminal, run.AppRecoveryWhy = true, old.AppRecoveryWhy
				}
			}
			if q.prepareUI && state.State.UIOrder == "" {
				order := q.Word()
				if len(order) > 32000 {
					return res, fmt.Errorf("заказ подготовки UI длиннее 32000 байт")
				}
				state.State.UIOrder = order
				q.pendingUI = true
			}
			if q.RetryUIOrder {
				state.State.UIDelivery = nil
			}
			if err = state.StartRun(run); err != nil {
				return res, err
			}
			if q.Handoff != "" {
				res.say("передача %s заказала запуск %s", q.Handoff, q.runID)
			}
		}

		if tmux != "" && q.newWindow(tmux, runner, head, lock, me, &res) {
			res.Code, res.Rung = CodeRaised, RungWindow
			return res, nil
		}
		if q.RecoveryAttempt != "" && tmux != "" {
			res.Code, res.Rung = CodeSetup, RungWindow
			res.say("окно восстановления не поднялось, печатный дубль не запускается")
			return res, nil
		}
		if !q.carried() {
			res.say("headless без носителя: ни заказа, ни адреса сессии, ни окна задачи в реестре, оболочку не спавню")
			break
		}
		if q.headless(runner, head, lock, me, &res) {
			res.Code, res.Rung = CodeRaised, RungHeadless
			return res, nil
		}
	}
	if q.Handoff != "" {
		res.Code, res.Rung = CodeSetup, RungLock
		return res, nil
	}
	res.Code, res.Rung = CodeCalled, RungCall
	q.callHuman(head, &res)
	return res, nil
}

func (q Request) automaticContinuation() bool {
	return q.AutomaticContinuation || q.Handoff != "" || q.RecoveryAttempt != "" || q.Order == "" || q.Order == "продолжай" ||
		strings.HasPrefix(q.Order, ReplyOrderPrefix) || strings.HasPrefix(q.Order, "продолжай "+q.ID+", эту строку ты уже вёл.")
}

// Preflight отвечает, есть ли чем поднять голову, не трогая ни замка, ни tmux:
// профиль с секцией [head], оболочка task-run.py и клиент в PATH. Нужна она
// тем, кто до подъёма снимает парковку строки (обход ждущих в taskctl, DK-932).
// Снятая впустую парковка оставила бы строку в работе без головы, а при
// отказе предполёта строка стоит в Blocked, и следующий обход повторит.
func Preflight(q Request) error {
	head, err := ReadHead(ProfilePath(q.Devkit, q.Harness))
	if err != nil {
		return err
	}
	runner := filepath.Join(q.Devkit, filepath.FromSlash(TaskRunRel))
	if !isFile(runner) {
		return fmt.Errorf("оболочки %s нет: поднимать голову нечем", runner)
	}
	if !found(head.Bin) {
		return fmt.Errorf("клиент %s не нашёлся в PATH: поднимать голову нечем", head.Bin)
	}
	return nil
}

// window это окно задачи из реестра: сессия, адрес и время записи.
type window struct{ sid, addr, at string }

// windows называет окна задачи из реестра, свежие первыми. Адрес это панель,
// а без неё имя tmux-сессии. Окно, чей адрес свежей записью занял другой
// разговор, в список не идёт.
func (q Request) windows() []window {
	recs := sessions.LoadAll(q.Home)
	id := strings.ToUpper(q.ID)
	var out []window
	for sid, rs := range recs {
		mine := false
		for _, r := range rs {
			if r.Task == id && ownSources[r.Source] {
				mine = true
			}
		}
		if !mine || sessions.Off(rs, id) {
			continue
		}
		last := sessions.Last(rs)
		addr, owner := last.Pane, sessions.PaneOwner(recs, last.Pane)
		if addr == "" {
			addr, owner = last.Tmux, sessions.TmuxOwner(recs, last.Tmux)
		}
		if addr == "" || owner != sid {
			continue
		}
		out = append(out, window{sid: sid, addr: addr, at: last.Time})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at > out[j].at })
	return out
}

// target это адрес для tmux -t: панель как есть, имя точным совпадением.
func target(addr string) string {
	if strings.HasPrefix(addr, "%") {
		return addr
	}
	return "=" + addr + ":"
}

// replyLive подаёт реплику в живое окно задачи. Правда значит, что реплика
// ушла.
func (q Request) replyLive(tmux string, res *Result) bool {
	for _, w := range q.windows() {
		t := target(w.addr)
		out, err := exec.Command(tmux, "display-message", "-p", "-t", t,
			"#{pane_dead} #{pane_current_command}").Output()
		if err != nil {
			if q.RecoveryAttempt != "" {
				res.say("состояние связанного окна не проверено, восстановление запрещено")
				return true
			}
			res.say("окно %s сессии %s в tmux уже нет", w.addr, w.sid)
			continue
		}
		f := strings.Fields(string(out))
		if q.RecoveryAttempt != "" && (len(f) < 2 || f[0] != "1") {
			res.say("связанное окно живо либо не определено, восстановление запрещено")
			return true
		}
		if len(f) < 2 || f[0] != "0" {
			res.say("панель %s сессии %s мертва", w.addr, w.sid)
			continue
		}
		if shells[strings.TrimPrefix(f[1], "-")] {
			res.say("в панели %s сессии %s голая оболочка %s, клиент там уже не стоит", w.addr, w.sid, f[1])
			continue
		}
		if err := sendKeys(tmux, t, q.Word()); err != nil {
			res.say("реплика в окно %s не подана: %v", w.addr, err)
			continue
		}
		res.say("голова %s жива в окне %s (сессия %s): подана реплика «%s»", q.ID, w.addr, w.sid, q.Word())
		return true
	}
	return false
}

// sendKeys подаёт строку в панель клавиатурой: литералом, а перевод строки
// отдельным нажатием с паузой. Enter в том же пакете обгоняет отрисовку поля,
// и клиент получает половину реплики (chats.go, task-run.py).
func sendKeys(tmux, t, text string) error {
	if out, err := exec.Command(tmux, "send-keys", "-t", t, "-l", text).CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	time.Sleep(250 * time.Millisecond)
	if out, err := exec.Command(tmux, "send-keys", "-t", t, "Enter").CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// runnerArgs это оболочка с задачей, корнем и заказами, без клиента.
func (q Request) runnerArgs(runner string, headless bool) []string {
	args := []string{"python3", runner, q.ID, "-C", q.Root, "--project", q.Project}
	if q.Order != "" {
		args = append(args, "--order", q.Order)
	}
	if q.Again != "" {
		args = append(args, "--again", q.Again)
	}
	if q.prepareUI {
		args = append(args, "--prepare-ui")
	}
	if q.pendingUI {
		args = append(args, "--pending-ui")
	}
	if q.AppServer != nil && q.AppServer.ReplyOnce {
		args = append(args, "--reply-once")
	}
	if headless {
		args = append(args, "--headless")
	}
	return args
}

// env это пары окружения головы. HOME называется явно: tmux-сервер, поднятый
// демоном, наследует чужой дом, а по нему оболочка ищет замок и реестр.
func (q Request) env(me int, name string) []string {
	pairs := []string{
		"HOME=" + q.Home,
		"PATH=" + os.Getenv("PATH"),
		"DEVKIT_TASK=" + q.ID,
		"DEVKIT_HARNESS=" + q.Harness,
		"DEVKIT_TASK_RUN_ID=" + q.runID,
		"DEVKIT_TASK_RUN_MODEL=" + q.Model,
		"DEVKIT_RECOVERY_ATTEMPT=" + q.RecoveryAttempt,
		LockFromEnv + "=" + fmt.Sprint(me),
	}
	if q.AppServer != nil && q.AppServer.Chat != "" {
		pairs = append(pairs, "DEVKIT_APP_TASK_CHAT="+q.AppServer.Chat)
		if q.AppServer.Recover {
			pairs = append(pairs, "DEVKIT_APP_TASK_RECOVER=1")
		} else {
			pairs = append(pairs, "DEVKIT_APP_TASK_RECOVER=")
		}
	}
	if name != "" {
		pairs = append(pairs, "DEVKIT_TMUX="+name)
	} else {
		pairs = append(pairs, "DEVKIT_HEADLESS=taskctl run")
	}
	if q.Hidden {
		pairs = append(pairs, "DEVKIT_HIDDEN=1")
	}
	return pairs
}

// newWindow поднимает окно tmux task-<ID> с оболочкой. Сессию живой головы
// команда называет сама и пишет её в реестр чатов с адресом окна, когда
// оболочка приняла замок.
func (q Request) newWindow(tmux, runner string, head Head, lock string, me int, res *Result) bool {
	name := "task-" + q.ID
	if exec.Command(tmux, "has-session", "-t", "="+name).Run() == nil {
		// Замок свободен, живого окна в реестре нет, а имя занято: это остаток
		// прошлой головы (оболочка убита, панель стоит). Второй головы тут нет.
		exec.Command(tmux, "kill-session", "-t", "="+name).Run()
		res.say("остаток окна %s снят: замок был свободен", name)
	}
	sid := ""
	if len(head.Session) > 0 {
		sid = newSessionID()
	}
	prefix := strings.TrimSpace(q.Prefix)
	if prefix != "" {
		prefix += " "
	}
	identity, _ := json.Marshal(append([]string{}, head.Session...))
	pairs := append(q.env(me, name), "DEVKIT_TASK_HEAD_SESSION="+sid,
		"DEVKIT_TASK_HEAD_SESSION_ARGS="+string(identity))
	cmd := envJoin(pairs) + " " + prefix +
		shellJoin(append(append(q.runnerArgs(runner, head.TurnEnd == TurnExit), "--"), head.Command(q.Model, sid, q.Name)...))
	out, err := exec.Command(tmux, "new-session", "-d", "-s", name, "-c", q.Root,
		"-P", "-F", "#{pane_id}", cmd).CombinedOutput()
	if err != nil {
		res.say("tmux не поднял окно %s: %v %s", name, err, strings.TrimSpace(string(out)))
		return false
	}
	pane := strings.TrimSpace(string(out))
	gone := func() bool { return exec.Command(tmux, "has-session", "-t", "="+name).Run() != nil }
	owner := WaitHandoff(lock, me, q.Adopt, gone)
	if owner == 0 {
		exec.Command(tmux, "kill-session", "-t", "="+name).Run()
		res.say("окно %s поднялось, а оболочка не приняла замок за %s: окно снято", name, q.Adopt)
		return false
	}
	// Запись ложится после передачи замка: сессия окна, где оболочка упала,
	// так и не родилась, и зов не должен предлагать её продолжить.
	if sid != "" {
		line := sessions.Line(time.Now(), sid, sessions.Bind{Task: q.ID, Project: q.Project,
			Tree: q.Root, Source: sessions.ByOrder, Tmux: name, Pane: pane}, "taskctl run")
		if err := sessions.Append(sessions.Path(q.Home), line); err != nil {
			res.say("запись реестра чатов про сессию %s не легла: %v", sid, err)
		}
	}
	tail := ""
	if sid != "" {
		tail = ", сессия " + sid
	}
	res.say("голова %s поднята в новом окне tmux %s (панель %s%s), оболочка pid %d", q.ID, name, pane, tail, owner)
	return true
}

// carried отвечает, есть ли у headless-головы носитель. Носитель это тот,
// кто её увидит и кому она нужна. Лестница выше уже проверила окно, без него
// голова видна только журналом, поэтому спавн стоит лишь при явном заказе.
// Заказ это метка Wanted команды run, приставка зовущего (дашборд поднимает
// так все свои головы, DK-935) или заказ словами (--order, --reply). Либо
// голову видно живой сессией зовущего либо окном задачи в реестре, чью
// работу она продолжит. В окружении без сессии харнеса и без реестра чатов
// посторонний спавн оболочки ждал бы принятия замка впустую, и лестница
// отступает к зову человека (DK-1562).
func (q Request) carried() bool {
	if q.Wanted || strings.TrimSpace(q.Prefix) != "" || q.Order != "" {
		return true
	}
	if os.Getenv(sessions.SessionEnv) != "" || len(q.windows()) > 0 {
		return true
	}
	return false
}

// headless поднимает оболочку отдельным процессом без окна: печатная череда,
// вывод в журнал ~/.devkit/heads/<ID>.log.
func (q Request) headless(runner string, head Head, lock string, me int, res *Result) bool {
	logPath := filepath.Join(q.Home, ".devkit", "heads", q.ID+".log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		res.say("журнал headless %s не завёлся: %v", logPath, err)
		return false
	}
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		res.say("журнал headless %s не открылся: %v", logPath, err)
		return false
	}
	defer f.Close()
	sid := ""
	if q.RecoveryAttempt != "" {
		if len(head.Session) == 0 {
			res.say("печатный клиент не поддерживает подтверждённый ID сессии восстановления")
			return false
		}
		sid = newSessionID()
		if sid == "" {
			res.say("ID печатного клиента не создан")
			return false
		}
	}
	cmd := q.headlessCmd(append(append(q.runnerArgs(runner, true), "--"), head.Command(q.Model, sid, q.Name)...))
	cmd.Dir = q.Root
	cmd.Env = append(os.Environ(), q.env(me, "")...)
	if sid != "" {
		identity, _ := json.Marshal(append([]string{}, head.Session...))
		cmd.Env = append(cmd.Env, "DEVKIT_TASK_HEAD_SESSION="+sid, "DEVKIT_TASK_HEAD_SESSION_ARGS="+string(identity))
	}

	cmd.Stdout, cmd.Stderr = f, f
	// Своя сессия процесса: голова переживает выход команды и не получает
	// сигналов её терминала.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		res.say("оболочка headless не запустилась: %v", err)
		return false
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	gone := func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
	owner := WaitHandoff(lock, me, q.Adopt, gone)
	if owner == 0 {
		cmd.Process.Kill()
		res.say("оболочка headless не приняла замок за %s, журнал %s", q.Adopt, logPath)
		return false
	}
	res.PID = owner
	res.say("голова %s поднята headless, оболочка pid %d, журнал %s", q.ID, owner, logPath)
	return true
}

// headlessCmd это процесс оболочки без окна. Приставку зовущего он получает
// той же дорогой, что и окно: шеллом, поверх пар подъёма (DK-935). В headless
// лестница падает, когда окно не встало, и путь с утилитами кита с настоящим
// домом нужен голове тут не меньше. Имя окна снимается последним: окна у
// такой головы нет, а DEVKIT_TMUX от зовущего или из приставки хук старта
// записал бы в реестр адресом, которого нет.
func (q Request) headlessCmd(args []string) *exec.Cmd {
	args = append([]string{"/usr/bin/env", "-u", "DEVKIT_TMUX"}, args...)
	prefix := strings.TrimSpace(q.Prefix)
	if prefix == "" {
		return exec.Command(args[0], args[1:]...)
	}
	return exec.Command("/bin/sh", "-c", "exec /usr/bin/env "+prefix+" "+shellJoin(args))
}

// Command это готовая команда подъёма для текста зова. Голове по лежащей
// реплике она несёт флаг --reply: без него человек поднял бы голову с обычным
// «продолжай», и на строке в Check с приёмкой та встала бы стопом до первого
// хода, а реплика так и лежала бы во входе.
func (q Request) Command() string {
	if strings.HasPrefix(q.Order, ReplyOrderPrefix) {
		return ReplyRunCommand(q.ID, q.Root)
	}
	return RunCommand(q.ID, q.Root)
}

// RunCommand это та же готовая команда подъёма для тех, у кого заказа на руках
// нет: команда в баннере обязана совпадать слово в слово с той, которой зовёт
// сама лестница.
func RunCommand(id, root string) string {
	return "taskctl run " + id + " -C " + shQuote(root)
}

// ReplyRunCommand это готовая команда подъёма головы по лежащей реплике для
// зовущих без заказа на руках: дашборд и тик сторожка зовут человека к реплике,
// которую некому забрать (DK-1194). Флаг --reply собирает заказ ReplyOrder
// сам, и только такую голову стоп ожидания человека пропускает к реплике.
// Копия шаблона в tools/devkitctl/lift.py (REPLY_RUN) держится сторожем пары
// в raise_test.go.
func ReplyRunCommand(id, root string) string {
	return RunCommand(id, root) + " --reply"
}

// ReplyOrderPrefix это начало заказа голове, поднятой лежащей репликой. По нему
// оболочка конвейера узнаёт такой заказ (REPLY_ORDER в
// kit/skills/board-task/task-run.py) и пропускает стоп ожидания человека только
// ему: голова с обычным «продолжай» при лежащей реплике встаёт стопом, как и
// прежде. Сторож пары лежит в raise_test.go.
const ReplyOrderPrefix = "Реплика человека лежит в чате задачи "

// ReplyOrder это заказ первого прохода головы, поднятой лежащей репликой
// (DK-1194). Слова «продолжай выполнение» тут не годятся: строка бывает и
// проверенной с приёмкой человека, и двигать её этот ход не должен. Дело хода
// это прочитать реплику, которую подаст подхват, и ответить человеку в ленту
// разговора. Заказ один на всех зовущих: дашборд берёт его отсюда, тик
// сторожка флагом `taskctl run --reply`, и второй копии текста нет ни на одном
// языке.
func ReplyOrder(id string) string {
	return ReplyOrderPrefix + id + ": её подаст подхват этим же ходом. " +
		"Ответь человеку в ленту разговора. Статус строки на доске не двигай, " +
		"пока человек сам не попросит"
}

// callHuman зовёт человека уведомителем: головы нет, и молчать об этом нельзя.
func (q Request) callHuman(head Head, res *Result) {
	why := strings.Join(res.Lines, "; ")
	text := fmt.Sprintf("голову %s поднять нечем: %s. Поднять руками: %s", q.ID, why, q.Command())
	if sid, _ := sessions.Load(q.Home).Leads(q.ID); sid != "" {
		if resume := head.ResumeCommand(sid, q.Model); len(resume) > 0 {
			text += "; продолжить прошлую сессию: cd " + shQuote(q.Root) + " && " + shellJoin(resume)
		}
	}
	res.say("%s", text)
	notifier := filepath.Join(q.Devkit, filepath.FromSlash(NotifierRel))
	if !isFile(notifier) {
		res.say("уведомителя %s нет: зов остался только в этом выводе", notifier)
		return
	}
	title := fmt.Sprintf("%s: %s голова не поднята", q.Project, q.ID)
	cmd := exec.Command("python3", notifier, "--reason", "run_stop", "--task", q.ID,
		"--project", q.Project, title, text)
	cmd.Dir = q.Root
	// Журнал уведомителя лежит в том же доме, что замок и реестр.
	cmd.Env = append(os.Environ(), "HOME="+q.Home)
	out, err := cmd.CombinedOutput()
	said := strings.TrimSpace(string(out))
	if err != nil {
		res.say("уведомитель отказал: %v %s", err, said)
		return
	}
	// Пропуск доставки (песочница, выключенный уведомитель) уведомитель
	// называет в stdout, и эти слова идут в вывод как есть.
	if said != "" {
		res.say("уведомитель: %s", said)
		return
	}
	res.say("уведомитель отработал, строка зова в ~/.devkit/notify.log")
}

// Devkit ищет дерево devkit с оболочкой конвейера: явная переменная
// DEVKIT_HOME, симлинк .devkit/devkit проекта (DK-193), сам корень, сосед
// проекта и путь из README. Пусто значит, что оболочки нет нигде.
func Devkit(root, home string) string {
	var cands []string
	if v := os.Getenv("DEVKIT_HOME"); v != "" {
		cands = append(cands, v)
	}
	cands = append(cands, filepath.Join(root, ".devkit", "devkit"), root,
		filepath.Join(filepath.Dir(root), "devkit"), filepath.Join(home, "projects", "devkit"))
	for _, c := range cands {
		if isFile(filepath.Join(c, filepath.FromSlash(TaskRunRel))) {
			if abs, err := filepath.Abs(c); err == nil {
				return abs
			}
			return c
		}
	}
	return ""
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func found(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

// shQuote квотит слово для шелла: команда окна уходит строкой, и пробел в
// пути рассыпал бы её на слова. Слово из безопасных знаков остаётся голым:
// готовую команду из зова читает и копирует человек.
func shQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./:%@+=,-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellJoin(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = shQuote(w)
	}
	return strings.Join(out, " ")
}

// envJoin это пары окружения перед командой шелла: имя как есть, значение в
// кавычках.
func envJoin(pairs []string) string {
	out := make([]string, len(pairs))
	for i, p := range pairs {
		k, v, _ := strings.Cut(p, "=")
		out[i] = k + "=" + shQuote(v)
	}
	return strings.Join(out, " ")
}

// newSessionID это UUID четвёртой версии, как их ждёт клиент в --session-id.
func newSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func (q Request) readHead() (Head, error) {
	if q.AppServer == nil {
		return ReadHead(ProfilePath(q.Devkit, q.Harness))
	}
	data, err := os.ReadFile(ProfilePath(q.Devkit, q.Harness))
	if err != nil {
		return Head{}, err
	}
	section, protocol := "", ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line
			continue
		}
		if section == "[hooks]" {
			key, value, ok := strings.Cut(line, "=")
			if ok && strings.TrimSpace(key) == "protocol" {
				protocol, err = parseStr(strings.TrimSpace(value))
				if err != nil {
					return Head{}, err
				}
			}
		}
	}
	if protocol != CodexAppProtocol || len(q.AppServer.Command) == 0 {
		return Head{}, fmt.Errorf("носитель app-server требует профиль protocol=codex и команду доставки")
	}
	return Head{Client: q.AppServer.Command, Bin: q.AppServer.Command[0], TurnEnd: TurnExit}, nil
}
