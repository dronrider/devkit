package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/chatwait"
	"github.com/dronrider/devkit/internal/taskhead"
)

// ID передаётся как clientUserMessageId до того, как Codex назовёт ID хода.
type appActiveTurn struct {
	ID       string `json:"id"`
	Thread   string `json:"thread"`
	Turn     string `json:"turn,omitempty"`
	Parent   string `json:"parent,omitempty"`
	Waiting  bool   `json:"waiting,omitempty"`
	Attempts int    `json:"attempts,omitempty"`
	RetryAt  int64  `json:"retryAt,omitempty"`
	Failure  string `json:"failure,omitempty"`
}

const appConversationRecoveryLimit = 5

var errAppConversationSuperseded = errors.New("восстановление хода уже отменено либо разговор продолжился")

func (s *server) appActiveDir() string {
	return filepath.Join(chatStoreDir(s.cfg.Home), "app-active")
}

func (s *server) appActiveRead(sid string) (appActiveTurn, error) {
	var marker appActiveTurn
	raw, err := os.ReadFile(filepath.Join(s.appActiveDir(), sid+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return marker, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &marker)
	}
	if err != nil {
		return appActiveTurn{}, err
	}
	if marker.ID == "" || marker.Thread == "" {
		return appActiveTurn{}, errors.New("неполная запись активного хода")
	}
	if marker.Attempts < 0 || marker.Attempts > appConversationRecoveryLimit {
		return appActiveTurn{}, errors.New("неверное число попыток восстановления активного хода")
	}
	return marker, nil
}

func (s *server) appConversationActive(sid string) bool {
	marker, err := s.appActiveRead(sid)
	return err != nil || marker.ID != "" && !marker.Waiting
}

func (s *server) appActiveUpdate(sid, previous string, next *appActiveTurn) (bool, error) {
	dir := s.appActiveDir()
	lock, err := chat.Lock(filepath.Join(dir, "locks", sid))
	if err != nil {
		return false, err
	}
	defer lock.Close()
	if previous != "" {
		current, err := s.appActiveRead(sid)
		if err != nil || current.ID != previous {
			return false, err
		}
	}
	path := filepath.Join(dir, sid+".json")
	if next == nil {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return err == nil, err
	}
	err = chat.WriteJSON(path, next)
	return err == nil, err
}

func (s *server) appArmConversation(c *appChat, start *appTurnStart, params map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if start.cancelled {
		return errAppConversationSuperseded
	}
	if c.h == nil || c.h.Protocol != taskhead.CodexAppProtocol || c.taskTurn != nil {
		return nil
	}
	id, _ := params["clientUserMessageId"].(string)
	if id == "" {
		id = msgID()
		params["clientUserMessageId"] = id
	}
	next := appActiveTurn{ID: id, Thread: c.thread}
	next.Parent, _ = params["parentTurnId"].(string)
	next.Attempts, next.RetryAt, next.Failure = start.recoverFrom.Attempts, start.recoverFrom.RetryAt, start.recoverFrom.Failure
	saved, err := s.appActiveUpdate(c.sid, start.recoverFrom.ID, &next)
	if err != nil {
		return fmt.Errorf("активный ход не записался: %w", err)
	}
	if !saved {
		return errAppConversationSuperseded
	}
	c.active = next
	return nil
}

func (s *server) appRememberTurnLocked(c *appChat, turn string) {
	if c.active.ID == "" || turn == "" || c.active.Turn == turn {
		return
	}
	c.active.Turn = turn
	if _, err := s.appActiveUpdate(c.sid, c.active.ID, &c.active); err != nil {
		s.logf("ID хода Codex %s не записался: %v", c.sid, err)
	}
}

func (s *server) appClearActiveLocked(c *appChat) {
	if c.active.ID == "" {
		return
	}
	if _, err := s.appActiveUpdate(c.sid, c.active.ID, nil); err != nil {
		s.logf("активный ход Codex %s не снялся: %v", c.sid, err)
		return
	}
	c.active = appActiveTurn{}
}

func (s *server) appRejectConversationLocked(c *appChat, start *appTurnStart) {
	if c.active.ID == "" {
		return
	}
	if from := start.recoverFrom; from.ID != "" {
		if _, err := s.appActiveUpdate(c.sid, c.active.ID, &from); err != nil {
			s.logf("отказ продолжения хода Codex %s не записался: %v", c.sid, err)
		}
		c.active = appActiveTurn{}
		return
	}
	s.appClearActiveLocked(c)
}

func (s *server) appConversationDisarm(sid string) error {
	c := s.appLive(sid)
	if c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.stopWait = true
		if c.starting != nil && c.taskTurn == nil {
			c.starting.cancelled = true
		}
	}
	waitErr := chatwait.Cancel(chatwait.Root(s.cfg.Home), sid)
	_, err := s.appActiveUpdate(sid, "", nil)
	if err == nil && c != nil {
		c.active = appActiveTurn{}
	}
	return errors.Join(waitErr, err)
}

func (s *server) appChatNeedsUser(sid string) bool {
	if marker, _ := s.appActiveRead(sid); marker.Waiting {
		return true
	}
	if c := s.appLive(sid); c != nil {
		c.mu.Lock()
		waiting := c.waitingForUser
		c.mu.Unlock()
		if waiting {
			return true
		}
	}
	return len(s.handedAsks(sid, s.binds(), s.now())) > 0
}

type appConversationStatus struct {
	Type        string   `json:"type"`
	ActiveFlags []string `json:"activeFlags"`
}

func (status appConversationStatus) needsUser() bool {
	return slices.Contains(status.ActiveFlags, "waitingOnUserInput")
}

func (s *server) appConversationNotice(c *appChat, method string, raw json.RawMessage) {
	switch method {
	case "thread/status/changed", "item/tool/requestUserInput", "mcpServer/elicitation/request",
		"item/permissions/requestApproval", "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
	default:
		return
	}
	if c == nil {
		return
	}
	var event struct {
		ThreadID   string                `json:"threadId"`
		TurnID     string                `json:"turnId"`
		ItemID     string                `json:"itemId"`
		IsBlocking *bool                 `json:"isBlocking"`
		Status     appConversationStatus `json:"status"`
		Questions  []struct {
			Text   string `json:"question"`
			Secret bool   `json:"isSecret"`
		} `json:"questions"`
	}
	if json.Unmarshal(raw, &event) != nil || event.ThreadID != c.thread {
		return
	}
	if method == "item/tool/requestUserInput" && event.IsBlocking != nil && !*event.IsBlocking {
		return
	}
	if method == "thread/status/changed" && event.Status.Type != "active" {
		return
	}
	s.appMu.Lock()
	if s.appChats[c.sid] != c {
		s.appMu.Unlock()
		return
	}
	c.mu.Lock()
	if !c.busy || event.TurnID != "" && c.turn != "" && event.TurnID != c.turn {
		c.mu.Unlock()
		s.appMu.Unlock()
		return
	}
	if task := c.taskTurn; task != nil {
		// Для конвейера этот признак нужен панели. Возобновление и сроки
		// прохода считаются отдельно от ожидания обычного разговора.
		if method == "thread/status/changed" && (event.TurnID == "" || event.TurnID == c.turn) {
			task.waitingForUser = event.Status.needsUser()
		}
		c.mu.Unlock()
		s.appMu.Unlock()
		return
	}
	waiting := method != "thread/status/changed" || event.Status.needsUser() ||
		c.waitingForUser && slices.Contains(event.Status.ActiveFlags, "waitingOnApproval")
	changed := waiting != c.waitingForUser
	c.waitingForUser = waiting
	if c.active.ID != "" && c.active.Waiting != waiting {
		c.active.Waiting = waiting
		if _, err := s.appActiveUpdate(c.sid, c.active.ID, &c.active); err != nil {
			s.logf("ожидание ответа в ходе Codex %s не записалось: %v", c.sid, err)
		}
	}
	if changed {
		s.appChatWaitUserLocked(c, waiting)
	}
	turn := c.turn
	if event.TurnID != "" {
		turn = event.TurnID
	}
	c.mu.Unlock()
	s.appMu.Unlock()
	if method == "thread/status/changed" {
		return
	}
	var questions []string
	for _, question := range event.Questions {
		if text := strings.TrimSpace(question.Text); text != "" && !question.Secret {
			questions = append(questions, text)
		}
	}
	s.appUserWaitNote(c, method, turn, event.ItemID, questions)
}

func (s *server) appUserWaitNote(c *appChat, method, turn, item string, questions []string) {
	message := "Codex ждёт ответа человека."
	if strings.HasSuffix(method, "/requestApproval") {
		message = "Codex ждёт подтверждения доступа. Нажмите «Стоп» и продолжите с доступными разрешениями либо настройте доступ штатным способом."
	} else {
		if len(questions) > 0 {
			message += "\n\n" + strings.Join(questions, "\n")
		}
		message += "\n\n" + "Нажмите «Стоп» и ответьте новой репликой. Пароли и другие секреты в чат не отправляйте."
	}
	if item == "" {
		item = method
	}
	event := appFeedEvent{Method: "devkit/chatWaitForUser", ThreadID: c.thread, TurnID: turn, Item: map[string]any{"id": item}}
	if err := s.appFeedAppend(c.sid, []reply{{Role: "note", Text: message, Time: s.now().UTC().Format(time.RFC3339), App: &event}}); err != nil {
		s.logf("запрос человека в разговоре Codex %s не записался: %v", c.sid, err)
	}
}

func (s *server) appConversationProgressLocked(c *appChat, method string, raw json.RawMessage) {
	if c.active.Attempts > 0 && c.turn != "" && s.now().Sub(c.turnAt) >= appCallCap &&
		appTaskTurnID(method, raw, c.thread) == c.turn && appTaskWorkEvent(method, raw) {
		c.active.Attempts, c.active.RetryAt, c.active.Failure = 0, 0, ""
		if _, err := s.appActiveUpdate(c.sid, c.active.ID, &c.active); err != nil {
			s.logf("счётчик восстановления хода Codex %s не сбросился: %v", c.sid, err)
		}
	}
}

type appConversationHistory struct {
	ID     string                `json:"id"`
	Status appConversationStatus `json:"status"`
	Turns  []appConversationTurn `json:"turns"`
}

type appConversationTurn struct {
	ID         string                `json:"id"`
	RootTurnID string                `json:"rootTurnId"`
	Status     string                `json:"status"`
	ItemsView  string                `json:"itemsView"`
	Items      []appConversationItem `json:"items"`
}

type appConversationItem struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	ClientID string `json:"clientId"`
	Phase    string `json:"phase"`
	Text     string `json:"text"`
}

func (turn appConversationTurn) received(id string) bool {
	return id != "" && slices.ContainsFunc(turn.Items, func(item appConversationItem) bool {
		return item.Type == "userMessage" && item.ClientID == id
	})
}

func (turn appConversationTurn) matches(marker appActiveTurn) bool {
	return turn.ID != "" && turn.ID == marker.Turn || turn.received(marker.ID)
}

func (turn appConversationTurn) final() (appConversationItem, appChatFinal) {
	for i := len(turn.Items) - 1; i >= 0; i-- {
		item := turn.Items[i]
		if item.Type != "agentMessage" {
			continue
		}
		if final, ok := appChatStructuredFinal(item.Text, item.Phase); ok {
			return item, final
		}
		if item.Phase == "final_answer" {
			return item, appChatFinal{Text: item.Text}
		}
	}
	return appConversationItem{}, appChatFinal{}
}

func (turn appConversationTurn) interrupted(marker appActiveTurn) bool {
	if turn.Status != "interrupted" && turn.Status != "inProgress" {
		return false
	}
	item, _ := turn.final()
	return item.Type == "" && (turn.matches(marker) || turn.ID != "" && turn.ID == marker.Parent)
}

func (s *server) appReadConversation(c *appChat, marker appActiveTurn) (appConversationHistory, error) {
	var result struct {
		Thread appConversationHistory `json:"thread"`
	}
	var decodeErr error
	_, err := c.proc.callResult("thread/read", map[string]any{"threadId": c.thread, "includeTurns": true}, func(raw json.RawMessage) {
		if decodeErr = json.Unmarshal(raw, &result); decodeErr != nil {
			return
		}
		if result.Thread.ID != c.thread || result.Thread.Status.Type == "" || result.Thread.Turns == nil {
			decodeErr = errors.New("клиент не подтвердил историю исходной нити Codex")
			return
		}
		if result.Thread.activeTurn(marker) {
			s.appAdoptActiveConversation(c, marker, result.Thread)
		}
	})
	if err != nil {
		return appConversationHistory{}, err
	}
	return result.Thread, decodeErr
}

func (history appConversationHistory) activeTurn(marker appActiveTurn) bool {
	if history.Status.Type != "active" || len(history.Turns) == 0 {
		return false
	}
	last := history.Turns[len(history.Turns)-1]
	return last.Status == "inProgress" && (last.matches(marker) || last.ID != "" && last.ID == marker.Parent)
}

// Привязка к живому ходу должна успеть до следующих событий клиента.
func (s *server) appAdoptActiveConversation(c *appChat, marker appActiveTurn, history appConversationHistory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy || c.starting != nil {
		return
	}
	current, err := s.appActiveRead(c.sid)
	if err != nil || current.ID != marker.ID {
		return
	}
	c.turn = history.Turns[len(history.Turns)-1].ID
	c.busy, c.turnAt, c.turnEnded = true, s.now(), make(chan struct{})
	_, final := history.Turns[len(history.Turns)-1].final()
	c.final.status = final.Status
	c.waitingForUser = history.Status.needsUser()
	c.active = current
	c.active.Turn, c.active.Waiting = c.turn, c.waitingForUser
	if _, err := s.appActiveUpdate(c.sid, c.active.ID, &c.active); err != nil {
		s.logf("состояние хода Codex %s не записалось: %v", c.sid, err)
	}
	s.appChatWaitUserLocked(c, c.waitingForUser)
}

func appRecoveryStopped(stop <-chan struct{}) bool {
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

func appConversationRecoveryBusy(err error) bool {
	return errors.Is(err, chat.ErrLocked) || errors.Is(err, errAppStarting) || errors.Is(err, errAppTurnBusy)
}

func (s *server) appConversationRecoveryKeeper(stop <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastReadError := ""
	for {
		err := s.appConversationRecoveryTick(stop)
		switch {
		case err == nil:
			lastReadError = ""
		case err.Error() != lastReadError:
			lastReadError = err.Error()
			s.logf("записи активных ходов Codex не прочитались: %v", err)
		}
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
	}
}

func (s *server) appConversationRecoveryTick(stop <-chan struct{}) error {
	entries, err := os.ReadDir(s.appActiveDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var readErrors error
	var workers sync.WaitGroup
	defer workers.Wait()
	for _, entry := range entries {
		sid, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !sessionIDRe.MatchString(sid) || entry.IsDir() {
			continue
		}
		marker, err := s.appActiveRead(sid)
		if err != nil {
			readErrors = errors.Join(readErrors, fmt.Errorf("ход %s: %w", sid, err))
			continue
		}
		if marker.ID == "" || marker.Waiting || marker.RetryAt > s.now().Unix() {
			continue
		}
		if c := s.appLive(sid); c != nil {
			s.appRetryChatWaitFinish(c, marker.ID)
			continue
		}
		workers.Go(func() {
			if appRecoveryStopped(stop) {
				return
			}
			if err := s.appRecoverConversation(sid, stop); err != nil && !appConversationRecoveryBusy(err) && !errors.Is(err, errAppConversationSuperseded) {
				s.logf("ход Codex %s не восстановился: %v", sid, err)
			}
		})
	}
	return readErrors
}

func (s *server) appRecoverConversation(sid string, stop <-chan struct{}) (err error) {
	launch, err := s.appTaskLaunchLock(sid)
	if err != nil {
		return err
	}
	defer launch.Close()
	marker, err := s.appActiveRead(sid)
	if err != nil || marker.ID == "" || marker.Waiting || marker.RetryAt > s.now().Unix() || s.appLive(sid) != nil {
		return err
	}
	previous := marker
	marker.Attempts = min(marker.Attempts+1, appConversationRecoveryLimit)
	delay := time.Second << marker.Attempts
	if marker.Attempts == appConversationRecoveryLimit {
		delay = 5 * time.Minute
	}
	marker.RetryAt = s.now().Add(delay).Unix()
	saved, err := s.appActiveUpdate(sid, marker.ID, &marker)
	if err != nil || !saved {
		return err
	}
	defer func() {
		switch {
		case appRecoveryStopped(stop), appConversationRecoveryBusy(err):
			marker = previous
			marker.RetryAt = s.now().Add(time.Second).Unix()
		case err != nil && !errors.Is(err, errAppConversationSuperseded):
			marker.Failure = err.Error()
			if marker.Attempts == appConversationRecoveryLimit {
				note := reply{Role: "note", Text: "Восстановление хода Codex отложено: " + marker.Failure + ". Следующая проверка через пять минут.", Fail: true, Time: s.now().UTC().Format(time.RFC3339),
					App: &appFeedEvent{Method: "devkit/chatRecovery", Item: map[string]any{"id": marker.ID}}}
				if noteErr := s.appFeedAppend(sid, []reply{note}); noteErr != nil {
					s.logf("ошибка восстановления разговора %s не записалась: %v", sid, noteErr)
				}
			}
		default:
			return
		}
		if _, saveErr := s.appActiveUpdate(sid, marker.ID, &marker); saveErr != nil {
			s.logf("исход попытки восстановления Codex %s не записался: %v", sid, saveErr)
		}
	}()
	clear := func() error {
		_, err := s.appActiveUpdate(sid, marker.ID, nil)
		return err
	}
	st, err := s.appTaskRecoveryStore(sid)
	if err != nil {
		return err
	}
	if st.Protocol != taskhead.CodexAppProtocol || st.Archived || st.Thread != marker.Thread || st.TaskRun || s.appTaskFind(sid, "", "") != nil {
		return clear()
	}
	p, ok := s.projectByName(st.Project)
	if !ok {
		return errors.New("проект исходного разговора недоступен. Восстановите его в дашборде")
	}
	if st.appTaskRecorded() {
		owned, err := s.appTaskContinuation(p, sid, &st)
		if err != nil {
			return err
		}
		if owned {
			return clear()
		}
	}
	if s.appChatNeedsUser(sid) {
		return clear()
	}
	if s.appLive(sid) != nil {
		return nil
	}
	model := st.appModel()
	h := s.chatHarnessOf(model, st.Harness)
	if h == nil || h.Protocol != taskhead.CodexAppProtocol || st.Harness != "" && h.Name != st.Harness {
		return errors.New("подписка исходной нити Codex недоступна. Восстановите её в дашборде")
	}
	dir := chatTree(p.Path, st.Task)
	if st.GroomTree != "" {
		dir = st.GroomTree
	}
	c, err := s.appSpawn(sid, h, model, dir, p.Name, marker.Thread, stop)
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			s.appDropIdleRecovery(c, nil)
		}
	}()
	c.setEffort(st.CxEffort)
	history, err := s.appReadConversation(c, marker)
	if err != nil {
		return err
	}
	if history.Status.Type == "active" {
		keep = true
		if history.activeTurn(marker) {
			return nil
		}
		if history.Status.needsUser() {
			marker.Waiting = true
			_, err := s.appActiveUpdate(sid, marker.ID, &marker)
			return err
		}
		return clear()
	}
	if history.Status.Type != "idle" {
		return fmt.Errorf("нить Codex имеет состояние %s", history.Status.Type)
	}
	if len(history.Turns) == 0 {
		return errors.New("история исходной нити пока пуста")
	}
	last := history.Turns[len(history.Turns)-1]
	if last.ItemsView != "" && last.ItemsView != "full" {
		return errors.New("клиент не подтвердил полную запись последнего хода Codex")
	}
	if last.matches(marker) {
		item, final := last.final()
		if last.Status != "inProgress" && (item.Type != "" || last.Status != "interrupted") {
			err := s.appRestoreConversationFinal(c, marker, last, item, final)
			keep = err == nil
			return err
		}
	}
	if !last.interrupted(marker) {
		return clear()
	}
	if appRecoveryStopped(stop) {
		return nil
	}
	if s.appChatNeedsUser(sid) {
		return clear()
	}
	c.mu.Lock()
	start, err := c.beginTurnLocked(s.now(), nil)
	if err == nil {
		// Запоздавший конец прежнего хода не должен погасить продолжение.
		start.recoverFrom, start.previous, c.previousTurn = marker, last.ID, last.ID
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	params := s.appConversationTurnParams(c, "Продолжи работу по предыдущему поручению с места прерванного хода. Сначала проверь, что уже сделано и чем закончились начатые операции.")
	params["turnTrigger"] = "devkit-chat-recovery"
	params["parentTurnId"] = last.ID
	if last.RootTurnID != "" {
		params["rootTurnId"] = last.RootTurnID
	}
	turn, err := s.appRequestTurn(c, start, params, nil)
	if turn == "" && err == nil {
		c.mu.Lock()
		if c.turn == "" && c.starting == nil {
			c.endTurnLocked()
		}
		c.mu.Unlock()
		return errors.New("Codex не подтвердил ID продолжения")
	}
	if err == nil {
		keep = true
		s.logf("ход Codex %s продолжен в нити %s", sid, c.thread)
	}
	return err
}

func (s *server) appRestoreConversationFinal(c *appChat, marker appActiveTurn, turn appConversationTurn, item appConversationItem, final appChatFinal) error {
	// Сначала возвращаем текст в ленту. Идентификатор совпадает с
	// item/completed и не позволяет записать уже показанный ответ дважды.
	if item.ID != "" && strings.TrimSpace(final.Text) != "" {
		event := appFeedEvent{Method: "item/completed", ThreadID: c.thread, TurnID: turn.ID,
			Item: map[string]any{"id": item.ID, "type": item.Type, "phase": item.Phase, "text": final.Text}}
		if err := s.appFeedAppend(c.sid, []reply{{Role: "assistant", Text: final.Text,
			Time: s.now().UTC().Format(time.RFC3339), App: &event}}); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	current, err := s.appActiveRead(c.sid)
	if err != nil || current.ID != marker.ID || c.busy || c.retired || c.starting != nil || c.stopWait {
		return err
	}
	waiting := final.Status == appChatWaitStatus && (turn.Status == "completed" || turn.Status == "interrupted")
	c.active = current
	c.turn = turn.ID
	if !s.appChatWaitFinishLocked(c, appChatWaitFinish{turn: turn.ID, waiting: waiting}) {
		return errors.New("исход ожидания по истории Codex не записался")
	}
	if _, err := s.appActiveUpdate(c.sid, marker.ID, nil); err != nil {
		return err
	}
	c.active = appActiveTurn{}
	return nil
}

func (s *server) appDropIdleRecovery(c *appChat, start *appTurnStart) {
	s.appMu.Lock()
	c.mu.Lock()
	drop := s.appChats[c.sid] == c && !c.busy && c.starting == start
	if drop {
		c.retired = true
		delete(s.appChats, c.sid)
	}
	c.mu.Unlock()
	s.appMu.Unlock()
	if drop {
		c.proc.kill()
	}
}
