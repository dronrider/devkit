package main

import (
	"fmt"
	"os"
	"syscall"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/tasklink"
)

func codexRecover(start, from, task string, engine continuation.Engine) (string, error) {
	if _, err := plans.TaskPath(task); err != nil {
		return "", err
	}
	chat, err := tasklink.Canonical(plans.BoardRoot(start))
	if err != nil {
		return "", err
	}
	clone, err := tasklink.Canonical(plans.BoardRoot(from))
	if err != nil {
		return "", err
	}
	if chat == clone {
		return "", fmt.Errorf("укажите отдельную рабочую копию %s", task)
	}
	return attachCodexFrom(chat, "bind", task, clone, false, engine)
}

func recoverOwner(engine continuation.Engine, a, b, id, session string) error {
	path, err := codexSessionPath(b, session)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); err != nil {
		return fmt.Errorf("сверьте запуск %s и исходный чат в %s: %w", id, b, err)
	}
	lock, err := openCodexLock(path, syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return fmt.Errorf("сверьте запись хода в %s и повторите восстановление после завершения записи: %w", b, err)
	}
	defer lock.Close()
	saved, err := readCodexSession(path)
	if err != nil {
		return fmt.Errorf("не удалось прочитать запись хода %s в %s: %w", id, b, err)
	}
	if saved.Turn == "" || saved.Task != id || saved.Binding == nil {
		return fmt.Errorf("нет подтверждения запуска %s в том же чате. Сверьте agentctl -C %q codex status %s и старую запись хода", id, b, id)
	}
	return engine.Recover(a, b, id, codexRequest(session, "status", nil).Source, *saved.Binding)
}
