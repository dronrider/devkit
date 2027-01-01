package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func guardGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// guardRepo заводит репозиторий с main и публикует на origin/main одну
// карточку задачи, оставляя локальную main её не видевшей: так выглядит
// отставший и разошедшийся чекаут после догона доски.
func guardRepo(t *testing.T, rel, text string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git недоступен")
	}
	root := t.TempDir()
	guardGit(t, root, "init", "-q")
	guardGit(t, root, "symbolic-ref", "HEAD", "refs/heads/main")
	guardGit(t, root, "config", "user.email", "guard@test")
	guardGit(t, root, "config", "user.name", "guard")
	if err := os.MkdirAll(filepath.Join(root, "docs", "tasks"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "TASKS.md"), []byte("# доска\n"), 0644); err != nil {
		t.Fatal(err)
	}
	guardGit(t, root, "add", "docs")
	guardGit(t, root, "commit", "-qm", "base")
	base := guardGit(t, root, "rev-parse", "HEAD")

	putDoc(t, root, rel, text)
	guardGit(t, root, "add", rel)
	guardGit(t, root, "commit", "-qm", "card")
	guardGit(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
	guardGit(t, root, "reset", "-q", "--hard", base)
	return root
}

func TestGuardRecordReadsCardFromOriginWhenCheckoutStale(t *testing.T) {
	root := guardRepo(t, "docs/tasks/archive/2027/XR-1845.md",
		"# XR-1845: архивная задача\n\nтело\n")
	if err := guardRecord(root, "XR-1845"); err != nil {
		t.Fatalf("карточка есть на origin/main, а реплика отказана: %v", err)
	}
}

func TestGuardRecordReadsLiveCardFromOrigin(t *testing.T) {
	root := guardRepo(t, "docs/tasks/XR-7.md", "# XR-7: живая запись\n")
	if err := guardRecord(root, "XR-7"); err != nil {
		t.Fatalf("запись есть на origin/main, а запуск остановлен: %v", err)
	}
}

func TestGuardRecordHonorsOriginProtection(t *testing.T) {
	root := guardRepo(t, "docs/tasks/archive/2027/XR-1845.md",
		"# XR-1845\nзащита: locked\n")
	err := guardRecord(root, "XR-1845")
	if err == nil || !strings.Contains(err.Error(), "ждёт локальную модель") {
		t.Fatalf("защита с origin не остановила запуск: %v", err)
	}
}

func TestGuardRecordKeepsMissingErrorWhenAbsentEverywhere(t *testing.T) {
	root := guardRepo(t, "docs/tasks/XR-7.md", "# XR-7\n")
	err := guardRecord(root, "XR-404")
	if err == nil || !strings.Contains(err.Error(), "файл материала отсутствует") {
		t.Fatalf("пропавшая везде запись не названа: %v", err)
	}
}

func TestGuardRecordRejectsAmbiguousOriginArchive(t *testing.T) {
	root := guardRepo(t, "docs/tasks/archive/2027/XR-9.md", "# XR-9\n")
	// Вторая архивная запись того же ID в другом году.
	guardGit(t, root, "checkout", "-q", "origin/main")
	putDoc(t, root, "docs/tasks/archive/2026/XR-9.md", "# XR-9\n")
	guardGit(t, root, "add", "docs/tasks/archive/2026/XR-9.md")
	guardGit(t, root, "commit", "-qm", "dup")
	guardGit(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
	guardGit(t, root, "checkout", "-q", "main")
	err := guardRecord(root, "XR-9")
	if err == nil || !strings.Contains(err.Error(), "несколько архивных записей") {
		t.Fatalf("две архивные записи не отвергнуты: %v", err)
	}
}
