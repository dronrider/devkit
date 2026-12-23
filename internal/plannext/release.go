package plannext

import (
	"fmt"
	"slices"

	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/release"
)

func (s *task) publishedRelease(required bool) (outcome, bool) {
	resume := "Сверить выпуск командой shipctl deploy " + s.id + "."
	p, err := publication.FindForTask(s.root, s.id, s.head)
	if err != nil {
		return transition(Stopped, "publication_invalid", err.Error(), resume), true
	}
	if p == nil {
		return transition(Waiting, "publication_required", "Выпуск ждёт подтверждённой публикации.", "Продолжить публикацию командой shipctl push."), required
	}
	if p.Kind == publication.BoardOnly {
		return pass("skip_board_only_release", "Публикация содержит только правки доски."), true
	}
	if release.IsRevertMode(p.ReleaseMode) {
		return transition(Stopped, "revert_release", "Публикация относится к отдельному пути отката.", "Сверить состояние через shipctl status."), true
	}

	a, err := release.Read(s.root, *p)
	if err != nil {
		return transition(Stopped, "release_invalid", err.Error(), resume), true
	}
	if a == nil && !required && s.section == "check" {
		return outcome{}, false
	}
	if a != nil && a.Complete {
		if a.Skip != "" {
			return pass("skip_release_not_applicable", a.Skip), true
		}
		return pass("release_confirmed", "Подтверждён выпуск опубликованной версии "+p.PublishedSHA+"."), true
	}
	message := "Подтверждённая публикация " + p.PublishedSHA + " готова к выпуску."
	result := transition(Ready, "release_required", message, resume)
	result.subject = &Subject{Kind: "deployment", Ref: p.ID}
	if a != nil {
		i := slices.IndexFunc(a.Apps, func(app release.App) bool { return app.State != release.Confirmed })
		if i < 0 {
			result.reason = Reason{"release_finish_required", "Выпуск подтверждён, осталось записать итог на доске."}
		} else {
			app := a.Apps[i]
			result.subject.Ref = p.ID + "/" + app.Name
			if app.Reason != "" {
				result = transition(Waiting, "release_probe_required", fmt.Sprintf("Выпуск %s, версия %s: %s", app.Name, p.PublishedSHA, app.Reason), resume)
			} else if app.State == release.Starting {
				result = transition(Waiting, "release_in_progress", "Идёт выпуск или сверка опубликованной версии "+p.PublishedSHA+".", resume)
			}
		}
	}
	return result, true
}
