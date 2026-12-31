package main

import (
	"encoding/json"
	"time"

	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/tasklink"
)

// Один расчёт на открытые вкладки. Git и блокировка доски могут быть
// медленнее пульса. Пока идёт расчёт, доступен прошлый результат этой задачи.
type ringProgress struct {
	items   []planItem
	updated time.Time
	loading chan struct{}
}

func (s *server) boardChatPlan(sid string, panel, native time.Time) []planItem {
	data, at, err := readPlanData(plannext.ChatLinkPath(s.cfg.Home, sid))
	if err != nil || native.After(at) {
		return nil
	}
	if panel.After(at) {
		var header struct {
			SetAt int64 `json:"set_at"`
		}
		for _, home := range []string{s.cfg.Home, realHome()} {
			if home == "" {
				continue
			}
			raw, stamp, err := readPlanData(planPath(home, sid))
			if err == nil && stamp.Equal(panel) && json.Unmarshal(raw, &header) == nil && header.SetAt > at.UnixNano() {
				return nil
			}
		}
	}
	var link plannext.ChatLink
	if json.Unmarshal(data, &link) != nil || link.Thread == "" || link.Thread != s.chatStoreRead(sid).Thread {
		return nil
	}
	projects, _ := s.projects()
	for _, p := range projects {
		root, err := tasklink.Canonical(p.Path)
		if err == nil && plannext.ProjectID(root) == link.Project {
			return s.ringSteps(root, link.Task)
		}
	}
	return nil
}

func (s *server) ringSteps(root, id string) []planItem {
	key := [2]string{root, id}
	s.mu.Lock()
	if s.rings == nil {
		s.rings = make(map[[2]string]*ringProgress)
	}
	entry := s.rings[key]
	if entry == nil {
		for k, v := range s.rings {
			if v.loading == nil && time.Since(v.updated) > time.Minute {
				delete(s.rings, k)
			}
		}
		entry = &ringProgress{}
		s.rings[key] = entry
	}
	if entry.loading == nil && time.Since(entry.updated) > 2*time.Second {
		entry.loading = make(chan struct{})
		go s.refreshRing(root, id, entry)
	}
	done, items := entry.loading, entry.items
	s.mu.Unlock()
	if done != nil {
		select {
		case <-done:
			s.mu.Lock()
			items = entry.items
			s.mu.Unlock()
		case <-time.After(350 * time.Millisecond):
			if len(items) == 0 {
				return []planItem{{Text: id + " (читаем этапы)", State: "in_progress"}}
			}
		}
	}
	return items
}

func (s *server) refreshRing(root, id string, entry *ringProgress) {
	steps, err := plannext.ChatProgress(root, id)
	items := make([]planItem, 0, len(steps))
	if err != nil {
		if s.logf != nil {
			s.logf("этапы %s: %v", id, err)
		}
		items = append(items, planItem{Text: id + " (этапы недоступны)", State: "pending", Src: planSrcErr})
	}
	for _, step := range steps {
		items = append(items, planItem{Text: step.Text, State: step.State})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry.items = items
	entry.updated = time.Now()
	close(entry.loading)
	entry.loading = nil
}
