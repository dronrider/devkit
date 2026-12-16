package taskhead

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/peers"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskstate"
)

// Стенд лестницы. Настоящих tmux, клиента и оболочки тут нет: tmux играет
// шелл-стаб, клиент это пустой бинарь в PATH, оболочку task-run.py играет
// python-стаб, который принимает замок так же, как настоящая. PATH стенда
// собран из одного каталога стабов: системный tmux в него не попадает, и
// ступень «без tmux» разыгрывается отсутствием стаба.

// Стаб tmux ведёт состояние в каталоге $TMUX_STUB: sessions/<имя> это живая
// tmux-сессия, panes/<адрес> это ответ display-message («0 claude»), keys.log
// копит нажатия, calls.log все вызовы. new-session запускает команду окна
// фоном и печатает адрес панели, как с -P -F.
const tmuxStub = `#!/bin/sh
d="$TMUX_STUB"
echo "$*" >> "$d/calls.log"
case "$1" in
has-session)
  n="${3#=}"; [ -e "$d/sessions/$n" ] && exit 0; exit 1 ;;
display-message)
  f="${4#=}"; f="${f%:}"; f="${f#%}"
  [ -e "$d/panes/$f" ] || exit 1
  /bin/cat "$d/panes/$f"; exit 0 ;;
send-keys)
  shift; echo "$*" >> "$d/keys.log"; exit 0 ;;
new-session)
  if [ -e "$d/newfail" ]; then echo "сервер не встал" >&2; exit 1; fi
  : > "$d/sessions/$4"
  for last; do :; done
  /bin/sh -c "$last" > "$d/window.out" 2>&1 &
  echo "%9"; exit 0 ;;
kill-session)
  n="${3#=}"; /bin/rm -f "$d/sessions/$n"; exit 0 ;;
esac
exit 0
`

// Стаб оболочки: пишет свой вызов и окружение, принимает замок, когда в нём
// pid команды из DEVKIT_TASK_LOCK_FROM, и держит его RUNNER_HOLD секунд.
// RUNNER_MUTE играет оболочку, упавшую до замка.
const runnerStub = `import os, sys, time
home = os.environ["HOME"]
lock = os.path.join(home, ".devkit", "task-%s.lock" % sys.argv[1])
with open(os.path.join(home, "runner.log"), "a", encoding="utf-8") as f:
    f.write("%d %s\n" % (os.getpid(), " ".join(sys.argv[1:])))
    f.write("env tmux=%s headless=%s hidden=%s task=%s\n" % (
        os.environ.get("DEVKIT_TMUX", "-"), os.environ.get("DEVKIT_HEADLESS", "-"),
        os.environ.get("DEVKIT_HIDDEN", "-"), os.environ.get("DEVKIT_TASK", "-")))
if os.environ.get("RUNNER_MUTE"):
    sys.exit(0)
pid = os.path.join(lock, "pid")
with open(pid, encoding="utf-8") as f:
    owner = f.read().strip()
if owner == os.environ.get("DEVKIT_TASK_LOCK_FROM"):
    with open(pid + ".tmp", "w", encoding="utf-8") as f:
        f.write("%d\n" % os.getpid())
    os.replace(pid + ".tmp", pid)
time.sleep(float(os.environ.get("RUNNER_HOLD", "5")))
`

const notifyStub = `import os, sys
with open(os.path.join(os.environ["HOME"], "notify.log"), "a", encoding="utf-8") as f:
    f.write(" | ".join(sys.argv[1:]) + "\n")
`

const stubProfile = `[head]
client = ["claude", "--permission-mode", "auto"]
model = ["--model", "{model}"]
session = ["--session-id", "{session}"]
resume = ["claude", "--resume", "{session}"]
turn_end = "turn-mark"
`

type stand struct {
	t                          *testing.T
	home, devkit, root, bin, d string
}

func put(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// newStand собирает стенд. tmux и client говорят, есть ли стабы в PATH.
func newStand(t *testing.T, tmux, client bool) *stand {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 нет в PATH: стаб оболочки поднять нечем")
	}
	base := t.TempDir()
	s := &stand{t: t, home: filepath.Join(base, "home"), devkit: filepath.Join(base, "devkit"),
		root: filepath.Join(base, "proj"), bin: filepath.Join(base, "bin"), d: filepath.Join(base, "tmux")}
	for _, dir := range []string{s.home, s.root, filepath.Join(s.d, "sessions"), filepath.Join(s.d, "panes")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(s.root, "docs", "tasks", "DK-1.md"), "# DK-1: тест\n", 0o644)
	put(t, filepath.Join(s.bin, "python3"), "#!/bin/sh\nexec "+shQuote(py)+" \"$@\"\n", 0o755)
	if tmux {
		put(t, filepath.Join(s.bin, "tmux"), tmuxStub, 0o755)
	}
	if client {
		put(t, filepath.Join(s.bin, "claude"), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(s.devkit, filepath.FromSlash(TaskRunRel)), runnerStub, 0o644)
	put(t, filepath.Join(s.devkit, filepath.FromSlash(NotifierRel)), notifyStub, 0o644)
	put(t, ProfilePath(s.devkit, "stub"), stubProfile, 0o644)
	t.Setenv("PATH", s.bin)
	// Дом стенда и для всего, что уйдёт в подпроцесс мимо заказа: настоящий
	// дом стенду трогать нельзя.
	t.Setenv("HOME", s.home)
	t.Setenv("TMUX_STUB", s.d)
	t.Setenv("RUNNER_MUTE", "")
	// Стабы оболочки живут дольше подъёма, и до уборки каталога их надо снять.
	t.Cleanup(func() {
		for _, l := range s.lines("runner.log") {
			if pid, err := strconv.Atoi(strings.Fields(l)[0]); err == nil {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		time.Sleep(50 * time.Millisecond)
	})
	return s
}

func (s *stand) req() Request {
	return Request{ID: "DK-1", Root: s.root, Project: "proj", Home: s.home, Devkit: s.devkit,
		Harness: "stub", Adopt: 10 * time.Second}
}

func (s *stand) raise() Result {
	s.t.Helper()
	res, err := Raise(s.req())
	if err != nil {
		s.t.Fatal(err)
	}
	return res
}

func (s *stand) read(rel string) string {
	data, _ := os.ReadFile(filepath.Join(s.home, rel))
	return string(data)
}

func (s *stand) lines(rel string) []string {
	var out []string
	for _, l := range strings.Split(s.read(rel), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func (s *stand) tmux(rel string) string {
	data, _ := os.ReadFile(filepath.Join(s.d, rel))
	return string(data)
}

// register кладёт в реестр чатов запись сессии, как её пишет хук старта.
func (s *stand) register(ago time.Duration, sid, task, src, name, pane string) {
	s.t.Helper()
	line := fmt.Sprintf("%s сессия %s задача %s проект proj дерево %s транскрипт - источник %s повод startup tmux %s панель %s родитель -\n",
		time.Now().Add(-ago).Format("2006-01-02T15:04:05"), sid, task, s.root, src, name, pane)
	f, err := os.OpenFile(filepath.Join(s.home, ".devkit", "sessions.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		os.MkdirAll(filepath.Join(s.home, ".devkit"), 0o755)
		f, err = os.OpenFile(filepath.Join(s.home, ".devkit", "sessions.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			s.t.Fatal(err)
		}
	}
	f.WriteString(line)
	f.Close()
}

func (s *stand) pane(addr, answer string) {
	put(s.t, filepath.Join(s.d, "panes", strings.TrimPrefix(addr, "%")), answer+"\n", 0o644)
}

func (s *stand) lockGone() bool {
	_, err := os.Stat(LockPath(s.home, "DK-1"))
	return os.IsNotExist(err)
}

func (s *stand) why(res Result) string {
	return fmt.Sprintf("код %d, ступень %s, ход:\n%s\nвызовы tmux:\n%s\nоболочка:\n%s",
		res.Code, res.Rung, strings.Join(res.Lines, "\n"), s.tmux("calls.log"), s.read("runner.log"))
}

// Ступень 1: живое окно задачи получает реплику, нового окна не заводится.
func TestLiveWindowGetsReply(t *testing.T) {
	s := newStand(t, true, true)
	s.register(time.Minute, "S1", "DK-1", "дерево", "-", "%3")
	s.pane("%3", "0 claude")
	res := s.raise()
	if res.Code != CodeRaised || res.Rung != RungLive {
		t.Fatal(s.why(res))
	}
	keys := s.tmux("keys.log")
	if !strings.Contains(keys, "-t %3 -l Продолжай выполнение DK-1") || !strings.Contains(keys, "-t %3 Enter") {
		t.Fatalf("реплика не подана в панель %%3:\n%s", keys)
	}
	if strings.Contains(s.tmux("calls.log"), "new-session") {
		t.Fatalf("при живом окне заведено новое:\n%s", s.why(res))
	}
	if !s.lockGone() {
		t.Fatal("после реплики замок остался висеть")
	}
}

// Окно, поднятое дашбордом, адресуется именем, когда панели в записи нет.
func TestLiveWindowByName(t *testing.T) {
	s := newStand(t, true, true)
	s.register(time.Minute, "S1", "DK-1", "заказ", "task-DK-1", "-")
	s.pane("task-DK-1", "0 python3")
	res := s.raise()
	if res.Rung != RungLive || !strings.Contains(s.tmux("keys.log"), "-t =task-DK-1: -l") {
		t.Fatal(s.why(res))
	}
}

// Голая оболочка в панели и панель, занятая другим разговором, живым окном
// задачи не считаются, и лестница идёт к новому окну.
func TestStaleWindowsAreSkipped(t *testing.T) {
	cases := map[string]func(s *stand){
		"оболочка": func(s *stand) {
			s.register(time.Minute, "S1", "DK-1", "дерево", "-", "%3")
			s.pane("%3", "0 zsh")
		},
		"чужой хозяин": func(s *stand) {
			s.register(2*time.Minute, "S1", "DK-1", "дерево", "-", "%3")
			s.register(time.Minute, "S2", "DK-7", "дерево", "-", "%3")
			s.pane("%3", "0 claude")
		},
		"мёртвая панель": func(s *stand) {
			s.register(time.Minute, "S1", "DK-1", "дерево", "-", "%3")
			s.pane("%3", "1 claude")
		},
		"работа диспетчера": func(s *stand) {
			s.register(time.Minute, "S1", "DK-1", "работа", "-", "%3")
			s.pane("%3", "0 claude")
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			s := newStand(t, true, true)
			setup(s)
			res := s.raise()
			if res.Rung != RungWindow {
				t.Fatal(s.why(res))
			}
			if s.tmux("keys.log") != "" {
				t.Fatalf("реплика ушла в чужое окно:\n%s", s.tmux("keys.log"))
			}
		})
	}
}

// Ступень 2: новое окно с оболочкой, сессия в реестре с адресом окна, замок
// у оболочки.
func TestNewWindowRaisesShell(t *testing.T) {
	s := newStand(t, true, true)
	res := s.raise()
	if res.Code != CodeRaised || res.Rung != RungWindow {
		t.Fatal(s.why(res))
	}
	run := s.lines("runner.log")
	if len(run) < 2 || !strings.Contains(run[0], "DK-1 -C "+s.root+" --project proj -- claude --permission-mode auto --session-id ") {
		t.Fatalf("оболочка поднята не той командой:\n%s", s.why(res))
	}
	if !strings.Contains(run[1], "tmux=task-DK-1") || strings.Contains(run[0], "--headless") {
		t.Fatalf("окружение окна: %s", run[1])
	}
	pid, _ := strconv.Atoi(strings.Fields(run[0])[0])
	if Owner(LockPath(s.home, "DK-1")) != pid {
		t.Fatalf("замок не у оболочки: владелец %d, оболочка %d", Owner(LockPath(s.home, "DK-1")), pid)
	}
	reg := s.read(".devkit/sessions.log")
	sid := run[0][strings.Index(run[0], "--session-id ")+len("--session-id "):]
	command := s.tmux("calls.log")
	if !strings.Contains(command, "DEVKIT_TASK_HEAD_SESSION="+sid) ||
		!strings.Contains(command, `DEVKIT_TASK_HEAD_SESSION_ARGS='["--session-id","{session}"]'`) {
		t.Fatalf("оболочка не получила контракт смены идентичности:\n%s", command)
	}
	if !strings.Contains(reg, "сессия "+sid+" задача DK-1 ") || !strings.Contains(reg, "tmux task-DK-1 панель %9") {
		t.Fatalf("реестр чатов без адреса поднятой сессии %s:\n%s", sid, reg)
	}
}

// Приставка зовущего встаёт в команду окна за парами подъёма: её пары
// перекрывают пары подъёма, и оболочка видит в окружении их (DK-935).
func TestNewWindowPrefixFollowsPairs(t *testing.T) {
	s := newStand(t, true, true)
	q := s.req()
	q.Prefix = "DEVKIT_TMUX=приставка "
	res, err := Raise(q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rung != RungWindow {
		t.Fatal(s.why(res))
	}
	call := s.tmux("calls.log")
	lock, prefix := strings.Index(call, LockFromEnv+"="), strings.Index(call, "DEVKIT_TMUX=приставка python3 ")
	if lock < 0 || prefix < lock {
		t.Fatalf("приставка стоит не за парами подъёма:\n%s", call)
	}
	run := s.lines("runner.log")
	if len(run) < 2 || !strings.Contains(run[1], "tmux=приставка") {
		t.Fatalf("пара приставки не перекрыла пару подъёма: %v", run)
	}
}

// Окно не встало, и лестница ушла в headless: приставка зовущего едет и туда,
// поверх пар подъёма, а имя окна снимается, окна у такой головы нет (DK-935).
func TestHeadlessPrefixFollowsPairs(t *testing.T) {
	s := newStand(t, true, true)
	put(t, filepath.Join(s.d, "newfail"), "", 0o644)
	t.Setenv("DEVKIT_TMUX", "окно-зовущего")
	q := s.req()
	q.Prefix = "/usr/bin/env -u DEVKIT_HIDDEN DEVKIT_HEADLESS=приставка DEVKIT_TMUX=окно-приставки DEVKIT_TASK='DK 1' "
	res, err := Raise(q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rung != RungHeadless {
		t.Fatal(s.why(res))
	}
	run := s.lines("runner.log")
	if len(run) < 2 || !strings.Contains(run[0], "--headless") {
		t.Fatalf("оболочка поднята не headless: %v", run)
	}
	if want := "env tmux=- headless=приставка hidden=- task=DK 1"; run[1] != want {
		t.Fatalf("окружение headless-головы %q, ждал %q", run[1], want)
	}
}

// Без приставки headless-голова тоже не несёт чужого имени окна. Носителем
// головы здесь явный заказ: без метки подъём в голом окружении отступил бы
// раньше спавна (DK-1562).
func TestHeadlessDropsCallerWindow(t *testing.T) {
	s := newStand(t, true, true)
	put(t, filepath.Join(s.d, "newfail"), "", 0o644)
	t.Setenv("DEVKIT_TMUX", "окно-зовущего")
	q := s.req()
	q.Wanted = true
	res, err := Raise(q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rung != RungHeadless {
		t.Fatal(s.why(res))
	}
	run := s.lines("runner.log")
	if len(run) < 2 || !strings.Contains(run[1], "tmux=- headless=taskctl run") {
		t.Fatalf("окружение headless-головы без приставки: %v", run)
	}
}

// Имя профиля: названное зовущим, иначе из окружения, иначе default машинного
// слоя. Здесь порядок шагов, источник default проверяет profile_test.
func TestHarnessName(t *testing.T) {
	t.Setenv(HarnessEnv, "")
	t.Setenv("PATH", t.TempDir())
	if got := HarnessName(""); got != DefaultHarness {
		t.Errorf("без имени и окружения %q, ждал %q", got, DefaultHarness)
	}
	t.Setenv(HarnessEnv, "из-окружения")
	if got := HarnessName(" "); got != "из-окружения" {
		t.Errorf("без имени %q, ждал имя из окружения", got)
	}
	if got := HarnessName(" названный "); got != "названный" {
		t.Errorf("названное имя %q не перебило окружение", got)
	}
}

// Срок передачи замка: пусто это умолчание, число это секунды, прочее отказ.
func TestAdoptWait(t *testing.T) {
	t.Setenv(AdoptEnv, "")
	if d, err := AdoptWait(); d != 0 || err != nil {
		t.Errorf("без переменной %v %v, ждал ноль без ошибки", d, err)
	}
	t.Setenv(AdoptEnv, "2")
	if d, err := AdoptWait(); d != 2*time.Second || err != nil {
		t.Errorf("две секунды прочитаны как %v %v", d, err)
	}
	t.Setenv(AdoptEnv, "полминуты")
	if _, err := AdoptWait(); err == nil || !strings.Contains(err.Error(), AdoptEnv) {
		t.Errorf("негодный срок не отбит: %v", err)
	}
}

// Второй вызов при занятом замке это отказ, вторая голова не встаёт.
func TestBusyLockRefusesSecondHead(t *testing.T) {
	s := newStand(t, true, true)
	first := s.raise()
	if first.Rung != RungWindow {
		t.Fatal(s.why(first))
	}
	second := s.raise()
	if second.Code != CodeBusy || second.Rung != RungLock {
		t.Fatalf("второй вызов не отказал:\n%s", s.why(second))
	}
	if n := strings.Count(s.tmux("calls.log"), "new-session"); n != 1 {
		t.Fatalf("окон заведено %d, жду одно", n)
	}
	if len(s.lines("runner.log")) != 2 {
		t.Fatalf("оболочек поднято больше одной:\n%s", s.read("runner.log"))
	}
}

// Ступень 3: без tmux голова поднимается headless той же оболочкой. Носитель
// головы здесь явный заказ команды run: без метки в окружении без tmux
// лестница отступает к зову человека (DK-1562).
func TestNoTmuxGoesHeadless(t *testing.T) {
	s := newStand(t, false, true)
	q := s.req()
	q.Wanted = true
	res, err := Raise(q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Code != CodeRaised || res.Rung != RungHeadless {
		t.Fatal(s.why(res))
	}
	run := s.lines("runner.log")
	if len(run) < 2 || !strings.Contains(run[0], "--headless -- claude --permission-mode auto") ||
		strings.Contains(run[0], "--session-id") || !strings.Contains(run[1], "headless=taskctl run") {
		t.Fatalf("headless поднят не той командой:\n%s", s.why(res))
	}
	if _, err := os.Stat(filepath.Join(s.home, ".devkit", "heads", "DK-1.log")); err != nil {
		t.Fatalf("журнала headless нет: %v", err)
	}
}

// Окно не поднялось, и лестница спускается на headless. Носитель головы
// явный заказ, без него спавна бы не было (DK-1562).
func TestWindowFailureFallsToHeadless(t *testing.T) {
	s := newStand(t, true, true)
	put(t, filepath.Join(s.d, "newfail"), "", 0o644)
	q := s.req()
	q.Wanted = true
	res, err := Raise(q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rung != RungHeadless || !strings.Contains(strings.Join(res.Lines, "\n"), "tmux не поднял окно task-DK-1") {
		t.Fatal(s.why(res))
	}
}

// Явный заказ открывает headless и в голом окружении: метка Wanted поднимает
// голову без окна и без сессии зовущего (DK-1562).
func TestHeadlessCarriedByExplicitOrder(t *testing.T) {
	s := newStand(t, false, true)
	q := s.req()
	q.Adopt = 10 * time.Second
	q.Wanted = true
	res, err := Raise(q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Code != CodeRaised || res.Rung != RungHeadless {
		t.Fatalf("голова по явному заказу не поднялась:\n%s", s.why(res))
	}
	if run := s.lines("runner.log"); len(run) < 1 || !strings.Contains(run[0], "--headless") {
		t.Fatalf("оболочка headless не запущена:\n%s", s.why(res))
	}
}

// Ступень 4: без клиента зовётся человек строкой с готовой командой и
// командой продолжения прошлой сессии.
func TestNoClientCallsHuman(t *testing.T) {
	s := newStand(t, true, false)
	s.register(time.Hour, "S1", "DK-1", "дерево", "-", "-")
	res := s.raise()
	if res.Code != CodeCalled || res.Rung != RungCall {
		t.Fatal(s.why(res))
	}
	note := s.read("notify.log")
	for _, want := range []string{"--reason | run_stop", "--task | DK-1", "клиент claude не нашёлся в PATH",
		"taskctl run DK-1 -C " + s.root, "cd " + s.root + " && claude --resume S1"} {
		if !strings.Contains(note, want) {
			t.Fatalf("в зове нет %q:\n%s", want, note)
		}
	}
	if strings.Contains(note, "--reply") {
		t.Fatalf("обычному заказу зов приписал подъём по реплике:\n%s", note)
	}
	if s.read("runner.log") != "" || strings.Contains(s.tmux("calls.log"), "new-session") {
		t.Fatalf("без клиента голова всё равно поднималась:\n%s", s.why(res))
	}
	if !s.lockGone() {
		t.Fatal("после зова замок остался висеть")
	}
}

// Голову по лежащей реплике зов человеку предлагает поднять с --reply (DK-1194):
// команда без флага подняла бы голову с обычным «продолжай», и на строке в Check
// с приёмкой та встала бы стопом до первого хода, а реплика лежала бы дальше.
func TestReplyOrderCallsHumanWithReplyCommand(t *testing.T) {
	s := newStand(t, true, false)
	q := s.req()
	q.Order = ReplyOrder(q.ID)
	res, err := Raise(q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Code != CodeCalled || res.Rung != RungCall {
		t.Fatal(s.why(res))
	}
	note := s.read("notify.log")
	if !strings.Contains(note, "taskctl run DK-1 -C "+s.root+" --reply") {
		t.Fatalf("в зове по реплике нет команды с --reply:\n%s", note)
	}
}

// Оболочка, не принявшая замок, это провал ступени: окно снимается, headless
// тоже не встаёт, и дело кончается зовом.
func TestShellWithoutLockEndsInCall(t *testing.T) {
	s := newStand(t, true, true)
	t.Setenv("RUNNER_MUTE", "1")
	q := s.req()
	q.Adopt = 500 * time.Millisecond
	res, err := Raise(q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Code != CodeCalled || !strings.Contains(s.tmux("calls.log"), "kill-session -t =task-DK-1") {
		t.Fatal(s.why(res))
	}
	if !strings.Contains(s.read("notify.log"), "не приняла замок") {
		t.Fatalf("зов не называет причину:\n%s", s.read("notify.log"))
	}
}

// Сломанная раскладка это ошибка, а не зов: профиля без [head] нет смысла
// обходить лестницей.
func TestMissingHeadSectionIsSetupError(t *testing.T) {
	s := newStand(t, true, true)
	put(t, ProfilePath(s.devkit, "stub"), "[detect]\n", 0o644)
	if _, err := Raise(s.req()); err == nil || !strings.Contains(err.Error(), "нет секции [head]") {
		t.Fatalf("жду отказ раскладки, а пришло %v", err)
	}
}

// Предполёт обхода ждущих (DK-932) называет, чем голову поднимать нечего, до
// снятия парковки, и не трогает ни замка, ни tmux.
func TestPreflight(t *testing.T) {
	s := newStand(t, true, true)
	if err := Preflight(s.req()); err != nil {
		t.Fatalf("исправный стенд отбит предполётом: %v", err)
	}
	client := filepath.Join(s.bin, "claude")
	os.Remove(client)
	if err := Preflight(s.req()); err == nil || !strings.Contains(err.Error(), "клиент claude не нашёлся") {
		t.Fatalf("без клиента жду отказ, а пришло %v", err)
	}
	put(t, client, "#!/bin/sh\nexit 0\n", 0o755)
	runner := filepath.Join(s.devkit, filepath.FromSlash(TaskRunRel))
	os.Remove(runner)
	if err := Preflight(s.req()); err == nil || !strings.Contains(err.Error(), "оболочки") {
		t.Fatalf("без оболочки жду отказ, а пришло %v", err)
	}
	put(t, runner, runnerStub, 0o644)
	put(t, ProfilePath(s.devkit, "stub"), "[detect]\n", 0o644)
	if err := Preflight(s.req()); err == nil || !strings.Contains(err.Error(), "нет секции [head]") {
		t.Fatalf("без [head] жду отказ, а пришло %v", err)
	}
	if s.tmux("calls.log") != "" || !s.lockGone() {
		t.Fatalf("предполёт тронул tmux или замок: %q", s.tmux("calls.log"))
	}
}

func TestDevkitLookup(t *testing.T) {
	base := t.TempDir()
	proj := filepath.Join(base, "proj")
	dk := filepath.Join(base, "devkit")
	put(t, filepath.Join(dk, filepath.FromSlash(TaskRunRel)), "", 0o644)
	os.MkdirAll(proj, 0o755)
	t.Setenv("DEVKIT_HOME", "")
	if got := Devkit(proj, filepath.Join(base, "home")); got != dk {
		t.Fatalf("сосед проекта не найден: %q", got)
	}
	if got := Devkit(filepath.Join(base, "other", "x"), filepath.Join(base, "home")); got != "" {
		t.Fatalf("devkit найден там, где его нет: %q", got)
	}
}

// DK-932, замечание ревью: без модели в заказе лестница спрашивает вердикт
// перед стартом нового клиента и приставляет модель к его команде. Занятому
// замку и живому окну вердикт не нужен, явная модель сильнее вердикта, отказ
// вердикта оставляет клиенту его умолчание и называется в выводе.
func TestPickOnlyForNewClient(t *testing.T) {
	asked := 0
	pick := func() (string, error) { asked++; return "sonnet", nil }

	s := newStand(t, true, true)
	q := s.req()
	q.Pick = pick
	res, err := Raise(q)
	if err != nil || res.Rung != RungWindow || asked != 1 ||
		!strings.Contains(s.read("runner.log"), "-- claude --permission-mode auto --model sonnet --session-id ") ||
		!strings.Contains(strings.Join(res.Lines, "\n"), "модель sonnet по вердикту agentctl pick") {
		t.Fatalf("модель вердикта не дошла до окна, вопросов %d, ошибка %v:\n%s", asked, err, s.why(res))
	}
	if res, _ := Raise(q); res.Rung != RungLock || asked != 1 {
		t.Fatalf("занятый замок спросил вердикт, вопросов %d:\n%s", asked, s.why(res))
	}

	live := newStand(t, true, true)
	live.register(time.Minute, "S1", "DK-1", "дерево", "-", "%3")
	live.pane("%3", "0 claude")
	q = live.req()
	q.Pick = pick
	if res, _ := Raise(q); res.Rung != RungLive || asked != 1 {
		t.Fatalf("живое окно спросило вердикт, вопросов %d:\n%s", asked, live.why(res))
	}

	named := newStand(t, true, true)
	q = named.req()
	q.Model, q.Pick = "haiku", pick
	if res, _ := Raise(q); asked != 1 || !strings.Contains(named.read("runner.log"), "--model haiku --session-id ") {
		t.Fatalf("явная модель не сильнее вердикта, вопросов %d:\n%s", asked, named.why(res))
	}

	broken := newStand(t, true, true)
	q = broken.req()
	q.Pick = func() (string, error) { return "", fmt.Errorf("вердикт сломан") }
	res, _ = Raise(q)
	if res.Rung != RungWindow || strings.Contains(broken.read("runner.log"), "--model") ||
		!strings.Contains(strings.Join(res.Lines, "\n"), "клиент стартует на своём умолчании: вердикт сломан") {
		t.Fatalf("отказ вердикта не оставил клиенту умолчание:\n%s", broken.why(res))
	}
}

// Готовая команда подъёма одна на всех, кто зовёт человека руками: сама
// лестница последней ступенью и дашборд с недоставленной репликой (DK-1194).
// Разойдись эти две строки, человек копировал бы из баннера команду, не
// совпадающую с той, что зовёт лестница.
func TestRunCommandIsOneForAllCallers(t *testing.T) {
	q := Request{ID: "DK-1", Root: "/tmp/чужой проект"}
	want := RunCommand(q.ID, q.Root)
	if got := q.Command(); got != want {
		t.Fatalf("лестница зовёт %q, а зовущий без заказа %q", got, want)
	}
	if !strings.Contains(want, "taskctl run DK-1 -C ") {
		t.Fatalf("в команде нет подъёма задачи: %q", want)
	}
	if strings.Contains(want, "-C /tmp/чужой проект") {
		t.Fatalf("путь с пробелом уехал без кавычек: %q", want)
	}
}

// Готовая команда подъёма по лежащей реплике одна на всех, кто зовёт к ней
// человека: лестница с заказом ReplyOrder, дашборд (nolead.go, chat.go) и тик
// сторожка (lift.py), у которого своя копия шаблона на другом языке (DK-1194).
// Разойдись копии, человек скопировал бы из баннера команду без --reply, и на
// строке в Check с приёмкой голова встала бы стопом до первого хода.
func TestReplyRunCommandIsOneForAllCallers(t *testing.T) {
	q := Request{ID: "DK-1", Root: "/tmp/proj", Order: ReplyOrder("DK-1")}
	want := ReplyRunCommand(q.ID, q.Root)
	if got := q.Command(); got != want {
		t.Fatalf("лестница по реплике зовёт %q, а зовущий без заказа %q", got, want)
	}
	if !strings.HasPrefix(want, RunCommand(q.ID, q.Root)) || !strings.HasSuffix(want, " --reply") {
		t.Fatalf("команда по реплике это не команда подъёма с флагом --reply: %q", want)
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "tools", "devkitctl", "lift.py"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^REPLY_RUN = "([^"]+)"`).FindSubmatch(src)
	if m == nil {
		t.Fatal("в tools/devkitctl/lift.py нет шаблона REPLY_RUN, тик зовёт человека своей командой")
	}
	tmpl := string(m[1])
	if strings.Count(tmpl, "%s") != 2 {
		t.Fatalf("шаблон тика ждёт не две подстановки, ID и корень: %q", tmpl)
	}
	got := strings.Replace(strings.Replace(tmpl, "%s", q.ID, 1), "%s", q.Root, 1)
	if got != want {
		t.Fatalf("тик зовёт человека командой %q, а лестница %q", got, want)
	}
}

// Заказ головы по лежащей реплике один на всех: дашборд и тик берут его у
// ReplyOrder, а оболочка конвейера узнаёт его по началу строки и только ему
// пропускает стоп ожидания человека (DK-1194). Разойдись начало заказа с
// константой оболочки, стоп прошла бы любая голова либо не прошла бы ни одна,
// и ни один тест по отдельности этого не увидел бы.
func TestReplyOrderIsOneForShellAndCallers(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(TaskRunRel)))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^REPLY_ORDER = "([^"]+)"`).FindSubmatch(src)
	if m == nil {
		t.Fatalf("в %s нет константы REPLY_ORDER, оболочка заказ по реплике не узнает", TaskRunRel)
	}
	if got := string(m[1]); got != ReplyOrderPrefix {
		t.Fatalf("оболочка ждёт заказ с %q, а лестница шлёт %q", got, ReplyOrderPrefix)
	}
	order := ReplyOrder("DK-1")
	if !strings.HasPrefix(order, ReplyOrderPrefix) || !strings.Contains(order, "DK-1") {
		t.Fatalf("заказ не начинается своим началом либо не называет задачу: %q", order)
	}
	if !strings.Contains(order, "Статус строки на доске не двигай") {
		t.Fatalf("заказ не держит инвариант границ, статус строки: %q", order)
	}
}

// Разряд кода выхода: журнал запусков печатает его, stats по нему делит
// штатный отворот и поломку.
func TestExitClass(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{CodeRaised, "успех"},
		{CodeCalled, "отворот"},
		{CodeBusy, "отворот"},
		{CodeSetup, "поломка"},
		{7, "поломка"},
	}
	for _, c := range cases {
		if got := ExitClass(c.code); got != c.want {
			t.Errorf("ExitClass(%d) = %q, жду %q", c.code, got, c.want)
		}
	}
}

func TestRaiseLockedDraftBeforeLaunch(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "docs", "tasks", "drafts", "XR-1.md")
	put(t, path, "# запись\nзамок: locked\n", 0600)
	called := false
	_, err := Raise(Request{Root: root, ID: "XR-1", Pick: func() (string, error) { called = true; return "", nil }})
	if err == nil || !strings.Contains(err.Error(), "ждёт локальную модель") || called {
		t.Fatalf("error %v, picked %v", err, called)
	}
}

func TestRaiseReservesBeforeClientStart(t *testing.T) {
	s := newStand(t, true, true)
	reached := make(chan struct{})
	release := make(chan struct{})
	q := s.req()
	q.Pick = func() (string, error) { close(reached); <-release; return "", nil }
	done := make(chan error, 1)
	go func() { _, err := Raise(q); done <- err }()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("start did not reach pick")
	}
	lock, err := drafttx.Acquire(s.root)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	if _, err := os.Stat(LockPath(s.home, q.ID)); err != nil {
		lock.Close()
		close(release)
		t.Fatalf("starting marker missing: %v", err)
	}
	lock.Close()
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("start stuck")
	}
}

func TestStoppedTaskNeedsExplicitContinuation(t *testing.T) {
	s := newStand(t, true, true)
	if err := taskstate.SetStopped(s.home, s.root, "DK-1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := Raise(s.req()); err == nil {
		t.Fatal("ручная остановка обойдена")
	}
	if got := s.tmux("calls.log"); strings.Contains(got, "new-session") {
		t.Fatal("остановленная задача поднята")
	}
	q := s.req()
	q.ContinueStopped = true
	result, err := Raise(q)
	if err != nil || result.Code != 0 {
		t.Fatalf("%+v %v", result, err)
	}
}

func TestRecoveryRejectsChangedOriginalRunBeforeLaunch(t *testing.T) {
	s := newStand(t, true, true)
	q := s.req()
	q.RecoveryAttempt = "RV-11111111111111111111111111111111"
	q.PreviousRun = "unknown"
	if _, err := Raise(q); err == nil {
		t.Fatal("неизвестный исходный запуск разрешён")
	}
	if got := s.tmux("calls.log"); strings.Contains(got, "new-session") {
		t.Fatal("неизвестный запуск поднят")
	}
}

func recoveryRequest(t *testing.T, s *stand) Request {
	t.Helper()
	g, err := taskstate.Acquire(s.home, s.root, "DK-1")
	if err != nil {
		t.Fatal(err)
	}
	if err = g.Start("original", "stub", "strong", ""); err != nil {
		t.Fatal(err)
	}
	g.State.Run.PID, g.State.Run.Group = 999999999, 999999999
	if err = g.Save(); err != nil {
		t.Fatal(err)
	}
	g.Close()
	lock := LockPath(s.home, "DK-1")
	if err = os.MkdirAll(lock, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(lock, "pid"), []byte("999999999\n"), 0600); err != nil {
		t.Fatal(err)
	}
	q := s.req()
	q.Model, q.Order = "strong", "synthetic restore"
	q.PreviousRun = "original"
	q.RecoveryAttempt = "RV-11111111111111111111111111111111"
	return q
}

func TestRecoveryDoesNotSendToLiveWindow(t *testing.T) {
	s := newStand(t, true, true)
	q := recoveryRequest(t, s)
	s.register(0, "alive-session", "DK-1", "заказ", "chat-DK-1", "%77")
	s.pane("%77", "0 claude")
	result, err := Raise(q)
	if err != nil || result.Code != CodeBusy {
		t.Fatalf("%+v %v", result, err)
	}
	if got := s.tmux("keys.log"); got != "" {
		t.Fatal("реплика ушла живой работе: " + got)
	}
	if got := s.tmux("calls.log"); strings.Contains(got, "kill-session") || strings.Contains(got, "new-session") {
		t.Fatal(got)
	}
}

func TestRecoveryDoesNotReplaceNamedWindow(t *testing.T) {
	s := newStand(t, true, true)
	q := recoveryRequest(t, s)
	if err := os.WriteFile(filepath.Join(s.d, "sessions", "task-DK-1"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := Raise(q)
	if err != nil || result.Code != CodeBusy {
		t.Fatalf("%+v %v", result, err)
	}
	if got := s.tmux("calls.log"); strings.Contains(got, "kill-session") || strings.Contains(got, "new-session") {
		t.Fatal(got)
	}
}

func TestRecoveryDoesNotFallBackAfterTmuxFailure(t *testing.T) {
	s := newStand(t, true, true)
	q := recoveryRequest(t, s)
	if err := os.WriteFile(filepath.Join(s.d, "newfail"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := Raise(q)
	if err != nil || result.Code != CodeSetup {
		t.Fatalf("%+v %v", result, err)
	}
	if got := s.read("runner.log"); got != "" {
		t.Fatal("печатный дубль поднят: " + got)
	}
}

func TestAppServerCarrierKeepsSharedLock(t *testing.T) {
	s := newStand(t, true, true)
	put(t, ProfilePath(s.devkit, "codex"), "[hooks]\nprotocol = \"codex\"\n", 0644)
	q := s.req()
	q.Harness = "codex"
	q.Wanted = true
	q.AppServer = &AppServerCarrier{Command: []string{"python3", "bridge.py"}}
	res, err := Raise(q)
	if err != nil || res.Code != CodeRaised || res.Rung != RungHeadless || res.PID <= 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if strings.Contains(s.tmux("calls.log"), "new-session") {
		t.Fatal("app-server поднят в tmux")
	}
	duplicate, err := Raise(q)
	if err != nil || duplicate.Code != CodeBusy {
		t.Fatalf("второй carrier: %+v %v", duplicate, err)
	}
}

func TestAppServerCarrierRequiresCodexProtocol(t *testing.T) {
	s := newStand(t, false, true)
	q := s.req()
	q.AppServer = &AppServerCarrier{Command: []string{"python3", "bridge.py"}}
	if _, err := Raise(q); err == nil || !strings.Contains(err.Error(), "protocol=codex") {
		t.Fatalf("обход профиля: %v", err)
	}
	if Owner(LockPath(s.home, q.ID)) != 0 {
		t.Fatal("замок взят до проверки протокола")
	}
}

func TestContinuationExpectedRunPreservesStoppedState(t *testing.T) {
	s := newStand(t, true, true)
	g, err := taskstate.Acquire(s.home, s.root, "DK-1")
	if err != nil {
		t.Fatal(err)
	}
	if err = g.Start("original", "codex", "model", ""); err != nil {
		t.Fatal(err)
	}
	g.State.Stopped = true
	if err = g.Save(); err != nil {
		t.Fatal(err)
	}
	g.Close()
	q := s.req()
	q.ExpectedRun = "replaced"
	q.ContinueStopped = true
	if _, err := Raise(q); err == nil {
		t.Fatal("changed continuation started")
	}
	g, err = taskstate.Acquire(s.home, s.root, "DK-1")
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if !g.State.Stopped || g.State.Run == nil || g.State.Run.ID != "original" {
		t.Fatalf("refusal changed state %+v", g.State)
	}
	if got := s.tmux("calls.log"); strings.Contains(got, "new-session") {
		t.Fatalf("client started: %s", got)
	}
}

func TestAppRecoveryReservesAutomaticWakeUntilWorkEnds(t *testing.T) {
	s := newStand(t, true, true)
	q := s.req()
	q.Order = "Продолжай выполнение DK-1"
	q.AutomaticContinuation = true
	g, err := taskstate.Acquire(s.home, s.root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.StartRun(taskstate.Run{ID: "original", Harness: "codex", Model: "model", AppChat: "as-original", AppRecovery: true}); err != nil {
		g.Close()
		t.Fatal(err)
	}
	g.Close()
	res, err := Raise(q)
	if err != nil || res.Code != CodeBusy {
		t.Fatalf("wake обошёл восстановление: %+v %v", res, err)
	}
	if got := s.tmux("calls.log"); strings.Contains(got, "new-session") {
		t.Fatalf("wake поднял другой профиль: %s", got)
	}
	g, err = taskstate.Acquire(s.home, s.root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run := g.State.Run; run.ID != "original" || run.AppChat != "as-original" {
		g.Close()
		t.Fatalf("wake заменил исходный запуск: %+v", run)
	}
	g.State.Run.AppRecovery = false
	err = g.Save()
	g.Close()
	if err != nil {
		t.Fatal(err)
	}
	res, err = Raise(q)
	if err != nil || res.Code != CodeRaised {
		t.Fatalf("штатный wake после завершения: %+v %v", res, err)
	}
}

func TestDutyDiagnosticKeepsCodexRun(t *testing.T) {
	for _, tc := range []struct {
		name          string
		diagnosticRun string
		terminal      bool
		stopped       bool
		want          int
	}{
		{name: "stale unbound order", want: CodeBusy},
		{name: "new recovering run", diagnosticRun: "old", want: CodeBusy},
		{name: "new terminal run", diagnosticRun: "old", terminal: true, want: CodeBusy},
		{name: "stopped original run", diagnosticRun: "current", terminal: true, stopped: true, want: CodeBusy},
		{name: "terminal original run", diagnosticRun: "current", terminal: true, want: CodeRaised},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStand(t, true, true)
			q := s.req()
			q.Order = "Разбери неизвестный отказ конвейера DK-1"
			q.DiagnosticRun = tc.diagnosticRun
			g, err := taskstate.Acquire(s.home, s.root, q.ID)
			if err != nil {
				t.Fatal(err)
			}
			run := taskstate.Run{ID: "current", Harness: "codex", Model: "sol", AppChat: "as-original",
				AppRecovery: true, AppRecoveryTerminal: tc.terminal}
			err = g.StartRun(run)
			if err == nil && tc.stopped {
				g.State.Stopped = true
				err = g.Save()
			}
			g.Close()
			if err != nil {
				t.Fatal(err)
			}

			res, err := Raise(q)
			if err != nil || res.Code != tc.want {
				t.Errorf("диагностика: %+v %v, нужен код %d", res, err, tc.want)
			}
			if tc.want == CodeBusy && strings.Contains(s.tmux("calls.log"), "new-session") {
				t.Error("при отказе поднялось диагностическое окно")
			}
			g, err = taskstate.Acquire(s.home, s.root, q.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer g.Close()
			if got := g.State.Run; got == nil || got.ID != run.ID || got.AppChat != run.AppChat || got.AppRecoveryTerminal != tc.terminal || g.State.Stopped != tc.stopped {
				t.Fatalf("диагностика изменила рабочий запуск: %+v", g.State)
			}
		})
	}
}

func TestRaiseLegacyCodexPassHoldsAutomaticContinuation(t *testing.T) {
	const sameSecond = "2000-01-01T00:00:00 task-run DK-1: проход поднят: python3 --app-turn-client\n"
	const laterPass = "2000-01-01T00:00:01 task-run DK-1: проход поднят: python3 --app-turn-client\n"
	const finish = "2000-01-01T00:00:02 task-run DK-1: голова вышла кодом 0\n"
	for _, tc := range []struct {
		name, journal string
		hold          bool
	}{
		{"ambiguous", sameSecond + finish, true},
		{"active", laterPass, true},
		{"finished", laterPass + finish, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStand(t, true, true)
			t.Setenv("TZ", "UTC")
			for _, name := range []string{"recovery.py", "taskstate.py"} {
				source := filepath.Join("..", "..", "tools", "devkitctl", name)
				data, err := os.ReadFile(source)
				if err != nil {
					t.Fatal(err)
				}
				put(t, filepath.Join(s.devkit, "tools", "devkitctl", name), string(data), 0o644)
			}
			put(t, filepath.Join(s.home, ".devkit", "heads", "DK-1.log"), tc.journal, 0o600)
			state, err := taskstate.Acquire(s.home, s.root, "DK-1")
			if err != nil {
				t.Fatal(err)
			}
			state.State.Run = &taskstate.Run{ID: "legacy", PID: 999999, Harness: "stub", Started: "2000-01-01T00:00:00.5Z"}
			err = state.Save()
			state.Close()
			if err != nil {
				t.Fatal(err)
			}
			q := s.req()
			q.AutomaticContinuation = true
			res, err := Raise(q)
			if err != nil {
				t.Fatal(err)
			}
			if tc.hold {
				if res.Code != CodeBusy || res.Rung != RungAppChat {
					t.Fatalf("общий подъём обошёл рабочий чат: %+v", res)
				}
			} else if res.Code != CodeRaised {
				t.Fatalf("завершённый проход удержал подъём: %+v", res)
			}
		})
	}
}

func TestHandoffBaselineChangesAfterGreenRegcheck(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "seed"}} {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	before, err := HandoffBaseline(root, root, "DK-1")
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(root, ".devkit/log")
	put(t, name, "2026-11-01T10:00:00\tregcheck\trun\t1\tошибка\n", 0o644)
	failed, err := HandoffBaseline(root, root, "DK-1")
	if err != nil || before != failed {
		t.Fatalf("красный regcheck не подтверждает готовность: %q %q, %v", before, failed, err)
	}
	put(t, name, "2026-11-01T10:01:00\tregcheck\trun\t0\tok\n", 0o644)
	green, err := HandoffBaseline(root, root, "DK-1")
	if err != nil || before == green {
		t.Fatalf("зелёный regcheck должен изменить готовность: %q %q, %v", before, green, err)
	}
}

func TestHandoffWaitsForChangedBranchAndDoesNotRelaunch(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	directory, err := filepath.Abs("../../tools/devkitctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PYTHONPATH", directory)
	s := newStand(t, false, true)
	if err := os.Symlink(git, filepath.Join(s.bin, "git")); err != nil {
		t.Fatal(err)
	}
	doGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-C", s.root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	doGit("init", "-q")
	doGit("-c", "user.name=Test", "-c", "user.email=test@example.invalid",
		"commit", "--allow-empty", "-qm", "первая версия")
	q := s.req()
	q.Wanted, q.Handoff = true, "job-test"
	root := stage.MainRoot(s.root)
	if err := stage.OpenWork(s.home, root, q.ID, stage.Dev, "", q.Handoff, time.Now()); err != nil {
		t.Fatal(err)
	}
	h := taskstate.Handoff{Work: q.Handoff, Kind: stage.Dev, Round: 1, Tree: root, Harness: q.Harness}
	if err := taskstate.RegisterHandoff(s.home, root, q.ID, h); err != nil {
		t.Fatal(err)
	}
	code := 42
	baseline, err := HandoffBaseline(root, root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := taskstate.ReturnHandoff(s.home, root, q.ID, h.Work, taskstate.HandoffReturn{Code: &code, Baseline: baseline}); err != nil {
		t.Fatal(err)
	}
	blocked, err := Raise(q)
	if err != nil || blocked.Code != CodeBusy || !strings.Contains(strings.Join(blocked.Lines, " "), "кодом 42") || s.read("runner.log") != "" {
		t.Fatalf("исход отказа без новой версии: %+v, %v", blocked, err)
	}
	doGit("-c", "user.name=Test", "-c", "user.email=test@example.invalid",
		"commit", "--allow-empty", "-qm", "исправление")
	launched, err := Raise(q)
	if err != nil || launched.Code != CodeRaised || launched.PID <= 0 {
		t.Fatalf("исход после изменения ветки: %+v, %v", launched, err)
	}
	state, err := taskstate.Acquire(s.home, root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	runID := state.State.Run.ID
	state.Close()
	ack := exec.Command("python3", "-c", "import sys, taskstate; args = (*sys.argv[1:5], int(sys.argv[5])); taskstate.acknowledge(*args)\nwith taskstate.handoff_launch(*args, lambda: True): pass",
		s.home, root, q.ID, runID, strconv.Itoa(launched.PID))
	if out, err := ack.CombinedOutput(); err != nil {
		t.Fatalf("квитанция не записалась: %v %s", err, out)
	}
	if err := syscall.Kill(launched.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	Release(LockPath(s.home, q.ID), launched.PID)
	replayed, err := Raise(q)
	if err != nil || replayed.Code != CodeBusy || !strings.Contains(strings.Join(replayed.Lines, " "), "уже принята") ||
		len(s.lines("runner.log")) != 2 {
		t.Fatalf("повтор после квитанции: %+v, %v, вызовы %q", replayed, err, s.lines("runner.log"))
	}
}

func TestHandoffRestartsAfterDeathBeforeFirstPass(t *testing.T) {
	directory, err := filepath.Abs("../../tools/devkitctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PYTHONPATH", directory)
	s := newStand(t, false, true)
	q := s.req()
	q.Wanted, q.Handoff = true, "job-died"
	if err := stage.OpenWork(s.home, q.Root, q.ID, stage.Dev, "", q.Handoff, time.Now()); err != nil {
		t.Fatal(err)
	}
	h := taskstate.Handoff{Work: q.Handoff, Kind: stage.Dev, Round: 1, Harness: q.Harness}
	if err := taskstate.RegisterHandoff(s.home, q.Root, q.ID, h); err != nil {
		t.Fatal(err)
	}
	if err := taskstate.ReturnHandoff(s.home, q.Root, q.ID, h.Work, taskstate.HandoffReturn{}); err != nil {
		t.Fatal(err)
	}
	first, err := Raise(q)
	if err != nil || first.Code != CodeRaised || first.PID <= 0 {
		t.Fatalf("первый запуск: %+v, %v", first, err)
	}
	state, err := taskstate.Acquire(s.home, q.Root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	firstID := state.State.Run.ID
	state.Close()
	ack := exec.Command("python3", "-c", "import sys, taskstate; taskstate.acknowledge(*sys.argv[1:5], int(sys.argv[5]))",
		s.home, q.Root, q.ID, firstID, strconv.Itoa(first.PID))
	if out, err := ack.CombinedOutput(); err != nil {
		t.Fatalf("квитанция не записалась: %v %s", err, out)
	}
	if active, err := Raise(q); err != nil || active.Code != CodeBusy {
		t.Fatalf("поднят дубль живой оболочки: %+v, %v", active, err)
	}
	if err := syscall.Kill(first.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for Alive(first.PID) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if Alive(first.PID) {
		t.Fatal("первая оболочка осталась жива")
	}
	second, err := Raise(q)
	if err != nil || second.Code != CodeRaised || second.PID <= 0 || second.PID == first.PID {
		t.Fatalf("возврат после смерти оболочки до первого прохода: %+v, %v", second, err)
	}
	state, err = taskstate.Acquire(s.home, q.Root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if state.State.Run.ID == firstID || len(s.lines("runner.log")) != 4 {
		t.Fatalf("ожидался новый запуск под тем же ID работы: %+v, вызовы %q", state.State.Run, s.lines("runner.log"))
	}
}

func TestReviewHandoffWithoutReturnKeepsLivingDelegateStageOpen(t *testing.T) {
	s := newStand(t, false, true)
	q := s.req()
	q.Wanted, q.Handoff = true, "review-alive"
	if err := stage.OpenWork(s.home, q.Root, q.ID, stage.Review, "", q.Handoff, time.Now()); err != nil {
		t.Fatal(err)
	}
	h := taskstate.Handoff{Work: q.Handoff, Kind: stage.Review, Round: 1, Tree: q.Root, Harness: q.Harness}
	if err := taskstate.RegisterHandoff(s.home, q.Root, q.ID, h); err != nil {
		t.Fatal(err)
	}
	if err := taskstate.RecordHandoffWorker(s.home, q.Root, q.ID, h.Work, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	res, err := Raise(q)
	if err != nil || res.Code != CodeBusy || !strings.Contains(strings.Join(res.Lines, " "), "ещё работает") {
		t.Fatalf("живой ревьювер был перебит: %+v, %v", res, err)
	}
	rec, err := stage.Load(stage.Path(s.home, q.Root, q.ID))
	if err != nil {
		t.Fatal(err)
	}
	if stage, active := rec.Live(); !active || stage.Work != h.Work || s.read("runner.log") != "" {
		t.Fatalf("этап ревью закрыт или запущена вторая голова: %+v", rec)
	}
}

func TestReviewHandoffDoesNotInferWorkerDeathFromDeadDispatcher(t *testing.T) {
	s := newStand(t, false, true)
	q := s.req()
	q.Wanted, q.Handoff = true, "review-not-tracked-yet"
	const sid = "dead-dispatcher"
	put(t, filepath.Join(peers.Dir(s.home), "900001.json"), `{"sessionId":"dead-dispatcher","pid":900001}`, 0600)
	if err := stage.Put(s.home, q.Root, q.ID, stage.Stage{Kind: stage.Review, Work: q.Handoff, Session: sid, Start: time.Now()}); err != nil {
		t.Fatal(err)
	}
	h := taskstate.Handoff{Work: q.Handoff, Kind: stage.Review, Round: 1, Tree: q.Root, Harness: q.Harness}
	if err := taskstate.RegisterHandoff(s.home, q.Root, q.ID, h); err != nil {
		t.Fatal(err)
	}
	res, err := Raise(q)
	if err != nil || res.Code != CodeBusy || !strings.Contains(strings.Join(res.Lines, " "), "ещё не подтверждён") {
		t.Fatalf("смерть диспетчера закрыла этап за ревьювера: %+v, %v", res, err)
	}
	rec, err := stage.Load(stage.Path(s.home, q.Root, q.ID))
	if err != nil {
		t.Fatal(err)
	}
	if live, ok := rec.Live(); !ok || live.Work != h.Work || s.read("runner.log") != "" {
		t.Fatalf("этап был закрыт либо запущен второй исполнитель: %+v", rec)
	}
}

func TestReviewHandoffRestartsAfterLostReturnFromClosedStage(t *testing.T) {
	s := newStand(t, false, true)
	q := s.req()
	q.Wanted, q.Handoff = true, "review-lost"
	when := time.Now()
	if err := stage.Put(s.home, q.Root, q.ID, stage.Stage{Kind: stage.Review, Work: q.Handoff, Start: when, End: when}); err != nil {
		t.Fatal(err)
	}
	h := taskstate.Handoff{Work: q.Handoff, Kind: stage.Review, Round: 1, Tree: q.Root, Harness: q.Harness}
	if err := taskstate.RegisterHandoff(s.home, q.Root, q.ID, h); err != nil {
		t.Fatal(err)
	}
	res, err := Raise(q)
	if err != nil || res.Code != CodeRaised {
		t.Fatalf("закрытый этап потерян без квитанции: %+v, %v", res, err)
	}
	state, err := taskstate.Acquire(s.home, q.Root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	receipt := state.State.Handoff.Returned
	if receipt == nil || receipt.Code != nil || state.State.Run.Handoff != h.Work {
		t.Fatalf("запуск не сохранил передачу с неизвестным исходом: %+v", state.State)
	}
}
