package uigate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/gitrun"
)

func gitTest(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestMaterialReadsOrdinaryBlobsAndWorktreeBytes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	gitTest(t, root, "config", "user.name", "UI test")
	gitTest(t, root, "config", "user.email", "tester@example.invalid")
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(filepath.Join(project, "design"), 0o755); err != nil {
		t.Fatal(err)
	}
	const first = "design/[flow].md"
	const second = "design/mock img.png"
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(project, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(m Material) Files {
		t.Helper()
		files, err := ReadMaterial(project, m)
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	const image = "\x89PNG\x00\r\n\t \n"
	write(first, "поток\n")
	write(second, image)
	write("outside.txt", "не входит")
	gitTest(t, project, "add", ".")
	gitTest(t, project, "commit", "-qm", "дизайн")
	m := Material{
		Commit: gitTest(t, project, "rev-parse", "HEAD"), Files: []string{second, first},
		Elements: map[string]string{"button": second + "#button"}, View: "Элемент на снимке",
	}
	initial := read(m)
	if initial.Committed == "" || initial.Committed != initial.Worktree {
		t.Fatalf("бинарный Git-файл прочитан с преобразованиями: %+v", initial)
	}
	write("outside.txt", "новый вариант вне комплекта")
	gitTest(t, project, "commit", "-qam", "другой файл")
	m.Commit = gitTest(t, project, "rev-parse", "HEAD")
	m.Files[0], m.Files[1] = m.Files[1], m.Files[0]
	if current := read(m); current != initial {
		t.Fatalf("другой коммит или порядок изменил комплект: %+v != %+v", current, initial)
	}
	write(second, image+" ")
	if current := read(m); current.Committed != initial.Committed || current.Worktree == initial.Worktree {
		t.Fatalf("пропало изменение точных байтов рабочего дерева: %+v", current)
	}
	write(second, image)
	if current := read(m); current != initial {
		t.Fatalf("восстановление комплекта не вернуло снимок: %+v", current)
	}
	if err := os.Remove(filepath.Join(project, second)); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMaterial(project, m); err == nil {
		t.Fatal("несуществующий рабочий файл принят")
	}
	if err := os.Symlink(filepath.Join(project, first), filepath.Join(project, second)); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMaterial(project, m); err == nil || !strings.Contains(err.Error(), "символическая ссылка") {
		t.Fatalf("символическая ссылка рабочего дерева: %v", err)
	}
	gitTest(t, project, "add", ".")
	gitTest(t, project, "commit", "-qm", "символическая ссылка")
	m.Commit = gitTest(t, project, "rev-parse", "HEAD")
	if _, err := ReadMaterial(project, m); err == nil || !strings.Contains(err.Error(), "Git-коммите") {
		t.Fatalf("символическая ссылка Git: %v", err)
	}
}

func TestMaterialRespectsGitCheckoutLineEndings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	gitTest(t, root, "config", "user.name", "UI test")
	gitTest(t, root, "config", "user.email", "tester@example.invalid")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitattributes", "*.html text eol=crlf\n")
	write("mock.html", "<button>OK</button>\n")
	gitTest(t, root, "add", ".")
	gitTest(t, root, "commit", "-qm", "выбранный макет")
	m := Material{
		Commit: gitTest(t, root, "rev-parse", "HEAD"), Files: []string{"mock.html"},
		Elements: map[string]string{"button": "mock.html#button"}, View: "Показать файл из коммита",
	}
	write("mock.html", "<button>OK</button>\r\n")
	files, err := ReadMaterial(root, m)
	if err != nil || files.Committed != files.Worktree || files.Worktree == files.rawWorktree {
		t.Fatalf("чистый Git checkout с CRLF посчитан новой редакцией: %+v %v", files, err)
	}
	if err := files.ConfirmWorktree(root, m); err != nil {
		t.Fatalf("рабочий снимок не подтверждён: %v", err)
	}
	write("mock.html", "<button>Другой текст</button>\r\n")
	if err := files.ConfirmWorktree(root, m); err == nil {
		t.Fatal("не обнаружена правка во время проверки")
	}
	files, err = ReadMaterial(root, m)
	if err != nil || files.Committed == files.Worktree {
		t.Fatalf("Git-нормализация скрыла изменение файла: %+v %v", files, err)
	}
}

func TestMaterialDoesNotTreatIdentRewriteAsApproved(t *testing.T) {
	r := newAdmissionRepo(t)
	r.write(".gitattributes", "*.html ident\n")
	r.write("mock.html", "<button>$Id$</button>\n")
	commit := r.commit("Согласованный макет")
	m := Material{Commit: commit, Files: []string{"mock.html"},
		Elements: map[string]string{"button": "mock.html#button"}, View: "Макет из Git"}
	r.write("mock.html", "<button>$Id: Оплатить заказ $</button>\n")
	files, err := ReadMaterial(r.root, m)
	if err != nil || files.Committed == files.Worktree {
		t.Fatalf("Git ident скрыл изменение видимого текста: %+v %v", files, err)
	}
}

func TestMaterialDeadlineCoversCommitResolution(t *testing.T) {
	root := t.TempDir()
	t.Setenv(gitrun.TimeoutEnv, "100ms")
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := "#!/bin/sh\ncase \"$*\" in *rev-parse*) /bin/sleep 2 ;; esac\nexit 1\n"
	if err := os.WriteFile(filepath.Join(root, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := ReadMaterial(root, *testDesign().Material)
	if err == nil || !strings.Contains(err.Error(), "не кончился за") {
		t.Fatalf("ожидался таймаут подтверждения коммита Git, получено %v", err)
	}
}

func TestMaterialRejectsPathsOutsideContract(t *testing.T) {
	for _, path := range []string{
		"../other", "/tmp/other", "design/../other", "design//other", ".git/config",
		"docs/tasks/XR-17.md", "docs/tasks/archive/2026/XR-17.md",
	} {
		m := *testDesign().Material
		m.Files[0] = path
		if err := m.validate(); err == nil {
			t.Errorf("недопустимый путь принят %q", path)
		}
	}
	m := *testDesign().Material
	m.Elements["button"] = "design/unused.html#button"
	if err := m.validate(); err == nil {
		t.Fatal("принят элемент вне выбранных файлов")
	}
}
