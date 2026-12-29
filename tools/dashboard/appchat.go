package main

// Разговор чужого протокола (дорога app-server). Подъём чата семейства
// claude-code идёт tmux-окном с клавиатурным входом, а у клиента чужого
// протокола терминальной механики нет: его сервер приложения поднимается
// дочерним процессом этого демона, реплики уходят запросами, а лента
// собирается из уведомлений. Раскладку дороги называет профиль подписки ключом
// protocol, дашборд имён протоколов не сочиняет.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/chatwait"
	"github.com/dronrider/devkit/internal/deployconf"
	"github.com/dronrider/devkit/internal/obey"
)

// appChat это живой разговор дороги app-server: процесс сервера, нить клиента
// и состояние хода. Живёт он в памяти демона, а разговор переживает перезапуск:
// лента лежит файлом, нить клиента продолжается resume, и следующий ход
// поднимает процесс заново сам.
type appChat struct {
	sid       string
	h         *Harness
	model     string
	effort    string
	dir       string
	proc      *appServer
	thread    string
	project   string
	automatic bool
	wait      chatwait.Local

	mu             sync.Mutex
	busy           bool
	turn           string
	previousTurn   string
	turnAt         time.Time
	turnEnded      chan struct{}
	taskTurn       *appTaskTurn
	starting       *appTurnStart
	deliveries     map[string]*appUserDelivery
	active         appActiveTurn
	waitingForUser bool
	final          appChatFinalReply
	waitFinish     appChatWaitFinish
	stopWait       bool
	retired        bool
}

type appTurnStart struct {
	previous    string
	plans       map[string]json.RawMessage
	done        chan struct{}
	recoverFrom appActiveTurn
	cancelled   bool
	completed   map[string]appTurnCompletion
	finals      map[string]appChatFinalReply
}

type appTurnCompletion struct {
	status  string
	failure string
}

func (c *appChat) beginTurn(at time.Time, task *appTaskTurn) (*appTurnStart, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.beginTurnLocked(at, task)
}

func (c *appChat) beginTurnLocked(at time.Time, task *appTaskTurn) (*appTurnStart, error) {
	if c.retired {
		return nil, errAppStarting
	}
	if c.busy || c.starting != nil {
		return nil, errAppTurnBusy
	}
	if c.turn != "" {
		c.previousTurn = c.turn
	}
	start := &appTurnStart{previous: c.previousTurn, done: make(chan struct{})}
	c.starting = start
	c.busy, c.turnAt, c.turn, c.taskTurn = true, at, "", task
	c.waitingForUser = false
	c.final = appChatFinalReply{}
	if task == nil {
		c.turnEnded = make(chan struct{})
	}
	return start, nil
}

func (c *appChat) finishTurnStart(start *appTurnStart) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.starting == start {
		c.starting = nil
		close(start.done)
	}
}

func (c *appChat) acceptTurnStartLocked(start *appTurnStart, turn string) json.RawMessage {
	if start == nil || c.starting != start {
		return nil
	}
	c.turn = turn
	plan := start.plans[turn]
	start.plans = nil
	return plan
}

func appTurnResultID(raw json.RawMessage) string {
	var result struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return ""
	}
	return result.Turn.ID
}

func (s *server) appRequestTurn(c *appChat, start *appTurnStart, params map[string]any, accepted func()) (string, error) {
	return s.appRequestTurnWithin(c, start, params, accepted, appCallCap)
}

func (s *server) appRequestTurnWithin(c *appChat, start *appTurnStart, params map[string]any, accepted func(), limit time.Duration) (string, error) {
	defer c.finishTurnStart(start)
	if err := s.appArmConversation(c, start, params); err != nil {
		c.mu.Lock()
		if c.starting == start {
			c.endTurnLocked()
		}
		c.mu.Unlock()
		return "", err
	}
	raw, err := c.proc.callResultWithin("turn/start", params, func(raw json.RawMessage) {
		if turn := appTurnResultID(raw); turn != "" {
			c.mu.Lock()
			if c.starting != start || c.retired {
				c.mu.Unlock()
				return
			}
			plan := c.acceptTurnStartLocked(start, turn)
			completion, ended := start.completed[turn]
			c.final = start.finals[turn]
			s.appRememberTurnLocked(c, turn)
			s.appChatWaitOpenLocked(c, turn)
			c.mu.Unlock()
			if accepted != nil {
				accepted()
			}
			if ended && s.appCompleteTurn(c, turn, completion) {
				s.appTurnFailureNote(c, turn, completion.failure)
			}
			if plan != nil {
				s.appPlanNote(c.sid, plan)
			}
		}
	}, limit)
	if err != nil {
		unconfirmed := false
		c.mu.Lock()
		if c.starting == start && c.taskTurn == nil && c.turn == "" {
			var rejected *appError
			if errors.As(err, &rejected) {
				s.appRejectConversationLocked(c, start)
			} else {
				unconfirmed = c.active.ID != ""
			}
			c.endTurnLocked()
		}
		c.mu.Unlock()
		if unconfirmed {
			s.appDropIdleRecovery(c, start)
		}
	}
	return appTurnResultID(raw), err
}

func (c *appChat) busyNow() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.busy
}

// setEffort и effortNow держат уровень глубины под тем же замком, что и
// занятость: реплика пишет его из HTTP-горутины, а ход читает при отправке,
// и две одновременные реплики без замка гоняли бы строковое поле.
func (c *appChat) setEffort(e string) {
	c.mu.Lock()
	c.effort = e
	c.mu.Unlock()
}

func (c *appChat) effortNow() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.effort
}

// appBusyCap это срок без событий работы, после которого статус хода
// вызывает подозрение и рабочий конвейер сверяется с Codex.
const appBusyCap = 30 * time.Minute

func (s *server) appAutomaticReview(sid string, st chatStore) bool {
	return st.GroomSource != "" || s.appTaskOwns(sid, st)
}

type appFeedEvent struct {
	Method        string         `json:"method"`
	ThreadID      string         `json:"threadId,omitempty"`
	TurnID        string         `json:"turnId,omitempty"`
	Item          map[string]any `json:"item"`
	StartedAtMS   *int64         `json:"startedAtMs,omitempty"`
	CompletedAtMS *int64         `json:"completedAtMs,omitempty"`
}

func appEventIdentity(method, thread, turn, id string) string {
	if id == "" {
		return ""
	}
	return method + "\x00" + thread + "\x00" + turn + "\x00" + id
}

func (e *appFeedEvent) identity() string {
	if e == nil {
		return ""
	}
	id, _ := e.Item["id"].(string)
	return appEventIdentity(e.Method, e.ThreadID, e.TurnID, id)
}

type appFeedIndex struct {
	mu      sync.Mutex
	info    os.FileInfo
	offset  int64
	pending []byte
	lines   []int64
	seen    map[string]bool
}

// appMu защищает таблицу индексов. Свой замок каждого индекса
// упорядочивает доступ к его полям в горутинах одного процесса.
func (s *server) appFeedIndex(sid string) *appFeedIndex {
	s.appMu.Lock()
	defer s.appMu.Unlock()
	if s.appFeedIndexes == nil {
		s.appFeedIndexes = map[string]*appFeedIndex{}
	}
	if s.appFeedIndexes[sid] == nil {
		s.appFeedIndexes[sid] = &appFeedIndex{}
	}
	return s.appFeedIndexes[sid]
}

func (idx *appFeedIndex) remember(line []byte) {
	var record struct {
		App struct {
			Method   string `json:"method"`
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Item     struct {
				ID string `json:"id"`
			} `json:"item"`
		} `json:"app"`
	}
	if json.Unmarshal(line, &record) == nil {
		app := record.App
		if id := appEventIdentity(app.Method, app.ThreadID, app.TurnID, app.Item.ID); id != "" {
			idx.seen[id] = true
		}
	}
}

func (idx *appFeedIndex) refresh(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if idx.info == nil || !os.SameFile(idx.info, info) || info.Size() < idx.offset ||
		(info.Size() == idx.offset && !info.ModTime().Equal(idx.info.ModTime())) {
		idx.offset, idx.pending, idx.lines, idx.seen = 0, nil, nil, map[string]bool{}
	}
	if info.Size() > idx.offset {
		data, err := io.ReadAll(io.NewSectionReader(f, idx.offset, info.Size()-idx.offset))
		feedIO.opens.Add(1)
		feedIO.bytes.Add(int64(len(data)))
		if err != nil {
			return err
		}
		lineAt := idx.offset - int64(len(idx.pending))
		idx.offset += int64(len(data))
		data = append(idx.pending, data...)
		lines := bytes.Split(data, []byte{'\n'})
		for _, line := range lines[:len(lines)-1] {
			idx.lines = append(idx.lines, lineAt)
			lineAt += int64(len(line)) + 1
			idx.remember(line)
		}
		idx.pending = bytes.Clone(lines[len(lines)-1])
		if len(idx.pending) > 0 {
			idx.remember(idx.pending)
		}
	}
	idx.info = info
	return nil
}

// lineOffset находит начало JSONL записи. После перезапуска индекс читает
// прежние строки один раз, дальше подхватывает только дописанный хвост.
func (idx *appFeedIndex) lineOffset(file *os.File, seq int) (int64, bool) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if idx.refresh(file) != nil {
		return 0, false
	}
	if seq < len(idx.lines) {
		return idx.lines[seq], true
	}
	if seq == len(idx.lines) && len(idx.pending) > 0 {
		return idx.offset - int64(len(idx.pending)), true
	}
	return 0, false
}

// appFeedDir это каталог лент дороги app-server, рядом с записями разговоров.
func appFeedDir(home string) string {
	return filepath.Join(chatStoreDir(home), "appserver")
}

func (s *server) appFeedFile(sid string) string {
	return filepath.Join(appFeedDir(s.cfg.Home), sid+".jsonl")
}

// appFeedAppend дописывает записи в ленту разговора. Ключ записи это её номер
// в файле: он устойчив, как «источник:номер» транскриптной ленты, и по нему же
// режется история.
func (s *server) appFeedAppend(sid string, items []reply) error {
	file := s.appFeedFile(sid)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	lock, err := chat.Lock(file + ".lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	idx := s.appFeedIndex(sid)
	idx.mu.Lock()
	defer idx.mu.Unlock()
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := idx.refresh(f); err != nil {
		return err
	}
	if len(idx.pending) > 0 {
		if _, err := f.Write([]byte{'\n'}); err != nil {
			return err
		}
		idx.lines = append(idx.lines, idx.offset-int64(len(idx.pending)))
		idx.offset++
		idx.pending = nil
	}
	for _, it := range items {
		if id := it.App.identity(); id != "" {
			if idx.seen[id] {
				continue
			}
		}
		body, err := json.Marshal(it)
		if err != nil {
			return err
		}
		line := append(body, '\n')
		n, err := f.Write(line)
		if err != nil {
			return err
		}
		if n != len(line) {
			return io.ErrShortWrite
		}
		idx.lines = append(idx.lines, idx.offset)
		idx.offset += int64(n)
		if id := it.App.identity(); id != "" {
			idx.seen[id] = true
		}
	}
	idx.info, err = f.Stat()
	return err
}

// appFeedRead читает ленту разговора целиком: файл это и есть разговор, он
// растёт хвостом и не переписывается. Ключ и номер записи ставятся при чтении.
func (s *server) appFeedRead(sid string) []reply {
	data, err := os.ReadFile(s.appFeedFile(sid))
	if err != nil {
		return nil
	}
	return appFeedParse(data)
}

// appFeedParse разбирает ленту из прочитанного файла: ключ и номер записи это
// её строка в файле, и разбор отделён от чтения, чтобы поток брал записи и
// смещение хвоста из одного снимка.
func appFeedParse(data []byte) []reply {
	out := []reply{}
	for i, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if line == "" {
			continue
		}
		var it reply
		if json.Unmarshal([]byte(line), &it) != nil {
			continue
		}
		it.Seq, it.Key = i, fmt.Sprintf("app:%d", i)
		if appFeedDisplay(&it) {
			out = append(out, it)
		}
	}
	return out
}

func appFeedDisplay(it *reply) bool {
	if it.Role == "assistant" {
		it.Text, it.Materials = appMaterials(it.Text)
	}
	if it.Role == "user" {
		if it.Wire == "" {
			it.Wire = it.Text
		}
		original := it.Text
		projectPanelReply(it)
		if it.Text != original && it.Proposal != nil && strings.TrimSpace(it.Text) == "" {
			return false
		}
		w := cutWraps(it.Text)
		it.Text = w.rest
		if len(w.shots) > 0 {
			it.Shots = w.shots
		}
		if len(w.frags) > 0 {
			it.Frags = w.frags
		}
		if w.sel != "" {
			it.Sel, it.SelFile = w.sel, w.file
		}
		if w.pick != "" {
			it.Pick, it.PickScreen = w.pick, w.screen
		}
	}
	if it.Role == "tool" && (it.Tool == "userMessage" ||
		((it.Tool == "collabAgentToolCall" || it.Tool == "subAgentActivity") && it.App == nil && strings.TrimSpace(it.Text+it.Note) == "")) {
		return false
	}
	return true
}

func appFirst(items []reply) string {
	for _, it := range items {
		if it.Role != "user" {
			continue
		}
		if text := strings.TrimSpace(it.Text); text != "" {
			return truncate(text, 200)
		}
		if len(it.Shots) > 0 {
			return "Снимок экрана"
		}
		if len(it.Frags) > 0 {
			return "Текстовый фрагмент"
		}
	}
	return ""
}

// appLive отдает живой процесс разговора. Мёртвый процесс вычищается на месте:
// смерть могла прийти между заходами, и лента узнаёт о ней здесь же.
func (s *server) appLive(sid string) *appChat {
	s.appMu.Lock()
	c := s.appChats[sid]
	if c == nil {
		s.appMu.Unlock()
		return nil
	}
	if !c.proc.gone() {
		s.appMu.Unlock()
		return c
	}
	s.appMu.Unlock()
	s.appDead(sid, c)
	return nil
}

// appDead убирает мёртвый процесс из реестра и, если ход был открыт, называет
// его обрыв в ленте: вечного ожидания ответа дорога не оставляет.
func (s *server) appDead(sid string, expected *appChat) {
	s.appMu.Lock()
	c := s.appChats[sid]
	if c == nil || c != expected {
		s.appMu.Unlock()
		return
	}
	c.mu.Lock()
	c.retired = true
	delete(s.appChats, sid)
	s.appMu.Unlock()
	busy := c.busy
	c.busy = false
	why := c.proc.errWhyFmt()
	c.mu.Unlock()
	if busy {
		s.appFeedAppend(sid, []reply{{Role: "assistant", Fail: true,
			Text: "ход прерван: процесс клиента вышел (" + why + ")",
			Time: s.now().UTC().Format(time.RFC3339)}})
		s.logf("процесс app-server разговора %s вышел посреди хода", sid)
	}
}

type appThreadWriterConflict struct {
	thread string
	cause  error
}

func (e *appThreadWriterConflict) Error() string {
	return fmt.Sprintf("разговор %s открыт в другом клиенте Codex. Закройте этот разговор в другом клиенте, дождитесь выгрузки нити и повторите отправку здесь. История и выбранная модель сохранены", e.thread)
}

func (e *appThreadWriterConflict) Unwrap() error { return e.cause }

func (s *server) appAutonomousInstruction() (string, error) {
	root := devkitOwnTree()
	if profiles := s.harnesses().ProfileDir; profiles != "" {
		root = filepath.Dir(filepath.Dir(profiles))
	}
	if root == "" {
		return "", fmt.Errorf("не найден источник правил чата задачи; выполните devkitctl doctor --fix")
	}
	path := filepath.Join(root, "RULES.board.core.md")
	text, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("не удалось прочитать правила чата задачи %s: %w", path, err)
	}
	const section = "Автономная работа"
	lines, found := obey.SectionBody(string(text), section)
	body := strings.TrimSpace(strings.Join(lines, "\n"))
	if !found || body == "" {
		return "", fmt.Errorf("в %s нет раздела «%s»; выполните devkitctl doctor --fix", path, section)
	}
	return "## " + section + "\n\n" + body, nil
}

func (s *server) appTurnParams(c *appChat, text, effort string) map[string]any {
	params := map[string]any{
		"threadId": c.thread,
		"input":    []map[string]string{{"type": "text", "text": text}},
		"effort":   appEffort(effort),
	}
	if s.chatStoreRead(c.sid).Task == "" {
		return params
	}
	value := "autonomous = false"
	if p, ok := s.projectByName(c.project); ok && deployconf.Autonomous(p.Path) {
		value = "autonomous = true"
		instruction, err := s.appAutonomousInstruction()
		if err != nil {
			message := "правило автономной работы не обновилось: " + err.Error()
			s.logf("разговор %s: %s", c.sid, message)
			if err := s.appFeedAppend(c.sid, []reply{{Role: "note", Fail: true, Text: message, Time: s.now().UTC().Format(time.RFC3339)}}); err != nil {
				s.logf("предупреждение разговора %s не записалось: %v", c.sid, err)
			}
		} else {
			value += "\n\n" + instruction
		}
	}
	params["additionalContext"] = map[string]any{"devkit-autonomous": map[string]string{"kind": "application", "value": value}}
	return params
}

var errAppStarting = errors.New("клиент разговора уже запускается: дождитесь запуска и повторите отправку")
var errAppTurnBusy = errors.New("ход уже идёт: дождитесь ответа либо остановите ход кнопкой стоп")

// appSpawn поднимает клиент и готовит новую либо прежнюю нить. При отказе
// после запуска клиенту посылается сигнал остановки. Собранный хвост stderr
// добавляется к ошибке, если он непуст.
func (s *server) appSpawn(sid string, h *Harness, model, dir, project, thread string, cancelled ...<-chan struct{}) (*appChat, error) {
	s.appMu.Lock()
	if s.appStarting[sid] != nil || s.appChats[sid] != nil {
		s.appMu.Unlock()
		return nil, errAppStarting
	}
	started := make(chan struct{})
	s.appStarting[sid] = started
	s.appMu.Unlock()
	defer func() {
		s.appMu.Lock()
		delete(s.appStarting, sid)
		close(started)
		s.appMu.Unlock()
	}()
	c := &appChat{sid: sid, h: h, model: model, dir: dir, project: project, thread: thread}
	st := s.chatStoreRead(sid)
	c.automatic = s.appAutomaticReview(sid, st)
	toolEnv := map[string]string{"DEVKIT_CHAT_SESSION_ID": sid, "DEVKIT_HARNESS": h.Name}
	projects, _ := s.projects()
	paths := make([]string, 0, len(projects))
	for _, project := range projects {
		paths = append(paths, project.Path)
	}
	roots, _ := json.Marshal(paths)
	toolEnv["DEVKIT_CHAT_PROJECTS"] = string(roots)
	if st.GroomSource != "" {
		toolEnv["DEVKIT_TASK"], toolEnv["DEVKIT_GROOM_SOURCE"], toolEnv["DEVKIT_GROOM_MODE"] = st.GroomSource, st.GroomSource, st.GroomMode
	}
	s.appTaskToolEnv(sid, st, toolEnv)
	c.wait = s.appChatWaitLocal(sid, h, toolEnv)
	if c.wait.Root != "" {
		toolEnv[chatwait.Env] = c.wait.Value()
	}
	var env []string
	for key, value := range toolEnv {
		env = append(env, key+"="+value)
	}
	proc, err := s.appServerStart(h, dir, binPath(agentctlBin), func(method string, params json.RawMessage) {
		s.appNote(sid, method, params, c)
	}, env...)
	if err != nil {
		return nil, err
	}
	c.proc = proc
	if len(cancelled) > 0 && cancelled[0] != nil {
		s.appWorkers.Go(func() {
			select {
			case <-cancelled[0]:
				proc.kill()
			case <-proc.dead:
			}
		})
	}
	fail := func(err error) (*appChat, error) {
		proc.kill()
		// kill ждёт закрытия dead до пяти секунд. Дополнительная пауза
		// даёт сборщику stderr дочитать причину отказа.
		time.Sleep(200 * time.Millisecond)
		if tail := strings.TrimSpace(proc.errTail()); tail != "" {
			return nil, fmt.Errorf("%w (%s)", err, tail)
		}
		return nil, err
	}
	if _, err := proc.call("initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "devkit-dashboard", "version": "0"},
		"capabilities": map[string]any{"experimentalApi": true},
	}); err != nil {
		return fail(fmt.Errorf("клиент не поднялся: %w", err))
	}
	if err := proc.notify("initialized", map[string]any{}); err != nil {
		return fail(fmt.Errorf("клиент не принял приветствие: %w", err))
	}
	config := map[string]any{"tools.update_plan.enabled": true}
	for key, value := range toolEnv {
		config["shell_environment_policy.set."+key] = value
	}
	policy := map[string]any{"approvalPolicy": "on-request", "approvalsReviewer": "auto_review", "config": config, "sandbox": "workspace-write"}
	var configured json.RawMessage
	if thread != "" {
		policy["threadId"], policy["excludeTurns"] = thread, true
		configured, err = proc.call("thread/resume", policy)
		if err != nil {
			var rejected *appError
			if errors.As(err, &rejected) && strings.Contains(rejected.Message, "thread already has an active writer") {
				return fail(&appThreadWriterConflict{thread: thread, cause: err})
			}
			return fail(fmt.Errorf("нить разговора не продолжилась: %w", err))
		}
	} else {
		policy["cwd"], policy["model"], policy["sandbox"] = dir, model, "workspace-write"
		raw, err := proc.call("thread/start", policy)
		configured = raw
		if err != nil {
			return fail(fmt.Errorf("клиент не завёл разговор: %w", err))
		}
		var got struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		if json.Unmarshal(raw, &got) != nil || got.Thread.ID == "" {
			return fail(fmt.Errorf("клиент не назвал нить разговора"))
		}
		c.thread = got.Thread.ID
	}
	var actual struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		ApprovalPolicy string `json:"approvalPolicy"`
		Reviewer       string `json:"approvalsReviewer"`
		Sandbox        struct {
			Type string `json:"type"`
		} `json:"sandbox"`
	}
	if json.Unmarshal(configured, &actual) != nil || actual.ApprovalPolicy != "on-request" || actual.Reviewer != "auto_review" || actual.Sandbox.Type != "workspaceWrite" {
		return fail(fmt.Errorf("клиент не подтвердил workspace-write и автоматическую проверку эскалаций; обновите Codex"))
	}
	if thread != "" && actual.Thread.ID != thread {
		return fail(errors.New("клиент не подтвердил ID исходной нити Codex"))
	}
	s.appMu.Lock()
	s.appChats[sid] = c
	s.appMu.Unlock()
	// Смерть процесса после подъёма: о ней узнаёт лента сразу же, а не следующим
	// заходом человека в разговор.
	s.appWorkers.Go(func() {
		<-proc.dead
		s.appDead(sid, c)
	})
	return c, nil
}

// appEffort переводит уровень глубины дашборда в уровень клиента: верхний
// уровень клиента ниже дашбордного, и всё, что выше, идёт его потолком.
func appEffort(effort string) string {
	switch effort {
	case "low", "medium", "high", "xhigh":
		return effort
	default:
		return "xhigh"
	}
}

// appTurn отправляет реплику в нить и открывает ход. Занятость ставится до
// запроса: конец хода приходит уведомлением того же потока, вплотную за
// ответом и даже раньше него, и занятость, открытая после ответа, опаздывает
// за собственным погашением и висит вечно. Ручка отвечает сразу: реплика у
// клиента.
func (s *server) appTurn(c *appChat, text string, record bool) error {
	start, err := c.beginTurn(s.now(), nil)
	if err != nil {
		return err
	}
	if record {
		s.appSayRecord(c.sid, text)
	}
	_, err = s.appRequestTurn(c, start, s.appConversationTurnParams(c, text), nil)
	return err
}

func (s *server) appConversationTurnParams(c *appChat, text string) map[string]any {
	params := s.appTurnParams(c, text, c.effortNow())
	appChatWaitContext(c, params)
	st := s.chatStoreRead(c.sid)
	model := c.model
	if st.Harness == "" || st.Harness == c.h.Name {
		model = st.appModel()
	}
	if model != "" {
		params["model"] = model
	}
	return params
}

type appSendUnconfirmed struct{ cause error }

func (e *appSendUnconfirmed) Error() string {
	return "Codex не подтвердил приём уточнения. Возможно, оно уже доставлено: " + e.cause.Error()
}

type appUserDelivery struct {
	id     string
	turn   string
	start  *appTurnStart
	record func()
	mu     sync.Mutex
	seen   bool
}

func (d *appUserDelivery) confirm() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.seen {
		d.record()
		d.seen = true
	}
}

func (d *appUserDelivery) confirmed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seen
}

func (c *appChat) trackUserDelivery(d *appUserDelivery, turn string, start *appTurnStart) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.deliveries == nil {
		c.deliveries = map[string]*appUserDelivery{}
	}
	d.turn, d.start = turn, start
	c.deliveries[d.id] = d
}

func (s *server) appUserMessageReceived(c *appChat, id, turn string) {
	c.mu.Lock()
	d := c.deliveries[id]
	matched := d != nil && turn != "" && (d.turn == "" || d.turn == turn)
	var plan json.RawMessage
	if matched {
		plan = c.acceptTurnStartLocked(d.start, turn)
	}
	c.mu.Unlock()
	if matched {
		d.confirm()
	}
	if plan != nil {
		s.appPlanNote(c.sid, plan)
	}
}

func (s *server) appSend(c *appChat, text string) error {
	return s.appSendTracked(c, text, false)
}

func (s *server) appSendTracked(c *appChat, text string, requireAck bool) error {
	deadline := time.NewTimer(appCallCap)
	defer deadline.Stop()
	followUp := false
	record := func() { s.appSayRecord(c.sid, text) }
	var delivery *appUserDelivery
	track := func(turn string, start *appTurnStart) *appUserDelivery {
		if delivery == nil {
			delivery = &appUserDelivery{id: msgID(), record: record}
		}
		c.trackUserDelivery(delivery, turn, start)
		return delivery
	}
	defer func() {
		if delivery != nil {
			c.mu.Lock()
			delete(c.deliveries, delivery.id)
			c.mu.Unlock()
		}
	}()
	for {
		if delivery != nil && delivery.confirmed() {
			return nil
		}
		select {
		case <-deadline.C:
			return errAppTurnBusy
		default:
		}
		if followUp && c.proc.gone() {
			return errors.New("Codex завершился до повторной отправки уточнения")
		}
		c.mu.Lock()
		if !c.busy && c.starting == nil && !c.retired {
			if err := appChatWaitSupersede(c); err != nil {
				s.logf("прежнее ожидание разговора %s не снялось: %v", c.sid, err)
			}
			c.waitFinish = appChatWaitFinish{}
		}
		start, err := c.beginTurnLocked(s.now(), nil)
		starting, turn, task := c.starting, c.turn, c.taskTurn
		if err == nil {
			c.stopWait = false
		}
		c.mu.Unlock()
		if err == nil {
			if !followUp && !requireAck {
				record()
				_, err := s.appRequestTurn(c, start, s.appConversationTurnParams(c, text), nil)
				return err
			}
			d := track("", start)
			params := s.appConversationTurnParams(c, text)
			params["clientUserMessageId"] = d.id
			_, err := s.appRequestTurn(c, start, params, d.confirm)
			return d.result(err)
		}
		if task != nil {
			return errAppTurnBusy
		}
		if !errors.Is(err, errAppTurnBusy) {
			return err
		}
		if starting != nil {
			select {
			case <-starting.done:
			case <-deadline.C:
				return errAppTurnBusy
			}
			followUp = true
			continue
		}
		if turn == "" {
			return errAppTurnBusy
		}
		d := track(turn, nil)
		err = c.steer(turn, text, d)
		if d.confirmed() {
			return nil
		}
		if s.appRetryRejectedSteer(c, turn, err, deadline.C) {
			followUp = true
			continue
		}
		return d.result(err)
	}
}

func (c *appChat) steer(turn, text string, d *appUserDelivery) error {
	_, err := c.proc.callResult("turn/steer", map[string]any{
		"threadId":            c.thread,
		"expectedTurnId":      turn,
		"input":               []map[string]string{{"type": "text", "text": text}},
		"clientUserMessageId": d.id,
	}, func(raw json.RawMessage) {
		var ack struct {
			TurnID string `json:"turnId"`
		}
		if json.Unmarshal(raw, &ack) == nil && ack.TurnID == turn {
			d.confirm()
		}
	})
	return err
}

func (d *appUserDelivery) result(err error) error {
	if d.confirmed() {
		return nil
	}
	var rejected *appError
	if errors.As(err, &rejected) {
		switch rejected.Code {
		case float64(-32700), float64(-32600), float64(-32601), float64(-32602):
			return err
		}
	}
	if err == nil {
		err = errors.New("ответ не подтверждает ID хода")
	}
	return &appSendUnconfirmed{cause: err}
}

// Только явный отказ позволяет повторить отправку в другом ходе.
func appSteerRejection(turn string, err error) (ended, mismatch bool) {
	var rejected *appError
	if !errors.As(err, &rejected) || rejected.Code != float64(-32600) {
		return false, false
	}
	return rejected.Message == "no active turn to steer",
		strings.HasPrefix(rejected.Message, "expected active turn id `"+turn+"` but found `")
}

func (s *server) appRetryRejectedSteer(c *appChat, turn string, cause error, deadline <-chan time.Time) bool {
	inactive, mismatch := appSteerRejection(turn, cause)
	if !inactive && !mismatch {
		return false
	}
	c.mu.Lock()
	ended := !c.busy || c.turn != turn
	c.mu.Unlock()
	if ended || mismatch {
		return ended
	}
	raw, err := c.proc.call("thread/read", map[string]any{"threadId": c.thread})
	var got struct {
		Thread struct {
			ID     string `json:"id"`
			Status struct {
				Type string `json:"type"`
			} `json:"status"`
		} `json:"thread"`
	}
	readOK := err == nil && json.Unmarshal(raw, &got) == nil && got.Thread.ID == c.thread
	c.mu.Lock()
	if !c.busy || c.turn != turn {
		c.mu.Unlock()
		return true
	}
	if readOK && got.Thread.Status.Type == "idle" && c.starting == nil && c.taskTurn == nil {
		s.appClearActiveLocked(c)
		c.endTurnLocked()
		c.mu.Unlock()
		return true
	}
	completion := c.turnEnded
	c.mu.Unlock()
	if !readOK || got.Thread.Status.Type != "active" {
		return false
	}
	// Чтение состояния может опередить отдельный поток уведомлений Codex.
	select {
	case <-completion:
		return true
	case <-c.proc.dead:
		return false
	case <-deadline:
		return false
	}
}

func (c *appChat) endTurnLocked() {
	c.busy = false
	if c.turnEnded != nil {
		close(c.turnEnded)
		c.turnEnded = nil
	}
}

func (s *server) appCompleteTurn(c *appChat, turn string, completion appTurnCompletion) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taskTurn != nil || !c.busy || c.retired || turn == "" {
		return false
	}
	if turn == c.turn {
		c.waitFinish = appChatWaitFinish{turn: turn, waiting: completion.status == "completed" &&
			c.final.status == appChatWaitStatus && !c.waitingForUser}
		s.appRetryChatWaitFinishLocked(c)
		c.endTurnLocked()
		return true
	}
	if c.turn == "" && c.starting != nil && turn != c.previousTurn {
		if c.starting.completed == nil {
			c.starting.completed = make(map[string]appTurnCompletion)
		}
		c.starting.completed[turn] = completion
	}
	return false
}

func (s *server) appRetryChatWaitFinishLocked(c *appChat) {
	if c.waitFinish.turn == "" || c.final.reply.App != nil {
		return
	}
	if !s.appChatWaitFinishLocked(c, c.waitFinish) {
		return
	}
	s.appClearActiveLocked(c)
	if c.active.ID == "" {
		c.waitFinish = appChatWaitFinish{}
	}
}

func appTurnFailureMessage(raw json.RawMessage) string {
	var failure struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &failure) == nil {
		return failure.Message
	}
	var message string
	_ = json.Unmarshal(raw, &message)
	return message
}

func (s *server) appTurnFailureNote(c *appChat, turn, failure string) {
	if failure == "" {
		return
	}
	event := appFeedEvent{Method: "devkit/chatTurnFailure", ThreadID: c.thread, TurnID: turn, Item: map[string]any{"id": turn}}
	it := reply{Role: "note", Fail: true, Time: s.now().UTC().Format(time.RFC3339), App: &event,
		Text: "Ход Codex завершился отказом. " + failure + " Устраните причину и отправьте новую реплику, чтобы продолжить."}
	if err := s.appFeedAppend(c.sid, []reply{it}); err != nil {
		s.logf("отказ хода Codex %s не записался в ленту: %v", c.sid, err)
	}
}

// appNote разбирает уведомления сервера: элементы хода ложатся в ленту, конец
// хода гасит занятость, а ошибка хода приходит словами в тот же хвост ленты.
func (s *server) appNote(sid, method string, params json.RawMessage, source ...*appChat) {
	s.appMu.Lock()
	observed := s.appChats[sid]
	if len(source) > 0 && source[0] != observed {
		s.appMu.Unlock()
		return
	}
	if c := observed; c != nil {
		c.mu.Lock()
		if c.taskTurn != nil {
			c.taskTurn.note(method, params, time.Now())
		} else {
			s.appConversationProgressLocked(c, method, params)
		}
		c.mu.Unlock()
	}
	s.appMu.Unlock()
	s.appConversationNotice(observed, method, params)
	if method == "turn/plan/updated" {
		s.appPlanNote(sid, params)
		return
	}
	if method != "item/started" && method != "item/completed" && method != "turn/completed" {
		return
	}
	if method == "turn/completed" {
		var p struct {
			ThreadID string `json:"threadId"`
			Turn     struct {
				ID     string          `json:"id"`
				Status string          `json:"status"`
				Error  json.RawMessage `json:"error"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &p) != nil || observed == nil || p.ThreadID != observed.thread {
			return
		}
		failure := strings.TrimSpace(appTurnFailureMessage(p.Turn.Error))
		if failure == "" && p.Turn.Status == "failed" {
			failure = "Клиент не назвал причину."
		}
		s.appMu.Lock()
		c := s.appChats[sid]
		completed := c == observed && s.appCompleteTurn(c, p.Turn.ID, appTurnCompletion{status: p.Turn.Status, failure: failure})
		s.appMu.Unlock()
		if completed {
			s.appTurnFailureNote(observed, p.Turn.ID, failure)
		}
		return
	}
	now := s.now().UTC().Format(time.RFC3339)
	var event appFeedEvent
	if json.Unmarshal(params, &event) != nil || event.Item == nil {
		return
	}
	event.Method = method
	kind, _ := event.Item["type"].(string)
	if method == "item/started" && kind != "commandExecution" && kind != "collabAgentToolCall" && kind != "subAgentActivity" && kind != "userMessage" {
		return
	}
	s.appMu.Lock()
	owner := ""
	c := s.appChats[sid]
	if c != nil {
		owner = c.thread
	}
	s.appMu.Unlock()
	if kind == "userMessage" {
		if c != nil && event.ThreadID == owner {
			id, _ := event.Item["clientId"].(string)
			s.appUserMessageReceived(c, id, event.TurnID)
		}
		return
	}
	ownedFinal := s.appChatWaitFinal(observed, event, now)
	items := appItemReplies(event.Item, now)
	for i := range items {
		items[i].App = &event
		if event.ThreadID != "" && owner != "" && event.ThreadID != owner {
			items[i].Sub = event.ThreadID
		}
	}
	if len(items) > 0 {
		if err := s.appFeedAppend(sid, items); err != nil {
			s.logf("событие %s разговора %s не записалось: %v", method, sid, err)
		} else if ownedFinal {
			observed.chatWaitFinalStored(event)
		}
	}
	s.appChatWaitItem(observed, event)
}

func appItemReplies(item map[string]any, now string) []reply {
	str := func(k string) string {
		v, _ := item[k].(string)
		return v
	}
	switch str("type") {
	case "userMessage":
		return nil
	case "agentMessage":
		if text := str("text"); strings.TrimSpace(text) != "" {
			return []reply{{Role: "assistant", Text: text, Time: now}}
		}
		return nil
	case "commandExecution":
		out := reply{Role: "tool", Tool: "Bash", Time: now,
			Note: str("command"), Text: str("aggregatedOutput")}
		out.Args = map[string]string{"command": str("command")}
		out.Fail = str("status") == "failed" || str("status") == "declined"
		if code, ok := item["exitCode"].(float64); ok && code != 0 {
			out.Fail = true
		}
		return []reply{out}
	case "collabAgentToolCall":
		args := map[string]string{}
		for _, key := range []string{"prompt", "model", "reasoningEffort", "tool", "status"} {
			if v := str(key); v != "" {
				args[key] = v
			}
		}
		return []reply{{Role: "tool", Tool: "Agent", Time: now, About: str("tool"), Text: str("prompt"), Args: args, Fail: str("status") == "failed"}}
	case "subAgentActivity":
		if str("agentPath") == "" && str("agentThreadId") == "" {
			return nil
		}
		word := map[string]string{"started": "запущен", "interacted": "получил сообщение", "interrupted": "прерван", "completed": "завершён"}[str("kind")]
		if word == "" {
			word = str("kind")
		}
		details := []string{}
		for _, key := range []string{"agentPath", "agentThreadId", "model", "reasoningEffort"} {
			if v := str(key); v != "" {
				details = append(details, v)
			}
		}
		return []reply{{Role: "note", Mark: "agent", Time: now, Note: "Субагент: " + word, Sub: str("agentPath"), Text: strings.Join(details, "\n")}}
	case "reasoning":
		if text := str("text"); strings.TrimSpace(text) != "" {
			return []reply{{Role: "thinking", Text: text, Time: now}}
		}
		return nil
	default:
		kind := str("type")
		if kind == "" {
			return nil
		}
		note := strings.TrimSpace(str("command") + " " + str("name"))
		return []reply{{Role: "tool", Tool: kind, Note: note,
			Text: str("output") + str("aggregatedOutput"), Time: now}}
	}
}

// appSayRecord кладёт реплику человека в ленту: она и есть эхо отправки,
// транскрипта клиента дорога не читает.
func (s *server) appSayRecord(sid, text string) {
	it := reply{Role: "user", Text: text, Wire: text, Time: s.now().UTC().Format(time.RFC3339)}
	if !appFeedDisplay(&it) {
		return
	}
	if err := s.appFeedAppend(sid, []reply{it}); err != nil {
		s.logf("реплика разговора %s не записалась: %v", sid, err)
	}
}

func (s *server) appTaskSaveEffort(w http.ResponseWriter, sid, effort string) bool {
	if effort == "" {
		return true
	}
	if err := s.chatStoreUpdate(sid, func(current chatStore) chatStore {
		current.CxEffort = effort
		return current
	}); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "глубина разговора не записалась: " + err.Error()})
		return false
	}
	if live := s.appLive(sid); live != nil {
		live.setEffort(effort)
	}
	return true
}

func (s *server) appSayModelError(st chatStore, model string) error {
	if err := chatModelError(model); err != nil {
		return err
	}
	if st.appTaskRecorded() && !s.chatPairKnown(model, st.Harness) {
		return fmt.Errorf("модель %s недоступна в подписке %s: выберите актуальную модель в чате", model, st.Harness)
	}
	return nil
}

// В рабочей нити только конвейер начинает ходы. Уточнение адресуем
// текущему ходу, даже если он закончится до ответа на turn/steer.
func (s *server) appTaskSteer(w http.ResponseWriter, c *appChat, turn, text, claim string) bool {
	id := msgID()
	key := claim
	if key == "" {
		key = id
	}
	entry, err := s.appTaskQueueInsert(c.sid, appTaskMessage{ID: id, Claim: key, Text: text, Sent: true, Steering: true})
	if err != nil {
		appTaskQueueError(w, err)
		return true
	}
	if entry.ID != id {
		s.appTaskAcceptSay(w, c.sid, text, key, "", "")
		return true
	}
	d := &appUserDelivery{id: id, record: func() {
		if feedErr := s.appTaskQueueFeed(c.sid, entry); feedErr != nil {
			s.logf("уточнение %s не записалось в ленту: %v", id, feedErr)
		}
	}}
	c.trackUserDelivery(d, turn, nil)
	defer func() {
		c.mu.Lock()
		delete(c.deliveries, d.id)
		c.mu.Unlock()
	}()
	err = d.result(c.steer(turn, text, d))
	var rejected *appError
	if err == nil {
		if saveErr := s.appTaskQueueMark(c.sid, id, appTaskDelivery{sent: true, accepted: true}); saveErr != nil {
			s.logf("квитанция уточнения %s не записалась: %v", id, saveErr)
		}
		s.chatSayReceipt(c.sid, claim, "appserver", id)
		writeJSON(w, http.StatusOK, map[string]string{"way": "appserver", "session": c.sid, "app_message_id": id})
		return true
	}
	if errors.As(err, &rejected) {
		if releaseErr := s.appTaskSteerRejected(c.sid, id); releaseErr != nil {
			appTaskQueueError(w, releaseErr)
			return true
		}
		if ended, mismatch := appSteerRejection(turn, err); ended || mismatch {
			return false
		}
	}
	s.appSendResponse(w, c.sid, claim, err)
	return true
}

func (s *server) appSay(w http.ResponseWriter, found *Project, sid, text, claim, effort string) {
	s.appSayReceived(w, found, sid, text, claim, effort, "")
}

func (s *server) appSayReceived(w http.ResponseWriter, found *Project, sid, text, claim, effort, publicationQuestion string) {
	st := s.chatStoreRead(sid)
	a := s.appTaskFind(sid, "", "")
	var pending bool
	if a != nil || st.appTaskRecorded() && claim != "" {
		entry, waiting, err := s.appTaskQueueState(sid, claim)
		if err != nil {
			appTaskQueueError(w, err)
			return
		}
		if entry.ID != "" && (a != nil || entry.Steering || entry.Accepted) {
			s.appTaskAcceptSay(w, sid, text, claim, effort, publicationQuestion)
			return
		}
		pending = waiting
	}
	if a != nil {
		if !s.appTaskSaveEffort(w, sid, effort) {
			return
		}
		if a.recover && pending {
			s.appTaskAcceptSay(w, sid, text, claim, appTaskReplyEffort(effort, st.CxEffort), publicationQuestion)
			return
		}
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for {
			changed := a.nextTurn()
			if s.appTaskFind(sid, "", "") != a {
				s.appSayReceived(w, found, sid, text, claim, effort, publicationQuestion)
				return
			}
			c := s.appLive(sid)
			var turn string
			if c != nil {
				c.mu.Lock()
				if c.taskTurn != nil && c.busy && !c.retired {
					turn = c.turn
				}
				c.mu.Unlock()
			}
			if publicationQuestion == "" && turn != "" && s.appTaskSteer(w, c, turn, text, claim) {
				return
			}
			if a.recover {
				s.appTaskAcceptSay(w, sid, text, claim, appTaskReplyEffort(effort, st.CxEffort), publicationQuestion)
				return
			}
			// Между проходами ждём смены хода. После выхода владельца
			// заново проверяем право продолжить разговор в исходной нити.
			select {
			case <-changed:
			case <-deadline.C:
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "клиент задачи ещё не подтвердил новый ход"})
				return
			}
		}
	}
	wasTaskRun := st.TaskRun
	continuation, err := s.appTaskContinuation(found, sid, &st)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "refused": err.Error()})
		return
	}
	model, harness := st.appModel(), st.Harness
	if model == "" {
		model, harness = s.chatChoice(sid, "")
	}
	var entry appTaskMessage
	if continuation {
		if live := s.appLive(sid); live != nil && live.busyNow() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "ход прежнего клиента ещё идёт: дождитесь ответа либо остановите его кнопкой стоп"})
			return
		}
		if !s.appTaskSaveEffort(w, sid, effort) {
			return
		}
		if effort != "" {
			st.CxEffort = effort
		}
		entry, err = s.appTaskQueueReply(sid, appTaskMessage{Claim: claim, Text: text,
			Effort: appTaskReplyEffort(effort, st.CxEffort), PublicationQuestion: publicationQuestion})
		if err != nil {
			appTaskQueueError(w, err)
			return
		}
		if entry.Steering {
			appTaskSteerUnknown(w)
			return
		}
		if entry.Accepted {
			s.chatSayReceipt(sid, claim, "appserver", entry.ID)
			writeJSON(w, http.StatusOK, map[string]string{"way": "dup", "was": "appserver", "app_message_id": entry.ID})
			return
		}
	}
	if err := s.appSayModelError(st, model); err != nil {
		if continuation {
			s.appTaskRecoveryNote(sid, "Реплика сохранена в очереди. "+err.Error(), true, "model-"+st.TaskRunID)
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	h := s.chatHarnessOf(model, harness)
	if h == nil || !h.foreign() || continuation && st.Harness != h.Name {
		why := fmt.Sprintf("подписка разговора не определилась (модель %s): разложить слой: devkitctl doctor --fix", chatModelName(model, harness))
		if continuation {
			s.appTaskRecoveryNote(sid, "Реплика сохранена в очереди. "+why, true, "harness-"+st.TaskRunID)
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": why})
		return
	}
	// Уровень глубины ложится в запись разговора каждым изменением, а не только
	// сменой модели или нити: процесс смерти переживает, и без записи выбор
	// ползунка молча возвращался к умолчанию после каждого обрыва.
	effortSet := false
	if effort != "" && effort != st.CxEffort {
		st.CxEffort, effortSet = effort, true
	}
	if st.CxEffort == "" {
		st.CxEffort = "medium"
	}
	if continuation {
		waiting, err := s.appTaskRecoveryWaiting(found, sid, st)
		if err != nil {
			why := "Реплика сохранена в очереди. " + err.Error()
			s.appTaskRecoveryNote(sid, why, true, "waiting-"+st.TaskRunID)
			writeJSON(w, http.StatusConflict, map[string]string{"error": why})
			return
		}
		if waiting {
			s.appTaskQueued(w, sid, entry.ID)
			return
		}
		lock, err := s.appTaskLaunchLock(sid)
		if errors.Is(err, chat.ErrLocked) {
			s.appTaskQueued(w, sid, entry.ID)
			return
		}
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		defer lock.Close()
		if s.appTaskFind(sid, "", "") != nil {
			s.appTaskQueued(w, sid, entry.ID)
			return
		}
		s.raiseAppTask(w, found, sid, st, h, "", text, appTaskStartOptions{replyOnce: true}, entry)
		return
	}
	if wasTaskRun && !st.TaskRun {
		if err := s.chatStoreUpdate(sid, func(current chatStore) chatStore {
			if current.TaskRunID == st.TaskRunID && current.TaskRunPID == st.TaskRunPID {
				current.TaskRun = false
			}
			return current
		}); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "состояние завершённого запуска не записалось: " + err.Error()})
			return
		}
	}
	if live := s.appLive(sid); live != nil && live.automatic && st.TaskRunPID > 0 {
		if live.busyNow() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "ход ещё идёт: дождитесь ответа либо остановите его кнопкой стоп"})
			return
		}
		s.appDrop(sid, "закрытая задача продолжается обычным разговором")
	}
	dir := chatTree(found.Path, st.Task)
	if st.GroomTree != "" {
		dir = st.GroomTree
	}
	c := s.appLive(sid)
	if c != nil && c.h.Name != h.Name {
		if c.busyNow() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": errAppTurnBusy.Error()})
			return
		}
		s.appDrop(sid, "следующий ход выбранной подписки")
		c, st.Thread = nil, ""
	}
	if c == nil {
		var err error
		c, err = s.appSpawn(sid, h, model, dir, found.Name, st.Thread)
		if err != nil {
			msg := err.Error()
			s.logf("разговор %s не поднялся дорогой app-server: %s", sid, msg)
			status := http.StatusBadGateway
			var conflict *appThreadWriterConflict
			if errors.As(err, &conflict) || errors.Is(err, errAppStarting) {
				status = http.StatusConflict
			}
			body := map[string]string{"error": "чат не поднялся: " + msg}
			if status == http.StatusConflict {
				body["refused"] = msg
			}
			writeJSON(w, status, body)
			return
		}
	}
	c.setEffort(st.CxEffort)
	if st.Model == "" || st.Thread != c.thread || effortSet {
		if err := s.chatStoreUpdate(sid, func(current chatStore) chatStore {
			if current.Model == "" {
				current.Model, current.Harness, current.Protocol = model, harness, h.Protocol
			}
			if current.Harness == harness {
				current.Thread = c.thread
			}
			if effortSet {
				current.CxEffort = st.CxEffort
			}
			return current
		}); err != nil {
			s.logf("настройки разговора %s не записались: %v", sid, err)
		}
	}
	s.appSendResponse(w, sid, claim, s.appSend(c, text))
}

func (s *server) appSendResponse(w http.ResponseWriter, sid, claim string, err error) {
	if err != nil {
		if errors.Is(err, errAppTurnBusy) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "stuck": "ход чужого протокола идёт, реплика не принята"})
			return
		}
		msg := err.Error()
		s.logf("реплика разговора %s не ушла в app-server: %s", sid, msg)
		var unconfirmed *appSendUnconfirmed
		if errors.As(err, &unconfirmed) {
			s.chatSayUnconfirmed(sid, claim, msg)
			writeJSON(w, http.StatusBadGateway, map[string]string{"refused": msg})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "реплика не ушла: " + msg})
		return
	}
	s.chatSayDone(sid, claim, "appserver")
	s.logf("реплика подана в app-server разговор %s", sid)
	writeJSON(w, http.StatusOK, map[string]any{"way": "appserver", "session": sid,
		"message": "реплика ушла клиенту чужого протокола: ответ придёт в ленту"})
}

// appStart это подъём нового разговора с первой реплики: свежий ID, запись
// настроек и тот же ход, что у живого разговора. tmux-механики дороге не нужны,
// и ответ называет адрес ленты сразу, ждать родившейся сессии нечего.
func (s *server) appStart(w http.ResponseWriter, found *Project, id, blank, text, model, harness, effort string) {
	s.appStartRecord(w, found, id, blank, text, model, harness, effort, chatStore{})
}

func (s *server) appStartRecord(w http.ResponseWriter, found *Project, id, blank, text, model, harness, effort string, st chatStore) {
	h := s.chatHarnessOf(model, harness)
	if h == nil || !h.foreign() {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf(
			"модель %s не определилась подпиской чужого протокола", chatModelName(model, harness))})
		return
	}
	sid := "as" + msgID()
	st.Model, st.Harness, st.Protocol = model, harness, h.Protocol
	st.Task, st.Project, st.Born, st.CxEffort = id, found.Name, s.now().Unix(), effort
	if st.CxEffort == "" {
		st.CxEffort = "medium"
	}
	if err := s.chatStoreWrite(sid, st); err != nil {
		s.logf("настройки разговора %s не записались: %v", sid, err)
		if st.GroomSource != "" {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "контекст груминга не записался: " + err.Error()})
			return
		}
	}
	// Незачатая запись выросла этим разговором: панель, стоящая на её адресе,
	// переедет на живой разговор по полю Grown, как у tmux-дороги.
	if blank != "" && chatKeyRe.MatchString(blank) {
		if bs := s.chatStoreRead(blank); bs.Blank {
			bs.Blank, bs.Grown, bs.Lifted = false, sid, s.now().Unix()
			if err := s.chatStoreWrite(blank, bs); err != nil {
				s.logf("незачатая запись %s не пришилась к разговору %s: %v", blank, sid, err)
			}
		}
	}
	s.appSayRecord(sid, text)
	dir := chatTree(found.Path, id)
	if st.GroomTree != "" {
		dir = st.GroomTree
	}
	c, err := s.appSpawn(sid, h, model, dir, found.Name, "")
	if err != nil {
		msg := err.Error()
		s.logf("разговор %s не поднялся дорогой app-server: %s", sid, msg)
		s.appFeedAppend(sid, []reply{{Role: "assistant", Fail: true, Text: "чат не поднялся: " + msg, Time: s.now().UTC().Format(time.RFC3339)}})
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "чат не поднялся: " + msg})
		return
	}
	c.setEffort(st.CxEffort)
	st.Thread = c.thread
	if err := s.chatStoreWrite(sid, st); err != nil {
		s.logf("настройки разговора %s не записались: %v", sid, err)
	}
	if err := s.appTurn(c, text, false); err != nil {
		msg := err.Error()
		s.logf("первая реплика разговора %s не ушла: %s", sid, msg)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "чат поднялся, но реплика не ушла: " + msg})
		return
	}
	s.chatSayDone(sid, "", "appserver")
	s.logf("чат поднят дорогой app-server в %s (модель %s, адрес %s)",
		found.Name, chatModelName(model, harness), sid)
	writeJSON(w, http.StatusOK, map[string]any{"way": "appserver", "session": sid,
		"model": model, "harness": harness,
		"message": "чат поднят дорогой app-server: ответ придёт в ленту этого разговора"})
}

// appStop закрывает рабочий конвейер после сохранения стопа. Обычному
// разговору отправляет прерывание и снимает процесс, если ход не завершился.
// При снятии процесса пытается записать причину в ленту.
func (s *server) appStop(w http.ResponseWriter, sid string) {
	if a := s.appTaskFind(sid, "", ""); a != nil {
		if !s.setRecoveryStopped(w, a.root, a.task, true) {
			return
		}
		s.appTaskClose(a)
		writeJSON(w, http.StatusOK, map[string]string{"way": "stopped", "message": "конвейер задачи остановлен"})
		return
	}

	c := s.appLive(sid)
	if c == nil || !c.busyNow() {
		writeJSON(w, http.StatusOK, map[string]any{"way": "gone",
			"message": "ход не идёт: останавливать нечего"})
		return
	}
	c.mu.Lock()
	starting := c.starting
	c.mu.Unlock()
	const interruptCap = 3 * time.Second
	var err error
	if starting != nil {
		select {
		case <-starting.done:
		case <-time.After(interruptCap):
			err = errors.New("клиент не подтвердил запуск хода")
		}
	}
	c.mu.Lock()
	turn, done, busy := c.turn, c.turnEnded, c.busy
	c.mu.Unlock()
	if err == nil && busy {
		if turn == "" {
			err = errors.New("клиент не подтвердил ID хода")
		} else {
			_, err = c.proc.callResultWithin("turn/interrupt", map[string]any{"threadId": c.thread, "turnId": turn}, nil, interruptCap)
		}
	}
	if err == nil && busy {
		select {
		case <-done:
		case <-c.proc.dead:
			err = errors.New("клиент завершился до подтверждения остановки")
		case <-time.After(interruptCap):
			err = errors.New("клиент подтвердил запрос и не завершил ход за " + interruptCap.String())
		}
	}
	if !c.busyNow() {
		writeJSON(w, http.StatusOK, map[string]any{"way": "stopped",
			"message": "ход остановлен: реплика клиента оборвана"})
		return
	}
	reason := "ход остался активным после запроса остановки"
	if err != nil {
		reason = err.Error()
	}
	c.proc.kill()
	s.appMu.Lock()
	if s.appChats[sid] == c {
		delete(s.appChats, sid)
	}
	s.appMu.Unlock()
	c.mu.Lock()
	c.busy = false
	c.mu.Unlock()
	s.appFeedAppend(sid, []reply{{Role: "assistant", Fail: true,
		Text: "ход остановлен снятием процесса: " + reason,
		Time: s.now().UTC().Format(time.RFC3339)}})
	writeJSON(w, http.StatusOK, map[string]any{"way": "killed",
		"message": "Процесс снят. Причина: " + reason + ". Разговор можно продолжить новой репликой."})
}

// appDrop снимает процесс разговора целиком: под смену модели, уборку в архив
// и перезапуск. Лента остаётся, нить клиента продолжится следующим подъёмом.
func (s *server) appDrop(sid, why string) {
	s.appMu.Lock()
	for s.appStarting[sid] != nil {
		started := s.appStarting[sid]
		s.appMu.Unlock()
		<-started
		s.appMu.Lock()
	}
	c := s.appChats[sid]
	if c != nil {
		c.mu.Lock()
		c.retired = true
		c.mu.Unlock()
	}
	delete(s.appChats, sid)
	s.appMu.Unlock()
	if c == nil {
		return
	}
	c.proc.kill()
	s.logf("процесс app-server разговора %s снят: %s", sid, why)
}

// appStatus это состояние разговора для опроса панели: жив ли процесс, идёт
// ли ход и сколько он длится. Возраст хода говорит сервер, не браузер.
func (s *server) appStatus(w http.ResponseWriter, sid string) {
	c := s.appLive(sid)
	if c == nil {
		writeJSON(w, http.StatusOK, map[string]any{"session": sid, "live": false, "busy": false})
		return
	}
	c.mu.Lock()
	busy, waitingForUser, at, turn := c.busy, c.waitingForUser, c.turnAt, c.turn
	taskTurn := c.taskTurn != nil
	last := at
	if taskTurn {
		last = c.taskTurn.last
		waitingForUser = c.taskTurn.waitingForUser
	}
	c.mu.Unlock()
	out := map[string]any{"session": sid, "live": true, "busy": busy,
		"where": "app-server " + c.h.Name}
	if busy {
		out["status"] = "ход идёт"
		if turn != "" {
			out["turnId"] = turn
		}
		// Остановка действующего конвейера снимает всю работу. В старой
		// нити закрытой задачи обычный ход снова можно прервать из панели.
		out["canInterrupt"] = !taskTurn && s.appTaskFind(sid, "", "") == nil
		if !at.IsZero() {
			age := s.now().Sub(at)
			out["since"] = at.UnixMilli()
			out["sec"] = int(age / time.Second)
			if s.now().Sub(last) > appBusyCap {
				out["status"] = "ход идёт подозрительно долго"
			}
		}
		if waitingForUser {
			out["waitingForUser"] = true
			out["status"] = "ждёт ответа"
		}
	} else {
		out["status"] = "ждёт реплики"
		out["idle"] = true
	}
	writeJSON(w, http.StatusOK, out)
}

// appListRows собирает строки списка у дороги app-server: лента разговора это
// файл, и приходят они из своего каталога, а не из обхода транскриптов. Пустое
// имя проекта значит общий список машины.
func (s *server) appListRows(proj string) []chatEntry {
	ents, err := os.ReadDir(appFeedDir(s.cfg.Home))
	if err != nil {
		return nil
	}
	out := []chatEntry{}
	for _, de := range ents {
		name := de.Name()
		if de.IsDir() || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		sid := strings.TrimSuffix(name, ".jsonl")
		st := s.chatStoreRead(sid)
		if st.Protocol == "" || st.Hidden {
			continue
		}
		if proj != "" && st.Project != proj {
			continue
		}
		fi, err := de.Info()
		if err != nil {
			continue
		}
		e := chatEntry{ID: sid, Model: st.appModel(), PickHarness: st.Harness,
			Archived: st.Archived, TaskRun: st.appTaskRecorded()}
		e.State = chatDead
		if s.appLive(sid) != nil {
			e.State = chatLive
		}
		e.Harness = st.Harness
		if proj == "" {
			e.Project = st.Project
		}
		if st.Task != "" {
			e.Tasks = []string{st.Task}
		}
		e.Mtime = fi.ModTime().UTC().Format(time.RFC3339)
		e.Protocol = st.Protocol
		items := s.appFeedRead(sid)
		e.First = appFirst(items)
		e.Title = e.First
		if st.GroomSource != "" {
			e.Title = st.GroomSource + " груминг"
		}
		out = append(out, e)
	}
	return out
}

// appFeedServe отвечает лентой разговора чужого протокола той же формой, что
// лента транскрипта: шапка, окно записей и постраничная история по ключу. Лента
// это файл, целиком собранный чтением, и «раньше» режется по его номерам.
func (s *server) appFeedServe(w http.ResponseWriter, r *http.Request, sid string) {
	st := s.chatStoreRead(sid)
	file := s.appFeedFile(sid)
	fi, err := os.Stat(file)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error": fmt.Sprintf("ленты разговора %s нет: она появится первой репликой", sid)})
		return
	}
	if r.URL.Query().Get("stream") == "1" {
		s.appFeedStream(w, r, file)
		return
	}
	items := s.appFeedRead(sid)
	head := sessionInfo{ID: sid, Mtime: fi.ModTime().UTC().Format(time.RFC3339),
		Task: st.Task, Reply: "session", Harness: st.Harness, Protocol: st.Protocol,
		Live: s.appLive(sid) != nil}
	head.First = appFirst(items)
	n := intParam(r, "n", repliesDefault, repliesMax)
	total := len(items)
	kept := beforeCut(items, r.URL.Query().Get("before"))
	start := len(kept) > 0 && len(kept) <= n
	if len(kept) > n {
		kept = kept[len(kept)-n:]
	}
	resp := map[string]any{"session": sid, "head": head, "total": total,
		"items": kept, "start": start}
	if total == 0 {
		resp["note"] = "лента разговора пуста: ответ клиента появится здесь ходом"
	}
	s.chatSeenMark(sid)
	writeJSON(w, http.StatusOK, resp)
}

// appFeedStream это лента живым потоком: хвост файла уезжает событиями по
// мере записи, как у транскриптной ленты. Ключ записи это её номер в файле, и
// счётчик продолжает нумерацию чтения без разрыва.
func (s *server) appFeedStream(w http.ResponseWriter, r *http.Request, file string) {
	f, ok := sseOpen(w)
	if !ok {
		return
	}
	// Записи и смещение хвоста берутся из одного снимка файла: смещение из
	// раннего os.Stat опаздывало за записью, дописанной между Stat и открытием
	// потока, и она уезжала в панель дважды под двумя ключами.
	data, _ := os.ReadFile(file)
	items := appFeedParse(data)
	complete := lastComplete(data)
	off := int64(len(complete))
	if len(items) > repliesDefault {
		items = items[len(items)-repliesDefault:]
	}
	for _, it := range items {
		sseEvent(w, f, "", marshalReply(it))
	}
	if len(items) == 0 {
		sseEvent(w, f, "note", "лента разговора пуста: ответ клиента появится здесь ходом")
	}
	// Номер следующей записи файла: ключи потока продолжают нумерацию чтения,
	// чтобы панель, сменившая поток окном, не увидела одну запись под двумя
	// ключами.
	line := bytes.Count(complete, []byte{'\n'})
	t := time.NewTicker(tailPoll)
	defer t.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
			tail, end := readNewLines(file, off)
			if end < off || end == int64(len(tail)) {
				line = 0
			}
			off = end
			if len(tail) == 0 {
				continue
			}
			lines := bytes.Split(tail[:len(tail)-1], []byte{'\n'})
			if skipped := len(lines) - tailMax; skipped > 0 {
				line += skipped
				lines = lines[skipped:]
			}
			for _, ln := range lines {
				var it reply
				if json.Unmarshal(ln, &it) != nil {
					line++
					continue
				}
				it.Seq, it.Key = line, fmt.Sprintf("app:%d", line)
				line++
				if appFeedDisplay(&it) {
					sseEvent(w, f, "", marshalReply(it))
				}
			}
		}
	}
}

func (s *server) appCarrier(p *Project, sid string) (*appChat, error) {
	st := s.chatStoreRead(sid)
	h := s.chatHarnessOf(st.Model, st.Harness)
	if h == nil || !h.foreign() {
		return nil, fmt.Errorf("подписка разговора %s не определилась", sid)
	}
	c := s.appLive(sid)
	if c == nil {
		dir := chatTree(p.Path, st.Task)
		if st.GroomTree != "" {
			dir = st.GroomTree
		}
		var err error
		c, err = s.appSpawn(sid, h, st.Model, dir, p.Name, st.Thread)
		if err != nil {
			return nil, err
		}
		if err := s.chatStoreUpdate(sid, func(current chatStore) chatStore {
			current.Thread = c.thread
			return current
		}); err != nil {
			return nil, err
		}
	}
	c.setEffort(st.CxEffort)
	return c, nil
}

func (s *server) appCarrierTurn(p *Project, sid, text string) error {
	c, err := s.appCarrier(p, sid)
	if err != nil {
		return err
	}
	err = s.appTurn(c, text, true)
	if errors.Is(err, errAppTurnBusy) {
		return fmt.Errorf("ход уже идёт: ответ согласования пока не доставлен")
	}
	return err
}
