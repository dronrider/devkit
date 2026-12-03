package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

type appFinishReceiptMismatch struct {
	keepOpen bool
	final    *appChatFinal
}

func (e *appFinishReceiptMismatch) Error() string {
	return fmt.Sprintf("квитанция test/finish расходится с запросом: keepOpen=%t, финал %+v", e.keepOpen, e.final)
}

func appFinishWithReceipt(c *appChat, final appChatFinal) error {
	data, err := c.proc.call("test/finish", map[string]any{"keepOpen": true, "final": final})
	if err != nil {
		return err
	}
	var receipt struct {
		KeepOpen bool          `json:"keepOpen"`
		Final    *appChatFinal `json:"final"`
	}
	if err := json.Unmarshal(data, &receipt); err != nil {
		return fmt.Errorf("прочитать квитанцию test/finish: %w", err)
	}
	if !receipt.KeepOpen || receipt.Final == nil || *receipt.Final != final {
		return &appFinishReceiptMismatch{keepOpen: receipt.KeepOpen, final: receipt.Final}
	}
	return nil
}

func TestAppFinishReceipt(t *testing.T) {
	for _, test := range []struct {
		name      string
		mode      string
		replyText string
	}{
		{name: "processed final"},
		{name: "different final in reply", mode: "wrong-finish-receipt", replyText: "Чужой ответ."},
	} {
		t.Run(test.name, func(t *testing.T) {
			cmd := exec.Command("python3", "-u", "-c", appClientPy)
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"PYTHONUTF8=1", "PYTHONNOUSERSITE=1"}
			if err := os.WriteFile(filepath.Join(cmd.Dir, "fake-app-mode"), []byte(test.mode), 0600); err != nil {
				t.Fatal(err)
			}
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { input.Close() })
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { output.Close() })
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			proc := &appServer{cmd: cmd, in: input, pending: make(map[int64]appRequest), dead: make(chan struct{})}
			go proc.readOut(output)
			t.Cleanup(func() {
				input.Close()
				select {
				case <-proc.dead:
				case <-time.After(5 * time.Second):
					cmd.Process.Kill()
					t.Error("дочерний процесс не закончил чтение после закрытия stdin")
				}
				if err := cmd.Wait(); err != nil {
					t.Errorf("дочерний процесс: %v", err)
				}
			})
			chat := &appChat{proc: proc}
			final := appChatFinal{Status: appChatWaitStatus, Text: "Проверка ещё идёт."}
			if test.replyText == "" {
				appFinishWithWait(t, chat)
			} else {
				err := appFinishWithReceipt(chat, final)
				var mismatch *appFinishReceiptMismatch
				reply := appChatFinal{Status: final.Status, Text: test.replyText}
				if !errors.As(err, &mismatch) || !mismatch.keepOpen || mismatch.final == nil || *mismatch.final != reply {
					t.Fatalf("квитанция дочернего процесса: получено %v, ожидался финал %+v", err, reply)
				}
			}
			var history []appConversationTurn
			raw, err := os.ReadFile(filepath.Join(cmd.Dir, "fake-app-history"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &history); err != nil {
				t.Fatal(err)
			}
			if len(history) != 1 {
				t.Fatalf("число сохранённых ходов: %d", len(history))
			}
			if _, stored := history[0].final(); stored != final {
				t.Fatalf("получатель записал %+v, ожидался %+v", stored, final)
			}
		})
	}
}
