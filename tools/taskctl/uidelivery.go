package main

import (
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/uigate"
)

type uiDelivery struct {
	task, remote, ref, commit string
	files                     []string
}

type uiDeliveryMode uint8

const (
	uiDeliveryVerifyOnly uiDeliveryMode = iota
	uiDeliveryPublishIfMissing
)

func cmdUIDeliver(root, start, id, remote string) (string, error) {
	var shown uigate.Snapshot
	var codeRoot string
	_, err := readUIDecisionInput(root, start, id, func(in uigate.Input, code string) error {
		codeRoot = code
		var err error
		shown, err = uigate.PrepareSnapshot(in)
		return err
	})
	if err != nil {
		return "", err
	}
	if _, err := cliFinishDraftLock(true); err != nil {
		return "", err
	}
	delivery, err := verifyOrPublishUIDelivery(codeRoot, remote, shown, uiDeliveryPublishIfMissing)
	if err != nil {
		return "", err
	}
	recipientInstructions := delivery.instructions() + "\n\nВыбранные файлы\n- " +
		strings.Join(shown.Classification.Material.Files, "\n- ") +
		"\n\n" + shown.Classification.Material.View +
		"\n\nПопросите получателя открыть эту редакцию перед предъявлением снимка."
	return recipientInstructions, nil
}

func verifyOrPublishUIDelivery(root, remote string, shown uigate.Snapshot, mode uiDeliveryMode) (uiDelivery, error) {
	material := shown.Classification.Material
	if material == nil {
		return uiDelivery{}, fmt.Errorf("доставка через Git применяется к снимку с комплектом макетов")
	}
	d := uiDelivery{
		task: shown.Task, remote: remote, commit: material.Commit, files: material.Files,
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
	if actual == "" && mode == uiDeliveryPublishIfMissing {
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
	steps := []string{
		"git fetch --no-tags origin " + d.ref,
		"test \"$(git rev-parse --verify FETCH_HEAD)\" = " + d.commit,
		fmt.Sprintf("devkit_ui_dir=$(mktemp -d devkit-ui-%s-%s.XXXXXX)", d.task, d.commit[:12]),
		`devkit_ui_require_unused() {
    if [ -e "$1" ] || [ -L "$1" ]; then
        printf 'Коллизия путей при выгрузке макетов. Путь %s уже занят. Измените имена, совпадающие на файловой системе получателя.\n' "$1" >&2
        return 1
    fi
}`,
	}
	// Remember exact Git paths. Create each directory component separately
	// so that a spelling alias cannot reuse another directory on disk.
	dirs := map[string]bool{".": true}
	for _, file := range d.files {
		dir := ""
		for _, component := range strings.Split(path.Dir(file), "/") {
			dir = path.Join(dir, component)
			if !dirs[dir] {
				target := "\"$devkit_ui_dir\"/" + quoteUIPath(dir)
				steps = append(steps, "devkit_ui_require_unused "+target, "mkdir "+target)
				dirs[dir] = true
			}
		}
		// Checkout filters and archive attributes may change the selected
		// blobs. Direct reads and noclobber preserve what Git delivered.
		target := "\"$devkit_ui_dir\"/" + quoteUIPath(file)
		steps = append(steps, "devkit_ui_require_unused "+target,
			"(set -C; git --no-replace-objects cat-file blob "+quoteUIPath(d.commit+":"+file)+" > "+target+")")
	}
	steps = append(steps, "printf 'Каталог с макетами %s\\n' \"$devkit_ui_dir\"")
	return fmt.Sprintf("Редакция макетов %s в удалённом репозитории %q\n"+
		"В копии репозитория проекта на устройстве получателя выполните команды ниже. "+
		"Если у копии другое имя удалённого репозитория, подставьте его вместо origin.\n\n%s",
		d.task, d.remote, strings.Join(steps, " &&\n"))
}

func quoteUIPath(value string) string {
	quotedPath := "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
	return quotedPath
}
