package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Экран стоит своих подпроцессов, и цена его в том, сколько их зовётся на
// каждый заход. Здесь проверяется память процесса на эти ответы: она отдаёт
// доску, пока файл доски тот же и не вышел потолок срока, обход корней держит
// свой срок, а причина отказа не запоминается вовсе. Рядом стоят замеры того,
// что кандидаты и проекты спрашиваются разом, а не по очереди.

// countingScript это тело фикстуры, которая считает свои запуски строкой в
// журнале: по нему видно, сколько раз ручка сходила в подпроцесс.
func countingScript(log, body string) string {
	return fmt.Sprintf("echo вызов >> %s\n%s", log, body)
}

func calls(t *testing.T, log string) int {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(strings.Fields(string(data)))
}

// getStatus ходит на ручку и отдаёт код ответа с телом.
func getStatus(t *testing.T, c *http.Client, url string) (int, string) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body(t, resp)
}

// advance двигает часы сервера: срок памяти проверяется временем, а не
// ожиданием в тесте.
func (e *testEnv) advance(d time.Duration) {
	base := time.Now().Add(d)
	e.s.now = func() time.Time { return base }
}

// Повторный заход на тот же экран не гоняет taskctl заново: доска лежит в
// памяти процесса, пока её файл не тронут.
func TestBoardReadOnceForRepeatedScreens(t *testing.T) {
	e := newTestEnv(t)
	// Часы заморожены по той же причине, что и в тесте обхода корней ниже:
	// проверяется память, а не скорость цепочки запросов.
	now := time.Now()
	e.s.now = func() time.Time { return now }
	log := filepath.Join(e.home, "taskctl.log")
	writeScript(t, e.bin, "taskctl", countingScript(log, fmt.Sprintf("echo '%s'", boardFixtureJSON)))
	c := e.loggedClient(t)

	for i := 0; i < 3; i++ {
		if code, text := getStatus(t, c, e.srv.URL+"/api/projects/demo/board"); code != http.StatusOK {
			t.Fatalf("доска: %d %s", code, text)
		}
	}
	if n := calls(t, log); n != 1 {
		t.Fatalf("три захода на доску стоили %d запусков taskctl, жду один: доска не легла в память", n)
	}
}

// Правка файла доски чужой рукой доезжает до экрана сразу: память узнаёт её
// по отпечатку файла, а не ждёт срока.
func TestBoardRereadAfterBoardChange(t *testing.T) {
	e := newTestEnv(t)
	log := filepath.Join(e.home, "taskctl.log")
	writeScript(t, e.bin, "taskctl", countingScript(log, fmt.Sprintf("echo '%s'", boardFixtureJSON)))
	c := e.loggedClient(t)
	getStatus(t, c, e.srv.URL+"/api/projects/demo/board")

	board := filepath.Join(e.proj, "docs", "TASKS.md")
	data, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(board, append(data, []byte("\n## Ещё секция\n\nНет.\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	getStatus(t, c, e.srv.URL+"/api/projects/demo/board")
	if n := calls(t, log); n != 2 {
		t.Fatalf("правка доски стоила %d запусков taskctl, жду два: правка мимо дашборда не доехала", n)
	}
}

// Потолок срока держит то, что taskctl считает не по файлу доски: возраст
// строки и метки слитого кода меняются от коммита, а файл при этом остаётся
// нетронутым.
func TestBoardCacheCeiling(t *testing.T) {
	e := newTestEnv(t)
	log := filepath.Join(e.home, "taskctl.log")
	writeScript(t, e.bin, "taskctl", countingScript(log, fmt.Sprintf("echo '%s'", boardFixtureJSON)))
	c := e.loggedClient(t)
	getStatus(t, c, e.srv.URL+"/api/projects/demo/board")

	// Потолок памяти на доску 10 секунд (cache.go, boardTTL). Ответ уезжает
	// старым сразу, а свежий подъём уходит в фоновую горутину (cache.go,
	// projectBoard, ветка same+lagged): считать запуски можно только после
	// того, как эта горутина закрыла свой полёт, а не по удаче планировщика.
	e.advance(11 * time.Second)
	getStatus(t, c, e.srv.URL+"/api/projects/demo/board")
	awaitFly(t, e.s, e.proj)
	if n := calls(t, log); n != 2 {
		t.Fatalf("заход после потолка срока стоил %d запусков taskctl, жду два: память держит доску дольше срока", n)
	}
}

// awaitFly ждёт, пока фоновый подъём доски по этому дереву не закроет свой
// полёт. boardLoad (и awaitLoad поверх него) тут не годится: запись о полёте
// (cache.go, takeoff) ложится в карту синхронно, до запуска горутины, а
// счётчик занятых taskctl (taskctlGate) растёт только внутри неё, после
// go s.fly. Между этими двумя моментами есть окно, где счётчик честно
// показывает «никого», хотя горутина ещё не начала работу, и опрос по нему
// был бы той же удачей планировщика, что и красный тест до этой правки.
// Пропажа записи из карты полётов, наоборот, происходит только в defer самой
// fly, после того как taskctl отработал и лёг в журнал.
func awaitFly(t *testing.T, s *server, dir string) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		s.mu.Lock()
		_, flying := s.flights[dir]
		s.mu.Unlock()
		if !flying {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("фоновый подъём доски не закрылся: полёт по дереву завис")
}

// Полёт возвращает слот тому семафору, что занял. Тестовый стенд сужает
// потолок подменой taskctlGate, и полёт, чей leave шёл по глобалу, уносил слот
// чужому семафору: занятый недосчитывался, чужой вис на пустом канале, и вслед
// за ним до таймаута сьюты вис TestBoardSlowCountsQueueWait.
func TestFlightLeavesTheGateItEntered(t *testing.T) {
	e := newTestEnv(t)
	writeScript(t, e.bin, "taskctl", fmt.Sprintf("echo '%s'", boardFixtureJSON))
	old := taskctlGate
	entered := newGate(2)
	taskctlGate = entered
	t.Cleanup(func() {
		e.s.boardProbe = nil
		taskctlGate = old
	})

	swapped := make(chan struct{})
	var once sync.Once
	e.s.boardProbe = func(string) {
		// Подмена семафора между входом полёта и его уборкой: ровно та
		// оконность, в которой уборка по глобалу уходила чужому семафору.
		taskctlGate = newGate(1)
		once.Do(func() { close(swapped) })
	}
	done := make(chan struct{})
	go func() {
		e.s.fly(e.proj, "", false, &boardFlight{done: make(chan struct{})})
		close(done)
	}()
	<-swapped
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("полёт не закрылся: слот ушёл чужому семафору, уборка обязана возвращать его занятому")
	}
	if live, waiting := entered.counts(); live != 0 || waiting != 0 {
		t.Fatalf("занятый семафор: живых %d, ждут %d, жду нули", live, waiting)
	}
}

// Причина отказа не запоминается: поднятый taskctl доезжает до экрана
// следующим запросом, а не по выходе срока. Молчание тут различимо и без
// памяти, и с ней.
func TestBoardErrorNotRemembered(t *testing.T) {
	e := newTestEnv(t)
	writeScript(t, e.bin, "taskctl", "echo 'доска не читается' >&2; exit 1")
	c := e.loggedClient(t)
	if code, _ := getStatus(t, c, e.srv.URL+"/api/projects/demo/board"); code != http.StatusBadGateway {
		t.Fatalf("сломанный taskctl: %d, ожидал 502", code)
	}
	writeScript(t, e.bin, "taskctl", fmt.Sprintf("echo '%s'", boardFixtureJSON))
	code, text := getStatus(t, c, e.srv.URL+"/api/projects/demo/board")
	if code != http.StatusOK || !strings.Contains(text, "XR-005") {
		t.Fatalf("починенный taskctl: %d %s, ожидал доску сразу", code, text)
	}
}

// Обход корней не повторяется на каждый запрос: цепочка экрана это три
// запроса подряд, и каждый гонял git по всем кандидатам заново.
func TestScanReadOnceForRepeatedRequests(t *testing.T) {
	e := newTestEnv(t)
	// Часы заморожены: тест проверяет саму память, а не скорость цепочки, а
	// под параллельным прогоном репозитория запросы растягиваются за срок
	// памяти, и обход честно пошёл бы в git заново.
	now := time.Now()
	e.s.now = func() time.Time { return now }
	log := filepath.Join(e.home, "git.log")
	writeScript(t, e.bin, "git", countingScript(log, "printf '.git\\n.git\\n'"))
	c := e.loggedClient(t)

	getStatus(t, c, e.srv.URL+"/api/projects")
	first := calls(t, log)
	if first == 0 {
		t.Fatal("обход корней не позвал git ни разу: отсев боковых деревьев не работает")
	}
	getStatus(t, c, e.srv.URL+"/api/projects/demo/board")
	getStatus(t, c, e.srv.URL+"/api/projects/demo/tasks/XR-005")
	if n := calls(t, log); n != first {
		t.Fatalf("цепочка экрана стоила %d запусков git против %d за первый запрос: обход корней не лёг в память", n, first)
	}
}

// Срок обхода короток: заведённый рядом проект показывается через секунды, а
// не через перезапуск демона.
func TestScanCacheExpires(t *testing.T) {
	e := newTestEnv(t)
	log := filepath.Join(e.home, "git.log")
	writeScript(t, e.bin, "git", countingScript(log, "printf '.git\\n.git\\n'"))
	c := e.loggedClient(t)
	getStatus(t, c, e.srv.URL+"/api/projects")
	first := calls(t, log)

	mkProject(t, filepath.Join(e.home, "projects", "beta"))
	// Срок памяти на обход 5 секунд (cache.go, scanTTL).
	e.advance(6 * time.Second)
	_, text := getStatus(t, c, e.srv.URL+"/api/projects")
	if calls(t, log) <= first {
		t.Fatal("обход после срока не пошёл в git: память держит корни дольше срока")
	}
	if !strings.Contains(text, `"beta"`) {
		t.Fatalf("заведённый проект не показался после срока: %s", text)
	}
}

func TestScanCacheSharesConcurrentRequests(t *testing.T) {
	e := newTestEnv(t)
	root := filepath.Dir(e.proj)
	mkProject(t, filepath.Join(root, "alpha"))
	mkProject(t, filepath.Join(root, "side"))
	log := filepath.Join(e.home, "git.log")
	writeScript(t, e.bin, "git", countingScript(log, `case "$2" in
  */side) printf '/repo/.git/worktrees/side\n/repo/.git\n' ;;
  *) printf '.git\n.git\n' ;;
esac`))

	base := time.Now()
	finished := base.Add(2 * scanTTL)
	read := func(t *testing.T, wantNames []string) {
		t.Helper()
		ps, errs := e.s.projects()
		var names []string
		for _, p := range ps {
			names = append(names, p.Name)
		}
		if !slices.Equal(names, wantNames) || len(errs) != 0 {
			t.Errorf("проекты %v, ожидались %v, ошибки %v", names, wantNames, errs)
		}
	}

	wave := func(t *testing.T, begun, finished time.Time, wantNames []string, wantCalls int) {
		t.Helper()
		synctest.Test(t, func(t *testing.T) {
			const readers = 4
			before := calls(t, log)
			atEnd := make(chan struct{})
			publish := make(chan struct{})
			done := make(chan struct{}, readers)
			var clockCalls atomic.Int64
			e.s.now = func() time.Time {
				switch clockCalls.Add(1) {
				case 1:
					return begun
				case 2:
					close(atEnd)
					<-publish
				}
				return finished
			}
			request := func() {
				read(t, wantNames)
				done <- struct{}{}
			}
			go request()
			select {
			case <-atEnd:
			case <-done:
				t.Fatal("первый запрос вернулся раньше отметки времени окончания обхода")
			}

			// Первый обход уже завершил работу с git. Пока результат не
			// опубликован, остальные читатели должны остановиться в ожидании.
			for range readers - 1 {
				go request()
			}
			synctest.Wait()
			early := len(done)
			close(publish)
			for range readers {
				<-done
			}
			if n := calls(t, log) - before; n != wantCalls || early != 0 {
				t.Errorf("вызовов git %d, ожидалось %d, ответов до публикации %d", n, wantCalls, early)
			}
		})
	}

	t.Run("холодный обход", func(t *testing.T) {
		wave(t, base, finished, []string{"alpha", "demo"}, 3)
	})
	t.Run("срок считается от конца", func(t *testing.T) {
		before := calls(t, log)
		e.s.now = func() time.Time { return finished }
		read(t, []string{"alpha", "demo"})
		if got := calls(t, log) - before; got != 0 {
			t.Fatalf("вызовов git у повторного запроса %d, ожидалось 0", got)
		}
	})
	if err := os.RemoveAll(filepath.Join(root, "alpha")); err != nil {
		t.Fatal(err)
	}
	mkProject(t, filepath.Join(root, "beta"))
	t.Run("истёкший срок", func(t *testing.T) {
		stale := finished.Add(scanTTL)
		wave(t, stale, stale, []string{"beta", "demo"}, 3)
	})
}

func TestScanCacheChangesRootsDuringScan(t *testing.T) {
	e := newTestEnv(t)
	root, started, release := filepath.Join(e.home, "new-root"), filepath.Join(e.home, "started"), filepath.Join(e.home, "release")
	mkProject(t, root)
	missing := filepath.Join(e.home, "missing")
	writeScript(t, e.bin, "git", fmt.Sprintf(`touch '%s'
while [ ! -f '%s' ]; do sleep 0.025; done
printf '.git\n.git\n'
`, started, release))
	type result struct {
		projects []Project
		errs     []string
	}
	done := make(chan result, 1)
	go func() {
		ps, errs := e.s.projects()
		done <- result{ps, errs}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("git не начал обход")
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.s.mu.Lock()
	e.s.cfg.Roots = []string{root, missing}
	e.s.mu.Unlock()
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	check := func(ps []Project, errs []string) {
		t.Helper()
		if len(ps) != 1 || ps[0].Path != root || len(errs) != 1 || !strings.Contains(errs[0], missing) {
			t.Fatalf("обход новых корней: проекты %v, ошибки %v", ps, errs)
		}
	}
	select {
	case res := <-done:
		check(res.projects, res.errs)
	case <-time.After(5 * time.Second):
		t.Fatal("обход не завершился после смены корней")
	}
	check(e.s.projects())
}

func TestScanCacheKeepsWorktreeVerdictAfterTimeout(t *testing.T) {
	e := newTestEnv(t)
	side := filepath.Join(filepath.Dir(e.proj), "side")
	mkProject(t, side)
	writeScript(t, e.bin, "git", `case "$2" in
  */side) printf '/repo/.git/worktrees/side\n/repo/.git\n' ;;
  *) printf '.git\n.git\n' ;;
esac`)
	ps, errs := e.s.projects()
	if len(ps) != 1 || ps[0].Path != e.proj || len(errs) != 0 {
		t.Fatalf("первый обход: проекты %v, ошибки %v", ps, errs)
	}

	writeScript(t, e.bin, "git", "exec sleep 60")
	old := procTimeout
	procTimeout = 200 * time.Millisecond
	t.Cleanup(func() { procTimeout = old })
	e.advance(2 * scanTTL)
	ps, errs = e.s.projects()
	if len(ps) != 1 || ps[0].Path != e.proj || len(errs) != 2 ||
		!strings.Contains(errs[0], "проектом по прежнему обходу") ||
		!strings.Contains(errs[1], "боковым деревом по прежнему обходу") {
		t.Fatalf("обход после отказа git: проекты %v, ошибки %v", ps, errs)
	}

	procTimeout = old
	writeScript(t, e.bin, "git", "printf '.git\n.git\n'")
	e.advance(4 * scanTTL)
	ps, errs = e.s.projects()
	if len(ps) != 2 || len(errs) != 0 {
		t.Fatalf("обход после восстановления git: проекты %v, ошибки %v", ps, errs)
	}
}

func TestScanCacheRetriesAfterPanic(t *testing.T) {
	root := t.TempDir()
	mkProject(t, root)
	synctest.Test(t, func(t *testing.T) {
		atEnd := make(chan struct{})
		release := make(chan struct{})
		var timeCalls atomic.Int64
		s := &server{
			cfg:  &Config{Roots: []string{root}},
			logf: t.Logf,
			now: func() time.Time {
				if timeCalls.Add(1) == 2 {
					close(atEnd)
					<-release
					panic("сбой обхода")
				}
				return time.Now()
			},
		}
		read := func() {
			ps, errs := s.projects()
			if len(ps) != 0 || len(errs) != 1 || !strings.Contains(errs[0], "сбой обхода") {
				t.Errorf("обход с паникой: проекты %v, ошибки %v", ps, errs)
			}
		}
		go read()
		<-atEnd
		go read()
		synctest.Wait()
		close(release)
		synctest.Wait()
		ps, errs := s.projects()
		if len(ps) != 1 || ps[0].Path != root || len(errs) != 0 {
			t.Fatalf("обход после паники: проекты %v, ошибки %v", ps, errs)
		}
	})
}

// barrierScript это тело фикстуры, которая обязана быть позванной разом n раз:
// каждый запуск отмечается своим файлом в общем каталоге и ждёт остальных.
// Дождавшись, фикстура отвечает одно, не дождавшись другое, и «спрашиваются
// разом» проверяется исходом ответа, а не секундомером, который на занятой
// машине врёт.
func barrierScript(dir string, n int, met, missed string) string {
	return fmt.Sprintf(`mkdir -p '%[1]s'
touch '%[1]s'/$$
i=0
while [ "$(ls '%[1]s' | wc -l)" -lt %[2]d ] && [ $i -lt 60 ]; do sleep 0.05; i=$((i+1)); done
if [ "$(ls '%[1]s' | wc -l)" -ge %[2]d ]; then
%[3]s
else
%[4]s
fi`, dir, n, met, missed)
}

// Кандидаты обхода спрашиваются разом: git на каждого стоит своего процесса, и
// по очереди обход складывал бы их сроки. Дождавшийся соседей git отвечает
// признаком бокового дерева, и разом спрошенные кандидаты все отсеиваются.
func TestScanCandidatesInParallel(t *testing.T) {
	root := t.TempDir()
	const cands = 6
	for i := 0; i < cands; i++ {
		mkProject(t, filepath.Join(root, fmt.Sprintf("proj%d", i)))
	}
	bin := t.TempDir()
	writeScript(t, bin, "git", barrierScript(filepath.Join(t.TempDir(), "разом"), cands,
		"printf '/repo/.git/worktrees/side\\n/repo/.git\\n'", "printf '/repo/.git\\n/repo/.git\\n'"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	projects, errs := scanProjects([]string{root}, newWorktreeMemo())
	if len(errs) != 0 {
		t.Fatalf("ошибки обхода: %v", errs)
	}
	if len(projects) != 0 {
		t.Fatalf("кандидаты не спрошены разом: %d из %d ответили в одиночку", cands-len(projects), cands)
	}
}

// Проекты стартовой опрашиваются разом: доска каждого это свой taskctl, и по
// очереди экран ждал бы их сумму. Не дождавшийся соседей taskctl отвечает
// отказом, и он приезжает в ответ причиной вместо счётчиков секций.
func TestProjectsQueriedInParallel(t *testing.T) {
	e := newTestEnv(t)
	names := []string{"beta", "gamma"}
	for _, name := range names {
		mkProject(t, filepath.Join(e.home, "projects", name))
	}
	writeScript(t, e.bin, "git", "printf '.git\\n.git\\n'")
	writeScript(t, e.bin, "taskctl", barrierScript(filepath.Join(t.TempDir(), "разом"), len(names)+1,
		fmt.Sprintf("echo '%s'", boardFixtureJSON), "echo 'сосед не подошёл' >&2; exit 1"))
	c := e.loggedClient(t)

	code, text := getStatus(t, c, e.srv.URL+"/api/projects")
	if code != http.StatusOK {
		t.Fatalf("список проектов: %d %s", code, text)
	}
	if strings.Contains(text, "сосед не подошёл") {
		t.Fatalf("проекты опрошены по очереди: %s", text)
	}
	for _, name := range append(names, "demo") {
		if !strings.Contains(text, `"`+name+`"`) {
			t.Fatalf("в списке нет проекта %s: %s", name, text)
		}
	}
}

// Паника подзадачи стоит одной подзадачи, а не демона. Пока опрос шёл в
// горутине http-обработчика, её гасил recover самого net/http; в своей
// горутине она уносит процесс целиком, и тестовый прогон валится дампом. Здесь
// проверяется, что паникует одно дело, соседи доходят, а паника приезжает
// ошибкой со словами и стеком.
func TestInParallelSurvivesPanic(t *testing.T) {
	const n = 5
	done := make([]bool, n)
	errs := inParallel(scanWorkers, n, func(i int) {
		if i == 2 {
			panic("доска рассыпалась")
		}
		done[i] = true
	})
	for i := range done {
		if (i != 2) != done[i] {
			t.Fatalf("дело %d: сделано %v, а паниковало дело 2", i, done[i])
		}
	}
	for i, err := range errs {
		if (i == 2) != (err != nil) {
			t.Fatalf("дело %d вернуло ошибку %v: ошибка ждётся ровно у паниковавшего", i, err)
		}
	}
	var rec *recovered
	if !errors.As(errs[2], &rec) {
		t.Fatalf("паника приехала как %T, жду ошибку с пойманной паникой", errs[2])
	}
	if !strings.Contains(rec.Error(), "доска рассыпалась") {
		t.Fatalf("паника без слов: %q", rec.Error())
	}
	if !strings.Contains(rec.Stack(), "TestInParallelSurvivesPanic") {
		t.Fatalf("стек паники не собрался: %q", rec.Stack())
	}
}

// Сломанный проект называется словами в ответе, а стек уезжает в журнал: на
// экране от потрохов пользы нет, а разбирать поломку по журналу.
func TestPanicNamedInAnswerStackInLog(t *testing.T) {
	var log strings.Builder
	s := newServer(&Config{Home: t.TempDir()}, os.DirFS("static"),
		func(format string, args ...any) { fmt.Fprintf(&log, format+"\n", args...) })
	errs := inParallel(1, 1, func(int) { panic("доска рассыпалась") })

	note := s.notePanic("опрос проекта demo", errs[0])
	if !strings.Contains(note, "доска рассыпалась") {
		t.Fatalf("в ответ уехало %q: причина не названа словами", note)
	}
	if strings.Contains(note, "goroutine") {
		t.Fatalf("в ответ уехал стек: %q", note)
	}
	if !strings.Contains(log.String(), "опрос проекта demo") || !strings.Contains(log.String(), "goroutine") {
		t.Fatalf("в журнале %q: жду строку с проектом и стеком", log.String())
	}
}

// Потолок разом живущих подпроцессов держится: корень с сотней досок иначе
// поднял бы сотню git одним запросом. Считает их сама подзадача.
func TestInParallelKeepsWorkerCap(t *testing.T) {
	var mu sync.Mutex
	live, most := 0, 0
	inParallel(scanWorkers, 4*scanWorkers, func(int) {
		mu.Lock()
		live++
		if live > most {
			most = live
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		live--
		mu.Unlock()
	})
	if most > scanWorkers {
		t.Fatalf("разом жили %d дел при потолке %d: семафор не держит", most, scanWorkers)
	}
	if most < 2 {
		t.Fatalf("разом жило %d дело: дела идут по очереди", most)
	}
}

// Тот же потолок на живых подпроцессах обхода: фикстура git отмечается на
// время своей работы, и обход не должен поднимать её сверх потолка разом.
func TestScanKeepsWorkerCap(t *testing.T) {
	root := t.TempDir()
	cands := 3 * scanWorkers
	for i := 0; i < cands; i++ {
		mkProject(t, filepath.Join(root, fmt.Sprintf("proj%d", i)))
	}
	bin, live := t.TempDir(), filepath.Join(t.TempDir(), "живые")
	log := filepath.Join(t.TempDir(), "разом.log")
	writeScript(t, bin, "git", fmt.Sprintf(`mkdir -p '%[1]s'
touch '%[1]s'/$$
ls '%[1]s' | wc -l >> '%[2]s'
sleep 0.2
rm -f '%[1]s'/$$
printf '.git\n.git\n'`, live, log))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	if projects, _ := scanProjects([]string{root}, newWorktreeMemo()); len(projects) != cands {
		t.Fatalf("проектов %d, жду %d", len(projects), cands)
	}
	most := 0
	for _, f := range strings.Fields(readFileString(t, log)) {
		n, err := strconv.Atoi(f)
		if err != nil {
			t.Fatal(err)
		}
		if n > most {
			most = n
		}
	}
	if most > scanWorkers {
		t.Fatalf("разом жили %d процессов git при потолке %d: обход не держит потолок", most, scanWorkers)
	}
	if most < 2 {
		t.Fatalf("разом жил %d процесс git: кандидаты спрашиваются по очереди", most)
	}
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Своя правка снимает память ответа taskctl сразу. Отпечаток файла доски
// сторожит чужие правки (агент в соседнем окне, git), а свои закрываются
// сбросом: ответ ручки уже вернулся, человек смотрит на экран, и ждать, пока
// память признает правку своей, ему нечем (замечание пользователя про
// «приходится обновлять страницу» после заведения строки).
func TestBoardMemoDroppedOnOwnWrite(t *testing.T) {
	e := newTestEnv(t)
	// Фикстура печатает доску из своего файла состояния и файла доски не
	// трогает вовсе: так под проверкой оказывается сама память, а не отпечаток
	// под ней.
	state := filepath.Join(e.home, "board.json")
	row := func(id string) string {
		return `{"prefix":"XR","sections":[{"key":"backlog","title":"Backlog","rows":[` +
			`{"id":"` + id + `","title":"строка","type":"task","r":30,"cost":"-"}]}]}`
	}
	if err := os.WriteFile(state, []byte(row("XR-001")), 0o644); err != nil {
		t.Fatal(err)
	}
	writeScript(t, e.bin, "taskctl", fmt.Sprintf("cat %q", state))

	if got, err := e.s.projectBoard(e.proj); err != nil || !strings.Contains(string(got), "XR-001") {
		t.Fatalf("первый ответ доски %s (%v)", got, err)
	}
	// Доска сменилась мимо своего файла: память об этом не знает и держит
	// прежний ответ. Это её штатная работа, и стенд её тут закрепляет.
	if err := os.WriteFile(state, []byte(row("XR-010")), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.s.projectBoard(e.proj); strings.Contains(string(got), "XR-010") {
		t.Fatalf("память доски не сработала вовсе, стенд не про то: %s", got)
	}

	// Своя пишущая команда: после неё ответ обязан быть свежим.
	if _, _, err := e.s.taskctlWrite(e.proj, "add", "--title", "Десятая"); err != nil {
		t.Fatalf("пишущая команда не отработала: %v", err)
	}
	got, err := e.s.projectBoard(e.proj)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "XR-010") {
		t.Errorf("после своей правки доска пришла из памяти: %s", got)
	}
}
