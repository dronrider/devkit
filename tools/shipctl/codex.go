package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/stage"
)

func bindCodexStart(root, id string) (string, error) {
	if os.Getenv("CODEX_THREAD_ID") == "" || os.Getenv("DEVKIT_RUN_DEPTH") != "" ||
		os.Getenv("DEVKIT_TASK_HEAD_SESSION") != "" {
		return "", nil
	}
	id = strings.ToUpper(id)
	if err := plannext.FollowChat(root, id); err != nil {
		fmt.Fprintln(os.Stderr, "Не удалось связать кольцо с задачей:", err)
	}
	client := os.Getenv("CODEX_THREAD_ID")
	cmd := exec.Command("agentctl", "-C", root, "codex", "bind", id, "--json")
	raw, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
			err = fmt.Errorf("%s", strings.TrimSpace(string(exit.Stderr)))
		}
	} else {
		var receipt continuation.CodexReceipt
		if err = json.Unmarshal(raw, &receipt); err == nil {
			err = verifyCodexStart(root, id, client, receipt)
		}
		if err == nil {
			return fmt.Sprintf("\nПродолжение Codex подтверждено. %s, чат %s, проект %s, запуск %s. %s", id, client, receipt.Binding.ProjectID, receipt.Binding.RunID, receipt.Message), nil
		}
	}
	return "", fmt.Errorf("план %s сохранён, продолжение Codex не подтверждено. %w. Сверьте agentctl plan next %s и владельца. В исходном чате после проверки /hooks и новой реплики выполните agentctl codex bind %s. Повторный start не нужен", id, err, id, id)
}

func verifyCodexStart(root, id, client string, receipt continuation.CodexReceipt) error {
	if receipt.Task != id || receipt.Session != client || !receipt.Confirmed() {
		return fmt.Errorf("agentctl не подтвердил привязку текущего хода")
	}
	engine := continuation.Engine{Home: stage.Home()}
	current, err := engine.Handle(root, id, continuation.Request{
		Version: 1, Op: "status", Source: continuation.Source{Adapter: "codex", Mode: "standalone", SessionID: client},
	})
	if err != nil {
		return err
	}
	if !current.CodexBound() || *current.Binding != receipt.Binding {
		return fmt.Errorf("запуск и владелец задачи не подтверждены. %s", current.Reason)
	}
	return nil
}
