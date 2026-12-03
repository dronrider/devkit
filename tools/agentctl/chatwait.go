package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/chatwait"
)

var chatWaitProcess = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

func chatWaitRun(args []string, env func(string) string, now time.Time) (string, error) {
	usage := errors.New("жду chat-wait arm <срок> [<билет>] [--command <ID процесса>], chat-wait signal <билет> или chat-wait clear")
	if len(args) == 0 {
		return "", usage
	}
	if args[0] == "signal" {
		if len(args) != 2 {
			return "", usage
		}
		home := env("HOME")
		if configured := strings.TrimSpace(env("DEVKIT_DASH_HOME")); configured != "" {
			home = configured
		}
		root := chatwait.Root(home)
		if local, err := chatwait.Parse(env(chatwait.Env)); err == nil {
			root = local.Root
		} else if home == "" {
			return "", errors.New("для доставки сигнала нужен домашний каталог дашборда")
		}
		if err := chatwait.Signal(root, args[1]); err != nil {
			return "", err
		}
		return "сигнал проверки принят", nil
	}
	local, err := chatwait.Parse(env(chatwait.Env))
	if err != nil {
		return "", err
	}
	thread := env("CODEX_THREAD_ID")
	switch args[0] {
	case "arm":
		if len(args) < 2 {
			return "", usage
		}
		span, err := time.ParseDuration(args[1])
		if err != nil {
			return "", fmt.Errorf("срок проверки не разобран: жду 45s или 2m")
		}
		var ticket, process string
		pos := args[2:]
		if len(pos) > 0 && !strings.HasPrefix(pos[0], "--") {
			ticket, pos = pos[0], pos[1:]
		}
		if len(pos) == 2 && pos[0] == "--command" && chatWaitProcess.MatchString(pos[1]) {
			process, pos = pos[1], pos[2:]
		}
		if len(pos) != 0 {
			return "", usage
		}
		return local.Arm(thread, process, ticket, now, span)
	case "clear":
		if len(args) != 1 {
			return "", usage
		}
		if err := local.Clear(thread); err != nil {
			return "", err
		}
		return "таймер снят", nil
	}
	return "", usage
}
