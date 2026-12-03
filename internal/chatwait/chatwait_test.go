package chatwait

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/runsguard"
)

func TestMain(m *testing.M) {
	os.Exit(runsguard.Guard(m))
}

func TestEndPreservesOnlyRegisteredWait(t *testing.T) {
	root := Root(t.TempDir())
	local := New(root, "aswait")
	if err := local.Open("thread-1", "turn-1"); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1000, 0)
	ticket, err := local.Arm("thread-1", "", "", at, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, secret, _ := parts(ticket)
	if raw, err := os.ReadFile(markPath(root, local.Chat)); err != nil || strings.Contains(string(raw), secret) {
		t.Fatalf("в записи лежит пригодный для отправки билет: %v", err)
	}
	mark, err := Read(root, local.Chat)
	if err != nil {
		t.Fatal(err)
	}
	if err := local.Finish("thread-1", "turn-1", "", true, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	confirmed, err := Read(root, local.Chat)
	if err != nil || !confirmed.Confirmed || confirmed.Turn != "turn-1" || confirmed.Generation != mark.Generation {
		t.Fatalf("тот же билет не подтверждён итогом хода: %+v, %v", confirmed, err)
	}
	if _, err := local.Arm("thread-1", "", ticket, at, time.Minute); err == nil {
		t.Fatal("завершённый ход повторно взвёл таймер")
	}
	if mark.Ready(at.Add(59*time.Second)) || !mark.Ready(at.Add(time.Minute)) {
		t.Fatalf("не соблюдён срок проверки: %+v", mark)
	}
	if err := Signal(root, ticket); err != nil {
		t.Fatal(err)
	}
	signalled, _ := Read(root, local.Chat)
	if !signalled.Ready(at) || signalled.Signal != "neighbor" {
		t.Fatalf("сигнал не будит до срока: %+v", signalled)
	}
	if err := Cancel(root, local.Chat); err != nil {
		t.Fatal(err)
	}
	if err := Signal(root, ticket); !errors.Is(err, ErrNoWait) {
		t.Fatalf("поздний сигнал вернулся к снятому ожиданию: %v", err)
	}
}

func TestRecoveryKeepsSignalForInterruptedOperation(t *testing.T) {
	root := Root(t.TempDir())
	original := New(root, "aswait")
	if err := original.Open("thread-1", "turn-1"); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1000, 0)
	ticket, err := original.Arm("thread-1", "", "", at, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := Signal(root, ticket); err != nil {
		t.Fatal(err)
	}
	before, err := Read(root, original.Chat)
	if err != nil {
		t.Fatal(err)
	}
	restarted := New(root, original.Chat)
	if err := restarted.Open("thread-1", "turn-2", "turn-1"); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Finish("thread-1", "turn-2", "turn-1", true, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	after, err := Read(root, original.Chat)
	if err != nil || !after.Confirmed || after.Turn != "turn-2" || after.Generation != before.Generation || after.Signal != "neighbor" {
		t.Fatalf("утрачено ожидание из прерванного хода: до %+v, после %+v, %v", before, after, err)
	}
}

func TestProcessCompletionUsesNativeThreadAndProcess(t *testing.T) {
	root := Root(t.TempDir())
	local := New(root, "aswait")
	if err := local.Open("thread-1", "turn-1"); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1000, 0)
	if _, err := local.Arm("thread-1", "42", "", at, time.Minute); err != nil {
		t.Fatal(err)
	}
	exit := 1
	for _, wrong := range [][2]string{{"thread-2", "42"}, {"thread-1", "41"}, {"thread-1", ""}} {
		if err := local.ProcessDone(wrong[0], wrong[1], &exit); err != nil {
			t.Fatal(err)
		}
	}
	restarted := New(root, local.Chat)
	if err := restarted.ProcessDone("thread-1", "42", &exit); err != nil {
		t.Fatal(err)
	}
	before, _ := Read(root, local.Chat)
	if before.Ready(at) {
		t.Fatalf("чужой процесс разбудил чат: %+v", before)
	}
	if err := local.ProcessDone("thread-1", "42", &exit); err != nil {
		t.Fatal(err)
	}
	after, _ := Read(root, local.Chat)
	if !after.Ready(at) || after.Signal != "process" || after.ExitCode == nil || *after.ExitCode != 1 {
		t.Fatalf("потерян код завершения: %+v", after)
	}
}

func TestTicketCannotChangeForeignWaitOrConsumeRearm(t *testing.T) {
	root := Root(t.TempDir())
	local, other := New(root, "aswait"), New(root, "asother")
	for _, ctx := range []Local{local, other} {
		if err := ctx.Open("thread-"+ctx.Chat, "turn-1"); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Unix(1000, 0)
	ticket, err := local.Arm("thread-"+local.Chat, "41", "", at, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Arm("thread-"+other.Chat, "41", ticket, at, time.Minute); err == nil {
		t.Fatal("чужой чат перевзвёл ожидание")
	}
	forged := other
	forged.Chat = local.Chat
	if err := forged.Clear("thread-" + local.Chat); err == nil {
		t.Fatal("чужой ключ снял ожидание")
	}
	if err := Signal(root, local.Chat+"."+strings.Repeat("0", 32)); !errors.Is(err, ErrNoWait) {
		t.Fatalf("поддельный билет принят: %v", err)
	}
	exit := 2
	if err := local.ProcessDone("thread-"+local.Chat, "41", &exit); err != nil {
		t.Fatal(err)
	}
	old, _ := Read(root, local.Chat)
	if _, err := local.Arm("thread-"+local.Chat, "42", ticket, at, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := Consume(root, local.Chat, old); err != nil {
		t.Fatal(err)
	}
	rearmed, _ := Read(root, local.Chat)
	if rearmed.Generation == "" || rearmed.Generation == old.Generation || rearmed.Ready(at) {
		t.Fatalf("новый таймер потерян или унаследовал завершение другого процесса: %+v", rearmed)
	}
	if err := Signal(root, ticket); err != nil {
		t.Fatal(err)
	}
	signalled, _ := Read(root, local.Chat)
	if !signalled.Ready(at) {
		t.Fatal("переданный билет перестал действовать при повторном взводе")
	}
}

func TestPendingContainsOnlyArmedChats(t *testing.T) {
	root := Root(t.TempDir())
	now := time.Unix(1000, 0)
	for _, sid := range []string{"asarmed", "asidle"} {
		local := New(root, sid)
		if err := local.Open("thread-"+sid, "turn-1"); err != nil {
			t.Fatal(err)
		}
		if sid == "asarmed" {
			if _, err := local.Arm("thread-"+sid, "", "", now, time.Minute); err != nil {
				t.Fatal(err)
			}
		}
	}
	ids, err := Pending(root)
	if err != nil || len(ids) != 1 || ids[0] != "asarmed" {
		t.Fatalf("таймер перебирает не только взведённые ожидания: %v %v", ids, err)
	}
	if got, err := os.Stat(filepath.Join(root, "pending")); err != nil || got.Mode().Perm() != 0o700 {
		t.Fatalf("очередь таймеров должна быть закрыта для остальных пользователей: %v", err)
	}
}
