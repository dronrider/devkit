package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
)

func startPlan(root string, row *Row, now time.Time) (*plans.Snapshot, error) {
	snapshot, err := plans.ReadTask(root, row.ID)
	if err != nil || snapshot != nil {
		return nil, err
	}
	tpl, err := selectTaskTemplate(root, row, taskPlanName(row))
	if err != nil {
		return nil, fmt.Errorf("%s: не удалось сохранить план: %w", row.ID, err)
	}
	return plans.NewSnapshot(row.ID, row.Type, acceptOf(row.Title), tpl, now), nil
}

func snapshotChange(snapshot *plans.Snapshot, before drafttx.Image) (drafttx.Change, error) {
	path, err := plans.TaskPath(snapshot.Task)
	if err != nil {
		return drafttx.Change{}, err
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return drafttx.Change{}, err
	}
	after := before
	if !after.Exists {
		after.Exists, after.Mode = true, 0644
	}
	after.Data = append(data, '\n')
	return drafttx.Change{Path: path, Before: before, After: after}, nil
}

func reviseTaskPlan(root string, row *Row, p PlanParams) (string, error) {
	if p.Off {
		return "", fmt.Errorf("--off нельзя сочетать с --revise или --restore")
	}
	lock := cliTx
	if lock == nil {
		var err error
		lock, err = drafttx.Acquire(root)
		if err != nil {
			return "", err
		}
	}
	change, err := revisePlanLocked(root, row, p, lock)
	if cliTx == nil {
		closeErr := lock.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		return "", err
	}
	if change == "" {
		return fmt.Sprintf("%s: содержание плана совпадает с сохранённой редакцией", row.ID), nil
	}
	tail, err := p.Commit.apply(root, []string{change})
	return fmt.Sprintf("%s: редакция плана записана%s", row.ID, tail), err
}

func revisePlanLocked(root string, row *Row, p PlanParams, lock *drafttx.Lock) (string, error) {
	path, err := plans.TaskPath(row.ID)
	if err != nil {
		return "", err
	}
	before, err := drafttx.Read(filepath.Join(root, path))
	if err != nil {
		return "", err
	}
	if p.Restore != "" {
		return restorePlanLocked(root, row, p, path, before, lock)
	}
	if !before.Exists {
		return "", fmt.Errorf("%s: сохранённого плана ещё нет", row.ID)
	}
	snapshot, err := plans.ReadTask(root, row.ID)
	if err != nil {
		return "", err
	}
	if snapshot == nil {
		return "", fmt.Errorf("%s: сохранённый план исчез, повторите команду", row.ID)
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = snapshot.Current().Template.Name
	}
	tpl, err := selectTaskTemplate(root, row, name)
	if err != nil {
		return "", err
	}
	changed, err := snapshot.Revise(tpl, time.Now(), p.Revise)
	if err != nil || !changed {
		return "", err
	}
	change, err := snapshotChange(snapshot, before)
	if err != nil {
		return "", err
	}
	if err := lock.Apply(root, []drafttx.Change{change}); err != nil {
		return "", err
	}
	return path, nil
}

func restorePlanLocked(root string, row *Row, p PlanParams, path string, before drafttx.Image, lock *drafttx.Lock) (string, error) {
	reason := strings.TrimSpace(p.Restore)
	if reason == "" || row.Sect == SectBacklog {
		return "", fmt.Errorf("--restore требует причину и ранее взятую в работу задачу")
	}
	if before.Exists {
		return "", fmt.Errorf("%s: снимок уже существует, восстановление его не заменяет", row.ID)
	}
	saved, err := plans.ReadTask(root, row.ID)
	if err != nil {
		return "", err
	}
	if saved != nil {
		return "", fmt.Errorf("%s: снимок найден в архиве, восстановите его из архива", row.ID)
	}
	if err := needTaskFile(root, row.ID); err != nil {
		return "", err
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = taskPlanName(row)
	}
	tpl, err := selectTaskTemplate(root, row, name)
	if err != nil {
		return "", err
	}
	snapshot := plans.NewSnapshot(row.ID, row.Type, acceptOf(row.Title), tpl, time.Now())
	snapshot.Revisions[0].Reason = reason
	change, err := snapshotChange(snapshot, before)
	if err != nil {
		return "", err
	}
	if err := lock.Apply(root, []drafttx.Change{change}); err != nil {
		return "", err
	}
	return path, nil
}
