package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/dronrider/devkit/internal/plannext"
)

func splitPlanCommand(args []string) ([]string, []string) {
	for i, arg := range args {
		if arg == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

func planNext(start, id string, asJSON bool) (string, error) {
	root, err := findRoot(start)
	if err != nil {
		return "", err
	}
	decision, err := plannext.Decide(root, id)
	if err != nil {
		return "", err
	}
	if !asJSON {
		return decision.Text(), nil
	}
	data, err := json.Marshal(decision)
	return string(data), err
}

func planRecord(start, id string, result plannext.Result) (string, error) {
	root, err := findRoot(start)
	if err != nil {
		return "", err
	}
	if err := plannext.Record(root, id, result); err != nil {
		return "", err
	}
	if err := plannext.FollowChat(root, id); err != nil {
		fmt.Fprintln(os.Stderr, "Не удалось связать кольцо с задачей:", err)
	}
	return planNext(start, id, false)
}

func planTest(start, id, key string, command []string, stdout, stderr io.Writer) (string, error) {
	root, err := findRoot(start)
	if err != nil {
		return "", err
	}
	if err := plannext.RunTests(root, id, key, command, stdout, stderr); err != nil {
		return "", err
	}
	return planNext(start, id, false)
}

func savedStepNote(root, id, key string) (string, error) {
	ok, why, err := plannext.CheckStep(root, id, key)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("этап [%s] не подтверждён: %s (agentctl plan next %s)", key, why, id)
	}
	return why, nil
}
