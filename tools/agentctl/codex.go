package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/taskhead"
)

type codexInput struct {
	Event   string `json:"hook_event_name"`
	Source  string `json:"source"`
	Cwd     string `json:"cwd"`
	Session string `json:"session_id"`
	Turn    string `json:"turn_id"`
	Prompt  string `json:"prompt"`
	Last    string `json:"last_assistant_message"`
}

type codexSession struct {
	Task            string                `json:"task,omitempty"`
	Client          int                   `json:"client_pid,omitempty"`
	Turn            string                `json:"turn,omitempty"`
	Binding         *continuation.Binding `json:"binding,omitempty"`
	Question        string                `json:"question,omitempty"`
	PublicationCode string                `json:"publication_code,omitempty"`
	Shown           string                `json:"shown,omitempty"`
}

type codexOutput struct {
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Message  string `json:"systemMessage,omitempty"`
}

var codexID = regexp.MustCompile(`^[a-fA-F0-9]{8}(-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)

func codexSessionPath(root, session string) (string, error) {
	if !codexID.MatchString(session) {
		return "", fmt.Errorf("нужен идентификатор корневой сессии Codex")
	}
	dir, err := drafttx.ServiceDir(plans.BoardRoot(root))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "codex", session+".json"), nil
}

func readCodexSession(path string) (codexSession, error) {
	var session codexSession
	raw, err := os.ReadFile(path)
	if err != nil {
		return session, err
	}
	err = json.Unmarshal(raw, &session)
	return session, err
}

func (session codexSession) save(path string) error {
	raw, err := json.Marshal(session)
	if err != nil {
		return err
	}
	return drafttx.WriteLocal(path, raw)
}

func codexRequest(id, op string, claim *continuation.Binding) continuation.Request {
	return continuation.Request{
		Version: 1, Op: op, Binding: claim,
		Source: continuation.Source{Adapter: "codex", Mode: "standalone", SessionID: id},
	}
}

func cmdCodex(start string, args []string, in io.Reader) (string, error) {
	if len(args) == 1 && args[0] == "hook" {
		var input codexInput
		if err := json.NewDecoder(io.LimitReader(in, 256*1024)).Decode(&input); err != nil {
			return "{}", nil
		}
		answer, err := codexHook(input)
		if err != nil {
			answer = codexOutput{Message: "Devkit: " + err.Error() + ". Сохранённый план можно продолжить из исходного чата."}
		}
		raw, err := json.Marshal(answer)
		return string(raw), err
	}
	if len(args) != 2 || args[0] != "bind" && args[0] != "resume" && args[0] != "status" {
		return "", fmt.Errorf("ожидалось codex bind|resume|status <ID> или codex hook")
	}
	msg, err := codexAttach(start, args[0], strings.ToUpper(args[1]))
	if errors.Is(err, os.ErrPermission) {
		err = fmt.Errorf("Codex не смог записать служебное состояние Git. Если действие согласовано, разрешите именно этот вызов в Codex и повторите: %w", err)
	}
	return msg, err
}

func codexAttach(start, op, task string) (string, error) {
	root, err := findRoot(start)
	if err != nil {
		return "", err
	}
	id := os.Getenv("CODEX_THREAD_ID")
	if os.Getenv("DEVKIT_RUN_DEPTH") != "" || os.Getenv("DEVKIT_TASK_HEAD_SESSION") != "" {
		return "", fmt.Errorf("подключение доступно из самостоятельного корневого чата Codex")
	}
	path, err := codexSessionPath(root, id)
	if err != nil {
		return "", err
	}
	session, err := readCodexSession(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && session.Turn == "" {
		return "", fmt.Errorf("нет отметки корневого хода Codex: проверьте /hooks и откройте или восстановите чат")
	}
	if err != nil {
		return "", err
	}
	if op != "status" && session.Task != "" && session.Task != task {
		res, err := continuationEngine().Handle(root, session.Task, codexRequest(id, "status", nil))
		if err != nil {
			return "", err
		}
		if res.Outcome != "done" && res.Outcome != "stopped" && res.Outcome != "ignored" {
			return "", fmt.Errorf("у чата уже есть активная задача %s", session.Task)
		}
	}
	res, err := continuationEngine().Handle(root, task, codexRequest(id, op, nil))
	if err != nil {
		return "", err
	}
	if op != "status" && res.Binding != nil && res.Outcome != "ignored" {
		session.Task, session.Binding, session.Question, session.Shown, session.PublicationCode = task, res.Binding, "", "", ""
		if err := session.save(path); err != nil {
			return "", err
		}
	}
	answer := strings.TrimSpace(strings.Join([]string{res.Stage, res.Reason, res.Resume}, " "))
	if res.Assignment != nil {
		answer += "\n" + res.Assignment.Instruction
	}
	return answer, nil
}

func codexHook(input codexInput) (codexOutput, error) {
	var empty codexOutput
	if !codexID.MatchString(input.Session) || !filepath.IsAbs(input.Cwd) {
		return empty, nil
	}
	root, err := findRoot(input.Cwd)
	if err != nil {
		return empty, nil
	}
	path, err := codexSessionPath(root, input.Session)
	if err != nil {
		return empty, err
	}
	session, err := readCodexSession(path)
	if errors.Is(err, os.ErrNotExist) {
		if input.Event == "SessionStart" {
			ok, err := continuationEngine().Supported(root, codexRequest(input.Session, "status", nil).Source)
			if ok && err == nil {
				session.Client = codexClientPID(root)
				return empty, session.save(path)
			}
		}
		return empty, nil
	}
	if err != nil {
		return empty, err
	}

	if input.Event == "SessionStart" && input.Source == "resume" {
		return empty, restoreCodexSession(root, path, session, input.Session)
	}
	if session.Client != 0 && codexClientPID(root) != session.Client {
		return empty, nil
	}
	if input.Event != "Interrupt" {
		ok, err := continuationEngine().Supported(root, codexRequest(input.Session, "status", nil).Source)
		if err != nil || !ok {
			return empty, err
		}
	}
	if input.Event == "UserPromptSubmit" && input.Turn != "" && input.Turn != session.Turn {
		session.Turn = input.Turn
		if session.Binding != nil && session.Question != "" && strings.TrimSpace(input.Prompt) != "" {
			current, err := continuationEngine().Handle(root, session.Task, codexRequest(input.Session, "status", nil))
			if err != nil {
				return empty, err
			}
			deliver, repeatQuestion := codexReplyDisposition(session, current, input.Prompt)
			if repeatQuestion {
				// Stop may not have displayed the previous question.
				session.Shown = ""
			}
			if deliver {
				req := codexRequest(input.Session, "event", session.Binding)
				req.Event = &continuation.Event{
					Kind: "reply", ID: "codex-reply-" + input.Turn, MessageID: input.Turn,
					QuestionID: session.Question, Text: input.Prompt,
				}
				if _, err := continuationEngine().Handle(root, session.Task, req); err != nil {
					return empty, err
				}
			}
		}
		return empty, session.save(path)
	}
	if input.Turn == "" || input.Turn != session.Turn || session.Binding == nil || session.Task == "" {
		return empty, nil
	}
	switch input.Event {
	case "Interrupt":
		_, err := continuationEngine().Handle(root, session.Task, codexRequest(input.Session, "stop", session.Binding))
		return empty, err
	case "Stop":
		return codexStop(root, path, session, input)
	}
	return empty, nil
}

// SessionStart does not expose the client PID in Codex 0.180. The host
// process is an ancestor of its command hook (which may run through a shell).
func codexClientPID(root string) int {
	for pid, depth := os.Getppid(), 0; pid > 1 && depth < 10; depth++ {
		cmd := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "ppid=", "-o", "comm=")
		cmd.Dir = root
		data, err := cmd.Output()
		if err != nil {
			break
		}
		parent, command, ok := strings.Cut(strings.TrimSpace(string(data)), " ")
		if !ok {
			break
		}
		if filepath.Base(strings.TrimSpace(command)) == "codex" {
			return pid
		}
		pid, _ = strconv.Atoi(parent)
	}
	return 0
}

func restoreCodexSession(root, path string, session codexSession, id string) error {
	client := codexClientPID(root)
	if client == 0 || session.Client != 0 && taskhead.Alive(session.Client) {
		return nil
	}
	if session.Client != 0 && session.Binding != nil && session.Turn != "" {
		req := codexRequest(id, "event", session.Binding)
		req.Event = &continuation.Event{Kind: "codex_recover", ID: "codex-recover-" + session.Turn, TurnID: session.Turn}
		if _, err := continuationEngine().Handle(root, session.Task, req); err != nil {
			return err
		}
	}
	session.Client = client
	return session.save(path)
}

func codexStop(root, path string, session codexSession, input codexInput) (codexOutput, error) {
	req := codexRequest(input.Session, "event", session.Binding)
	req.Event = &continuation.Event{Kind: "codex_stop", ID: "codex-stop-" + input.Turn, TurnID: input.Turn}
	liveDeadline := time.Now().Add(40 * time.Minute)
	unverifiedDeadline := time.Now().Add(90 * time.Second)
	for {
		res, err := continuationEngine().Handle(root, session.Task, req)
		if err != nil {
			return codexOutput{}, err
		}
		if res.Outcome == "wait" && res.WaitID != "" && (res.ReasonCode == "worker_running" || res.ReasonCode == "step_running" || res.ReasonCode == "worker_unverified") {
			deadline := unverifiedDeadline
			if res.ReasonCode == "worker_running" {
				deadline = liveDeadline
			}
			if time.Now().Before(deadline) {
				current, err := readCodexSession(path)
				if err != nil || current.Turn != input.Turn {
					return codexOutput{}, err
				}
				time.Sleep(2 * time.Second)
				continue
			}
			end := codexRequest(input.Session, "event", session.Binding)
			end.Event = &continuation.Event{Kind: "turn_end", ID: "codex-wait-expired-" + input.Turn, TurnID: input.Turn}
			if res.Delivery != nil {
				end.Event.AssignmentID, end.Event.Attempt = res.Delivery.AssignmentID, res.Delivery.Attempt
			}
			if _, err := continuationEngine().Handle(root, session.Task, end); err != nil {
				return codexOutput{}, err
			}
			res.Resume += " Если клиент уже завершил ход, продолжите задачу в исходном чате."
		}
		switch res.Outcome {
		case "dispatch":
			if res.Assignment != nil {
				return codexOutput{Decision: "block", Reason: res.Assignment.Instruction}, nil
			}
		case "question":
			display, changed := codexQuestion(&session, res, input.Last)
			if changed {
				if err := session.save(path); err != nil {
					return codexOutput{}, err
				}
			}
			return display, nil
		case "wait", "stopped":
			return codexOutput{Message: strings.TrimSpace(session.Task + " " + res.Stage + ": " + res.Reason + " " + res.Resume)}, nil
		}
		return codexOutput{}, nil
	}
}

func codexReplyDisposition(session codexSession, current continuation.Response, text string) (deliver, repeatQuestion bool) {
	if current.Outcome != "question" || current.Question == nil || current.Question.ID != session.Question {
		return false, false
	}
	if current.Question.Kind != "publication" {
		return true, false
	}
	_, code := publication.AddressedReply(text)
	if code == "" || code != session.PublicationCode {
		return false, true
	}
	return true, false
}

func codexQuestion(session *codexSession, res continuation.Response, last string) (codexOutput, bool) {
	key, text, id := res.Stage+"/"+res.ReasonCode, res.Reason, ""
	if res.Question != nil {
		if res.Question.ID != "" {
			id, key = res.Question.ID, res.Question.ID
		}
		if res.Question.Text != "" {
			text = res.Question.Text
		}
	}
	if res.Question != nil && res.Question.Kind == "publication" && id != "" {
		if session.Question != id || session.PublicationCode == "" {
			session.PublicationCode = rand.Text()[:12]
		} else if session.Shown == key {
			return codexOutput{}, false
		}
		session.Shown, session.Question = key, id
		code := session.PublicationCode
		return codexOutput{Message: text + "\nОтветьте «да " + code + "» или «нет " + code + "» в этом чате."}, true
	}
	if session.Shown == key {
		return codexOutput{}, false
	}
	session.Shown, session.Question, session.PublicationCode = key, id, ""
	if text != "" && strings.Contains(last, text) {
		return codexOutput{}, true
	}
	return codexOutput{Message: strings.TrimSpace(text + "\n" + res.Resume)}, true
}
