package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/dronrider/devkit/internal/frame"
)

func cmdReviewWork(args []string, dir string) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("review-work init|assign|prompt|relay|finish|accept|resolve|cancel|resume|refresh|seal")
	}
	command := args[0]
	fs := flag.NewFlagSet("review-work "+command, flag.ExitOnError)
	start := fs.String("C", dir, "дерево задачи")
	owner := fs.String("owner", "", "ответственный за ревью")
	base := fs.String("base", "", "база всей правки")
	plan := fs.String("plan", "", "файл плана JSON")
	worker := fs.String("worker", "", "исполнитель поручения")
	reason := fs.String("reason", "", "причина возврата, отмены или разрешения противоречия")
	recheck := fs.String("recheck", "", "основание независимой перепроверки")
	item := fs.Int("item", 0, "номер пункта в follow_ups")
	var includes []string
	fs.Func("include", "инструкция Markdown относительно дерева, для prompt или relay", func(path string) error { includes = append(includes, path); return nil })
	var sources []string
	fs.Func("source", "проверенный источник решения", func(value string) error {
		sources = append(sources, value)
		return nil
	})
	pos := frame.ParseArgs(fs, args[1:])
	count := 1
	if command == "assign" {
		count = 2
	}
	if err := frame.NeedArgs(pos, count, count, "review-work "+command+" <ID|файл поручения> [<цель>]"); err != nil {
		return "", err
	}
	if os.Getenv(reviewAssignmentEnv) != "" {
		return "", fmt.Errorf("поручение помощника ведёт ответственный за ревью")
	}
	switch command {
	case "prompt", "relay":
		s, job, err := openReviewAssignment(pos[0])
		if err != nil {
			return "", err
		}
		if command == "relay" {
			return s.relay(job, *owner, includes, os.Stdin, os.Stderr)
		}
		packet, err := instructionPacket(s.tree, includes)
		if err != nil {
			return "", err
		}
		prompt, err := s.prepare(job, true)
		if err != nil {
			return "", err
		}
		return prompt + packet, nil
	case "finish", "accept", "cancel":
		return reviewWorkAssignmentCommand(command, pos[0], *owner, *reason)
	case "resolve":
		s, job, err := openReviewAssignment(pos[0])
		if err != nil {
			return "", err
		}
		return "Решение ведущего сохранено", s.resolve(job, *owner, *item, sources, *reason)
	case "init", "assign", "resume", "refresh", "seal":
	default:
		return "", fmt.Errorf("неизвестная команда review-work %q", command)
	}
	s, err := openReviewStore(*start, pos[0])
	if err != nil {
		return "", err
	}
	switch command {
	case "init":
		var p reviewWorkPlan
		if err := validReviewWorkJSON(*plan, &p); err != nil {
			return "", err
		}
		return "Распределение создано: " + s.statePath(), s.init(p, *base, *owner)
	case "assign":
		return s.assign(pos[1], *owner, *worker, strings.TrimSpace(*recheck))
	case "resume":
		progress, err := s.resume(*owner)
		if err != nil {
			return "", err
		}
		body, err := json.MarshalIndent(progress, "", "  ")
		return string(body), err
	case "seal":
		return "Распределение ревью запечатано в " + s.audit, s.seal(*owner)
	case "refresh":
		var p *reviewWorkPlan
		if *plan != "" {
			p = &reviewWorkPlan{}
			if err := validReviewWorkJSON(*plan, p); err != nil {
				return "", err
			}
		}
		return s.refresh(*owner, *base, p)
	}
	panic("unreachable review-work command")
}

func reviewWorkAssignmentCommand(command, path, owner, reason string) (string, error) {
	s, job, err := openReviewAssignment(path)
	if err != nil {
		return "", err
	}
	switch command {
	case "finish":
		if strings.TrimSpace(reason) == "" {
			return "", fmt.Errorf("укажите событие возврата через --reason")
		}
		if owner != job.Assignment.Owner {
			return "", fmt.Errorf("событие передаёт ответственный за ревью %s (--owner)", job.Assignment.Owner)
		}
		return "Возврат помощника отмечен: " + reason, s.finish(job, reason)
	case "accept":
		return s.accept(job, owner, reason)
	case "cancel":
		return "Поручение отменено: " + reason, s.cancel(job, owner, reason)
	}
	panic("unreachable review-work assignment command")
}
