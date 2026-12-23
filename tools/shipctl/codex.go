package main

import (
	"os"
	"os/exec"
	"strings"
)

func bindCodexStart(root, id string) string {
	if os.Getenv("CODEX_THREAD_ID") == "" || os.Getenv("DEVKIT_RUN_DEPTH") != "" ||
		os.Getenv("DEVKIT_TASK_HEAD_SESSION") != "" {
		return ""
	}
	output, err := exec.Command("agentctl", "-C", root, "codex", "bind", id).CombinedOutput()
	message := strings.TrimSpace(string(output))
	if err != nil {
		if message == "" {
			message = err.Error()
		}
		return "\nПродолжение Codex: " + message + ". План задачи сохранён."
	}
	return "\nПродолжение Codex: " + message
}
