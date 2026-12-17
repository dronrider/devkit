package boardpush

import (
	"errors"
	"strings"
	"testing"
)

func TestCloseRowsPreservesUnrelatedMove(t *testing.T) {
	const table = "| ID | Задача |\n|---|---|\n"
	const open = "## In progress\n\n"
	const check = "## Check\n\n"
	const closed = "| IRC-146 | Проверена |\n"
	const neighbor = "| IRC-150 | В работе |\n"
	base := open + table + neighbor + "\n" + check + table + closed
	upstream := open + "Нет.\n\n" + check + table + closed + neighbor
	local := open + table + neighbor + "\n" + check + "Нет.\n"
	want := open + "Нет.\n\n" + check + table + neighbor
	if got, err := closeRows(base, upstream, local); err != nil || got != want {
		t.Fatalf("доска: %q, %v; ожидалось %q", got, err, want)
	}
	conflict := open + "Нет.\n\n" + check + table + "| IRC-146 | Вернулась на проверку |\n" + neighbor
	if _, err := closeRows(base, conflict, local); err == nil {
		t.Fatal("изменение закрываемой строки в origin должно остановить повтор")
	}
}

func TestAppendArchivePreservesExistingRows(t *testing.T) {
	const base = "# Архив\n\n| IRC-144 | Старая |\n"
	const peer = "| IRC-150 | Соседняя |\n"
	const local = "| IRC-146 | Проверена |\n"
	got, err := appendArchive(base, base+peer, base+local)
	want := base + peer + local
	if err != nil || got != want {
		t.Fatalf("архив: %q, %v", got, err)
	}
	if _, err := appendArchive(base, base+local, base+local); err == nil {
		t.Fatal("повторная запись одного ID в архив должна останавливаться")
	}
}

func TestBranchMovedPreservesPublicationRefusals(t *testing.T) {
	const main = "refs/heads/main"
	const result = "!\trefs/heads/main:" + main + "\t"
	if !RemoteAdvanced(result+"[rejected] (fetch first)\n", main, nil) ||
		!RemoteAdvanced(result+"[rejected] (non-fast-forward)\n", main, nil) {
		t.Fatal("отказ из-за продвижения main должен допускать повтор")
	}
	race := errors.New("cannot lock ref '" + main + "': is at " + strings.Repeat("a", 40) + " but expected " + strings.Repeat("b", 40))
	if !RemoteAdvanced(result+"[remote rejected] (failed to update ref)\n", main, race) {
		t.Fatal("продвижение main между объявлением refs и приёмом пуша должно допускать повтор")
	}
	for _, output := range []string{
		result + "[remote rejected] (pre-receive hook declined)\n",
		result + "[remote rejected] (failed to update ref)\n",
		result + "[rejected] (fetch first)\n!\trefs/tags/deployed:refs/tags/deployed\t[remote rejected] (hook declined)\n",
		"",
	} {
		if RemoteAdvanced(output, main, errors.New("permission denied")) {
			t.Fatalf("публикация должна остановиться: %s", output)
		}
	}
}
