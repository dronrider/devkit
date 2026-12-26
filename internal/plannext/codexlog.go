package plannext

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Codex пишет происхождение потока в session_meta, а окончательный ответ
// в task_complete. Текст сообщений и вывод команд подтверждением не служат.
type codexEvent struct {
	Type    string `json:"type"`
	Payload struct {
		ID     string          `json:"id"`
		Fork   string          `json:"forked_from_id"`
		Source json.RawMessage `json:"source"`
		Type   string          `json:"type"`
		Turn   string          `json:"turn_id"`
		Answer string          `json:"last_agent_message"`
		Model  string          `json:"model"`
	} `json:"payload"`
}

type codexTurn struct {
	ID, Model, Answer string
}

var threadID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func hasCodexThread() bool { return threadID.MatchString(os.Getenv("CODEX_THREAD_ID")) }

func readTurn(thread string, a *assignment) (codexTurn, error) {
	var turn codexTurn
	if !threadID.MatchString(thread) || thread == a.Parent {
		return turn, fmt.Errorf("нужен отдельный поток Codex")
	}
	home := codexHome()
	if home != a.Profile {
		return turn, fmt.Errorf("профиль Codex изменился с %q на %q. Вернитесь к профилю выдавшего поручение чата", a.Profile, home)
	}
	files, err := filepath.Glob(filepath.Join(home, "sessions", "????", "??", "??", "rollout-*-"+thread+".jsonl"))
	if err != nil {
		return turn, fmt.Errorf("найти журнал потока %s: %w", thread, err)
	}
	if len(files) != 1 {
		return turn, fmt.Errorf("нет однозначного журнала потока %s в профиле Codex", thread)
	}
	file, err := os.Open(files[0])
	if err != nil {
		return turn, err
	}
	defer file.Close()
	rows := bufio.NewScanner(file)
	rows.Buffer(nil, 16<<20)
	if !rows.Scan() {
		if err := rows.Err(); err != nil {
			return turn, fmt.Errorf("прочитать заголовок журнала Codex: %w", err)
		}
		return turn, fmt.Errorf("нет заголовка журнала Codex")
	}
	var meta codexEvent
	if err := json.Unmarshal(rows.Bytes(), &meta); err != nil {
		return turn, fmt.Errorf("разобрать заголовок журнала Codex: %w", err)
	}
	var source struct {
		Subagent struct {
			Spawn struct {
				Parent string `json:"parent_thread_id"`
				Path   string `json:"agent_path"`
			} `json:"thread_spawn"`
		} `json:"subagent"`
	}
	if meta.Type != "session_meta" || meta.Payload.ID != thread || meta.Payload.Fork != "" ||
		len(meta.Payload.Source) == 0 || meta.Payload.Source[0] != '{' {
		return turn, fmt.Errorf("поток не соответствует назначению %s в родительском чате", a.Work)
	}
	if err := json.Unmarshal(meta.Payload.Source, &source); err != nil {
		return turn, fmt.Errorf("разобрать происхождение потока %s: %w", thread, err)
	}
	if source.Subagent.Spawn.Parent != a.Parent ||
		filepath.Base(source.Subagent.Spawn.Path) != a.Work {
		return turn, fmt.Errorf("поток не соответствует назначению %s в родительском чате", a.Work)
	}
	for rows.Scan() {
		var e codexEvent
		if err := json.Unmarshal(rows.Bytes(), &e); err != nil {
			return turn, fmt.Errorf("неполное событие Codex: %w", err)
		}
		p := e.Payload
		switch e.Type {
		case "turn_context":
			if turn.ID != "" && p.Turn == turn.ID && p.Model != "" {
				turn.Model = p.Model
			}
		case "event_msg":
			switch p.Type {
			case "task_started":
				if p.Turn == "" || turn.ID != "" {
					return turn, fmt.Errorf("нужен первый ход нового исполнителя")
				}
				turn.ID = p.Turn
			case "turn_aborted", "task_aborted":
				return turn, fmt.Errorf("исполнитель прервал работу")
			case "task_complete":
				if turn.ID == "" || p.Turn != turn.ID || strings.TrimSpace(p.Answer) == "" || turn.Answer != "" {
					return turn, fmt.Errorf("нет однозначного ответа исполнителя")
				}
				turn.Answer = p.Answer
			}
		}
	}
	if err := rows.Err(); err != nil {
		return turn, err
	}
	if turn.ID == "" {
		return turn, fmt.Errorf("нет начала хода исполнителя")
	}
	return turn, nil
}

func codexHome() string {
	if home := os.Getenv("CODEX_HOME"); home != "" {
		return filepath.Clean(home)
	}
	return filepath.Join(os.Getenv("HOME"), ".codex")
}

func (a *assignment) finish() error {
	turn, err := readTurn(a.Child, a)
	if err != nil {
		return err
	}
	if turn.ID != a.Turn || turn.Answer != a.workerReply.response(a.Work) {
		return fmt.Errorf("нет завершения назначенного хода с ответом исполнителя, дождитесь конца работы")
	}
	a.End = time.Now()
	a.Model = turn.Model
	return nil
}
