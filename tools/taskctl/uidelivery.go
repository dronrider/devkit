package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/uigate"
)

type uiDelivery struct {
	task, remote, ref, commit string
}

func cmdUIDeliver(root, start, id, remote string) (string, error) {
	var shown uigate.Snapshot
	var delivery uiDelivery
	_, err := readUIDecisionInput(root, start, id, func(in uigate.Input, code string) error {
		var err error
		shown, err = uigate.PrepareSnapshot(in)
		if err != nil {
			return err
		}
		delivery, err = checkUIDelivery(code, remote, shown, true)
		return err
	})
	if err != nil {
		return "", err
	}
	return delivery.instructions() + "\n\nВыбранные файлы\n- " +
		strings.Join(shown.Classification.Material.Files, "\n- ") +
		"\n\n" + shown.Classification.Material.View +
		"\n\nПопросите получателя открыть эту редакцию перед предъявлением снимка.", nil
}

func checkUIDelivery(root, remote string, shown uigate.Snapshot, publish bool) (uiDelivery, error) {
	material := shown.Classification.Material
	if material == nil {
		return uiDelivery{}, fmt.Errorf("доставка через Git применяется к снимку с комплектом макетов")
	}
	d := uiDelivery{
		task: shown.Task, remote: remote, commit: material.Commit,
		ref: "refs/tags/devkit-ui/" + shown.Task + "/" + material.Commit,
	}
	limit, err := gitrun.Timeout()
	if err != nil {
		return d, err
	}
	fetchURL, err := gitrun.RunRaw(root, []string{"remote", "get-url", "--", remote}, limit)
	if err != nil {
		return d, fmt.Errorf("выберите имя настроенного удалённого репозитория из git remote")
	}
	actual, err := d.readRef(root, limit)
	if err != nil {
		return d, err
	}
	if actual == "" && publish {
		// A configured push URL can point to a fork or a mirror. Publish only
		// to the selected repository whose read path was just checked.
		pushURLs, err := gitrun.RunRaw(root, []string{"remote", "get-url", "--push", "--all", "--", remote}, limit)
		if err != nil || pushURLs != fetchURL {
			return d, fmt.Errorf("для публикации в %q нужен один адрес, общий для чтения и отправки. Выберите другой настроенный удалённый репозиторий проекта", remote)
		}
		// The lease permits creation only. A retry also succeeds if the server
		// accepted a previous push or a concurrent publisher created the tag.
		_, pushErr := gitrun.Run(root, []string{
			"push", "--no-mirror", "--no-follow-tags", "--recurse-submodules=no", "--force-with-lease=" + d.ref + ":",
			"--", remote, d.commit + ":" + d.ref,
		}, limit)
		actual, err = d.readRef(root, limit)
		if err != nil {
			return d, err
		}
		if actual == "" && pushErr != nil {
			return d, fmt.Errorf("не удалось опубликовать тег %s в %q. Проверьте право отправки тегов в репозиторий проекта и повторите taskctl ui deliver", d.ref, remote)
		}
	}
	switch actual {
	case d.commit:
		return d, nil
	case "":
		return d, fmt.Errorf("редакция %s недоступна в %q по тегу %s. Выполните taskctl ui deliver %s --remote <имя>", d.commit, remote, d.ref, d.task)
	default:
		return d, fmt.Errorf("тег %s в %q указывает на %s вместо %s. Восстановите исходный тег в репозитории проекта", d.ref, remote, actual, d.commit)
	}
}

func (d uiDelivery) readRef(root string, limit time.Duration) (string, error) {
	out, err := gitrun.RunRaw(root, []string{"ls-remote", "--refs", "--", d.remote, d.ref}, limit)
	if err != nil {
		// Git diagnostics may contain a remote URL with credentials.
		return "", fmt.Errorf("не удалось прочитать тег макета из %q. Проверьте доступность удалённого репозитория, права чтения и учётные данные Git", d.remote)
	}
	for row := range strings.SplitSeq(out, "\n") {
		if hash, ref, ok := strings.Cut(row, "\t"); ok && ref == d.ref {
			return hash, nil
		}
	}
	return "", nil
}

func (d uiDelivery) instructions() string {
	return fmt.Sprintf("Редакция макетов %s в удалённом репозитории %q\n"+
		"В копии репозитория проекта на устройстве получателя выполните команды ниже. "+
		"Если у копии другое имя удалённого репозитория, подставьте его вместо origin.\n\n"+
		"git fetch --no-tags origin %s &&\n"+
		"test \"$(git rev-parse FETCH_HEAD)\" = %s &&\n"+
		"git --no-replace-objects worktree add --detach devkit-ui-%s-%s %s",
		d.task, d.remote, d.ref, d.commit, d.task, d.commit[:12], d.commit)
}
