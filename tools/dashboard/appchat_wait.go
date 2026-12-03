package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/chatwait"
	"github.com/dronrider/devkit/internal/taskhead"
)

const appWaitInstructions = `Доводи поручение до результата. Если продолжается тест или работа соседнего агента, сообщи о ходе работы и назначь следующую проверку командой agentctl chat-wait arm 60s. Команда печатает билет. Попроси соседа прислать результат привычным каналом и вызвать agentctl chat-wait signal <билет> из своей сессии на машине дашборда. Для фоновой команды с ID сессии используй agentctl chat-wait arm 60s --command <ID сессии>. Для долгого теста сохраняй полный вывод и код выхода в рабочем дереве, если они иначе потеряются при переподключении.

Пока доступен текущий ход, дожидайся события через wait_agent или write_stdin с ограниченным интервалом либо через доступный аналог. Запись таймера в пользовательский каталог может потребовать обычной автоматической проверки расширенных прав для этой команды. По сигналу или сроку проверь фактический исход. Пока операция идёт, назначь следующую проверку через agentctl chat-wait arm 60s <билет> с тем же билетом и при наличии ID команды снова укажи --command. По окончании операции вызови agentctl chat-wait clear и продолжи поручение.

Финальный ответ передай объектом {"status":"...","text":"..."}. Выбери waiting_for_operation, когда ещё идёт операция и нужно автоматически продолжить после её проверки. Если билет не удалось получить, дашборд назначит проверку через минуту. Выбери needs_user, только когда работу невозможно продолжить без человека. Укажи в text, что остановило работу и какое конкретное действие или ответ нужны. Выбери done только после выполнения поручения и проверки результата. Дашборд показывает человеку text. Промежуточные сообщения пиши обычным текстом.`

const appChatWaitStatus = "waiting_for_operation"

var errAppChatWaitHistoryEmpty = errors.New("в истории нити нет исходного хода")

type appChatFinal struct {
	Status string `json:"status"`
	Text   string `json:"text"`
}

type appChatFinalReply struct {
	status string
	reply  reply
}

func (c *appChat) chatWaitFinalStored(event appFeedEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.turn == event.TurnID && c.final.reply.App != nil && c.final.reply.App.identity() == event.identity():
		c.final.reply = reply{}
	case c.starting != nil:
		item := c.starting.finals[event.TurnID]
		if item.reply.App != nil && item.reply.App.identity() == event.identity() {
			item.reply = reply{}
			c.starting.finals[event.TurnID] = item
		}
	}
}

func (s *server) appRetryChatWaitFinish(c *appChat, markerID string) {
	c.mu.Lock()
	if c.busy || c.retired || c.active.ID != markerID || c.waitFinish.turn == "" {
		c.mu.Unlock()
		return
	}
	pending := c.final.reply
	c.mu.Unlock()
	if pending.App != nil {
		if err := s.appFeedAppend(c.sid, []reply{pending}); err != nil {
			s.logf("итог разговора Codex %s не записался в ленту: %v", c.sid, err)
			return
		}
		c.chatWaitFinalStored(*pending.App)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.busy && !c.retired && c.active.ID == markerID {
		s.appRetryChatWaitFinishLocked(c)
	}
}

func appChatStructuredFinal(text, phase string) (appChatFinal, bool) {
	var wire struct {
		Status string  `json:"status"`
		Text   *string `json:"text"`
	}
	if phase != "" && phase != "final_answer" || json.Unmarshal([]byte(text), &wire) != nil || wire.Text == nil {
		return appChatFinal{}, false
	}
	switch wire.Status {
	case "done", "needs_user", appChatWaitStatus:
		return appChatFinal{Status: wire.Status, Text: *wire.Text}, true
	default:
		return appChatFinal{}, false
	}
}

func (s *server) appChatWaitLocal(sid string, h *Harness, toolEnv map[string]string) chatwait.Local {
	if h.Protocol != taskhead.CodexAppProtocol || toolEnv[taskhead.LockFromEnv] != "" {
		return chatwait.Local{}
	}
	return chatwait.New(chatwait.Root(s.cfg.Home), sid)
}

func appChatWaitContext(c *appChat, params map[string]any) {
	if c.wait.Root == "" {
		return
	}
	context, _ := params["additionalContext"].(map[string]any)
	if context == nil {
		context = map[string]any{}
		params["additionalContext"] = context
	}
	context["devkit-chat-wait"] = map[string]string{"kind": "application", "value": appWaitInstructions}
	params["outputSchema"] = map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"status", "text"},
		"properties": map[string]any{
			"status": map[string]any{"type": "string", "enum": []string{"done", "needs_user", appChatWaitStatus}},
			"text":   map[string]string{"type": "string"},
		},
	}
}

// appChatWaitOpenLocked выполняется в обработчике ответа до чтения следующего
// события клиента. Ранее остановленный ход уже не может снова взвести таймер.
func (s *server) appChatWaitOpenLocked(c *appChat, turn string) {
	if c.wait.Root == "" {
		return
	}
	if c.busy && c.turn == turn && c.taskTurn == nil && !c.stopWait {
		if err := c.wait.Open(c.thread, turn, c.active.Parent); err != nil {
			s.logf("таймер разговора %s недоступен: %v", c.sid, err)
		}
	}
}

type appChatWaitFinish struct {
	turn    string
	waiting bool
}

// При ошибке диска квитанция активного хода остаётся для повторной сверки.
func (s *server) appChatWaitFinishLocked(c *appChat, finish appChatWaitFinish) bool {
	if c.wait.Root == "" || c.stopWait {
		return true
	}
	if err := c.wait.Finish(c.thread, finish.turn, c.active.Parent, finish.waiting, s.now().Add(time.Minute)); err != nil {
		s.logf("исход ожидания разговора %s не записался: %v", c.sid, err)
		return false
	}
	return true
}

func appChatWaitSupersede(c *appChat) error {
	if c.wait.Root == "" {
		return nil
	}
	return chatwait.Cancel(c.wait.Root, c.sid)
}

// Только финал собственного хода меняет его ожидание. До квитанции
// turn/start храним исход по ID и применяем только после подтверждения.
func (s *server) appChatWaitFinal(c *appChat, event appFeedEvent, now string) bool {
	if c == nil || c.wait.Root == "" || event.ThreadID != c.thread || event.TurnID == "" {
		return false
	}
	if event.Method != "item/completed" || event.Item["type"] != "agentMessage" {
		return false
	}
	text, _ := event.Item["text"].(string)
	phase, _ := event.Item["phase"].(string)
	final, ok := appChatStructuredFinal(text, phase)
	if !ok && phase != "final_answer" {
		return false
	}
	s.appMu.Lock()
	defer s.appMu.Unlock()
	if s.appChats[c.sid] != c {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taskTurn != nil {
		return false
	}
	if ok {
		event.Item["text"] = final.Text
	}
	if !c.busy || c.stopWait {
		return false
	}
	item := appChatFinalReply{status: final.Status}
	if items := appItemReplies(event.Item, now); len(items) > 0 {
		item.reply = items[0]
		item.reply.App = &event
	}
	if c.turn == event.TurnID {
		c.final = item
		return true
	} else if c.turn == "" && c.starting != nil && event.TurnID != c.starting.previous {
		if c.starting.finals == nil {
			c.starting.finals = make(map[string]appChatFinalReply)
		}
		c.starting.finals[event.TurnID] = item
		return true
	}
	return false
}

// appChatWaitUserLocked снимает таймер, пока Codex ждёт ответа человека.
func (s *server) appChatWaitUserLocked(c *appChat, waiting bool) {
	if c.wait.Root == "" {
		return
	}
	var err error
	if waiting {
		err = chatwait.Cancel(c.wait.Root, c.sid)
	} else if !c.stopWait && c.turn != "" {
		err = c.wait.Open(c.thread, c.turn, c.active.Parent)
	}
	if err != nil {
		s.logf("при ожидании ответа таймер разговора %s не обновился: %v", c.sid, err)
	}
}

func (s *server) appChatWaitItem(c *appChat, event appFeedEvent) {
	if c == nil || c.wait.Root == "" || event.ThreadID != c.thread || event.Method != "item/completed" ||
		event.Item["type"] != "commandExecution" {
		return
	}
	switch event.Item["status"] {
	case "completed", "failed", "declined":
	default:
		return
	}
	process, _ := event.Item["processId"].(string)
	var exitCode *int
	if n, ok := event.Item["exitCode"].(float64); ok {
		code := int(n)
		exitCode = &code
	}
	if err := c.wait.ProcessDone(c.thread, process, exitCode); err != nil {
		s.logf("окончание команды разговора %s не передано таймеру: %v", c.sid, err)
	}
}

func (s *server) appChatWaitKeeper(stop <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		s.appChatWaitTick(stop)
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}

func (s *server) appChatWaitTick(stop <-chan struct{}) {
	root := chatwait.Root(s.cfg.Home)
	ids, err := chatwait.Pending(root)
	if err != nil {
		s.logf("каталог таймеров разговоров не прочитан: %v", err)
		return
	}
	var pending sync.WaitGroup
	for _, sid := range ids {
		mark, err := chatwait.Read(root, sid)
		if err != nil {
			s.logf("таймер разговора %s не прочитан: %v", sid, err)
			continue
		}
		if !mark.Ready(s.now()) {
			continue
		}
		pending.Go(func() {
			if err := s.appChatWaitWake(stop, root, sid); err != nil && !appRecoveryStopped(stop) &&
				!errors.Is(err, chat.ErrLocked) && !errors.Is(err, errAppTurnBusy) &&
				!errors.Is(err, errAppStarting) && !errors.Is(err, errAppConversationSuperseded) {
				s.logf("проверка ожидания разговора %s: %v", sid, err)
				s.appChatWaitNote(sid, mark.Generation+"-retry", "Доставка проверки ожидания не подтверждена: "+err.Error(), true)
			}
		})
	}
	pending.Wait()
}

func (s *server) appChatWaitWake(stop <-chan struct{}, root, sid string) error {
	select {
	case <-stop:
		return nil
	default:
	}
	lock, err := s.appTaskLaunchLock(sid)
	if err != nil {
		return err
	}
	defer lock.Close()

	mark, err := chatwait.Read(root, sid)
	if err != nil || !mark.Ready(s.now()) {
		return err
	}
	st, err := s.appTaskRecoveryStore(sid)
	if err != nil {
		return err
	}
	if st.Archived || st.Hidden || st.Blank || st.Thread != mark.Thread ||
		st.Protocol != taskhead.CodexAppProtocol || s.appTaskFind(sid, "", "") != nil {
		return chatwait.Consume(root, sid, mark)
	}
	c := s.appLive(sid)
	if c != nil && c.busyNow() || s.appConversationActive(sid) {
		return nil
	}
	if s.appChatNeedsUser(sid) {
		return chatwait.Consume(root, sid, mark)
	}
	known := false
	if c != nil {
		c.mu.Lock()
		known = mark.Confirmed && mark.Turn != "" && mark.Turn == c.turn
		c.mu.Unlock()
	}
	exhausted := mark.Attempts >= 3
	if !exhausted {
		// Квитанция попытки переживает рестарт. В неоднозначном случае
		// сверяем ID сообщения с нитью, прежде чем повторять turn/start.
		attempt, err := chatwait.Attempt(root, sid, mark, s.now().Add(30*time.Second))
		if err != nil || !attempt {
			return err
		}
	}

	c, err = s.appChatWaitClient(stop, sid, st, c)
	if err == nil && c == nil {
		return chatwait.Consume(root, sid, mark)
	}
	clientID := "devkit-chat-wait-" + mark.Generation
	if err == nil && (!known || !mark.RetryAt.IsZero()) {
		var verified bool
		verified, err = s.appChatWaitVerify(c, mark, clientID)
		if err == nil && !verified {
			return nil
		}
	}
	if exhausted {
		if appRecoveryStopped(stop) {
			return nil
		}
		if errors.Is(err, errAppChatWaitHistoryEmpty) {
			err = nil
		}
		return s.appChatWaitAbandon(root, sid, mark, err)
	}
	if err != nil {
		return err
	}

	c.mu.Lock()
	if c.stopWait {
		c.mu.Unlock()
		return nil
	}
	current, err := chatwait.Read(root, sid)
	if err != nil || current.Generation != mark.Generation || !current.Confirmed {
		c.mu.Unlock()
		return err
	}
	// A user turn can finish while the keeper is verifying history. Only
	// the most recent turn of this client may still request a wake.
	if !c.busy && c.turn != "" && current.Turn != c.turn {
		c.mu.Unlock()
		return chatwait.Consume(root, sid, current)
	}
	start, err := c.beginTurnLocked(s.now(), nil)
	if err == nil {
		start.previous, c.previousTurn = current.Turn, current.Turn
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	reason := appChatWaitReason(current)
	text := "Служебная проверка по назначенному тобой таймеру. " + reason +
		" Проверь исход ожидаемой операции и продолжи поручение. Если операция ещё идёт, взведи следующую проверку с тем же билетом."
	params := s.appConversationTurnParams(c, text)
	params["clientUserMessageId"], params["turnTrigger"] = clientID, "devkit-chat-wait"
	turn, err := s.appRequestTurn(c, start, params, func() {
		if err := chatwait.Consume(root, sid, mark); err != nil {
			s.logf("подтверждённая проверка разговора %s осталась в очереди: %v", sid, err)
		}
		s.appChatWaitNote(sid, clientID, reason, false)
	})
	if err == nil && turn == "" {
		c.mu.Lock()
		if c.turn == "" && c.active.ID == clientID {
			s.appClearActiveLocked(c)
			c.endTurnLocked()
		}
		c.mu.Unlock()
		return errors.New("Codex не подтвердил ID хода проверки")
	}
	return err
}

func (s *server) appChatWaitVerify(c *appChat, mark chatwait.Mark, clientID string) (bool, error) {
	root, sid := c.wait.Root, c.sid
	history, err := s.appReadConversation(c, appActiveTurn{})
	if err != nil {
		return false, err
	}
	if history.Status.Type != "idle" {
		return false, fmt.Errorf("нить Codex имеет состояние %s", history.Status.Type)
	}
	if len(history.Turns) == 0 && mark.Confirmed {
		return false, errAppChatWaitHistoryEmpty
	}
	for _, turn := range history.Turns {
		if turn.received(clientID) {
			if err := s.appChatWaitNote(sid, clientID, "Codex подтвердил доставку проверки по истории нити.", false); err != nil {
				return false, err
			}
			return false, chatwait.Consume(root, sid, mark)
		}
	}
	if len(history.Turns) > 0 {
		last := history.Turns[len(history.Turns)-1]
		if last.ItemsView != "" && last.ItemsView != "full" {
			return false, errors.New("клиент не подтвердил полную запись последнего хода Codex")
		}
		item, final := last.final()
		if last.ID != "" && (mark.Turn == "" || mark.Turn == last.ID) &&
			(last.Status == "completed" || last.Status == "interrupted") &&
			(final.Status == appChatWaitStatus || mark.Confirmed && item.Type == "" && last.Status == "completed") {
			return chatwait.Confirm(root, sid, mark, last.ID)
		}
	}
	return false, chatwait.Consume(root, sid, mark)
}

// appChatWaitClient возвращает nil без ошибки, если продолжением владеет
// конвейер задачи.
func (s *server) appChatWaitClient(stop <-chan struct{}, sid string, st chatStore, c *appChat) (*appChat, error) {
	project, ok := s.projectByName(st.Project)
	if !ok {
		return nil, errors.New("исходный проект Codex недоступен")
	}
	if st.appTaskRecorded() {
		owned, err := s.appTaskContinuation(project, sid, &st)
		if err != nil {
			return nil, err
		}
		if owned {
			return nil, nil
		}
	}
	if c == nil {
		h := s.chatHarnessOf(st.appModel(), st.Harness)
		if h == nil || h.Protocol != taskhead.CodexAppProtocol || st.Harness != "" && h.Name != st.Harness {
			return nil, errors.New("исходный проект или подписка Codex недоступны")
		}
		dir := chatTree(project.Path, st.Task)
		if st.GroomTree != "" {
			dir = st.GroomTree
		}
		var err error
		c, err = s.appSpawn(sid, h, st.appModel(), dir, project.Name, st.Thread, stop)
		if err != nil {
			return nil, err
		}
		c.setEffort(st.CxEffort)
	}
	if c.thread != st.Thread || st.Harness != "" && c.h.Name != st.Harness {
		return nil, errors.New("нить или подписка разговора сменились")
	}
	return c, nil
}

func (s *server) appChatWaitAbandon(root, sid string, mark chatwait.Mark, cause error) error {
	text := "В истории нити нет подтверждения доставки проверки после трёх попыток."
	if cause != nil {
		text = "Дашборд не смог сверить историю нити после трёх попыток: " + cause.Error()
	}
	text += " Проверьте, продолжил ли Codex работу, и при необходимости отправьте реплику в этот чат."
	if err := s.appChatWaitNote(sid, mark.Generation+"-abandoned", text, true); err != nil {
		return err
	}
	return chatwait.Consume(root, sid, mark)
}

func (s *server) appChatWaitNote(sid, id, text string, failed bool) error {
	event := appFeedEvent{Method: "devkit/chatWait", Item: map[string]any{"id": id}}
	err := s.appFeedAppend(sid, []reply{{Role: "note", Note: "Проверка ожидания", Text: text, Fail: failed,
		Time: s.now().UTC().Format(time.RFC3339), App: &event}})
	if err != nil {
		s.logf("проверка ожидания разговора %s не записалась в ленту: %v", sid, err)
	}
	return err
}

func appChatWaitReason(mark chatwait.Mark) string {
	switch mark.Signal {
	case "neighbor":
		return "Сосед прислал сигнал."
	case "process":
		if mark.ExitCode != nil {
			return fmt.Sprintf("Ожидаемая команда закончилась с кодом %d.", *mark.ExitCode)
		}
		return "Ожидаемая команда закончилась."
	default:
		return "Наступил срок проверки."
	}
}
