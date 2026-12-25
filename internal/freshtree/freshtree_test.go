package freshtree

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestEnv: окружение прогона собрано явно. Живой HOME подменён временным,
// каталоги из-под него ушли из PATH, переменные харнеса CLAUDE* унесены, а
// тулчейны вне дома и прочие переменные остались.
func TestEnv(t *testing.T) {
	home := "/fake/home"
	t.Setenv("CODEX_THREAD_ID", "aaaaaaaa-1111-2222-3333-444444444444")
	t.Setenv("CLAUDE_CODE_TEST_MARKER", "1")
	t.Setenv("FRESHTREE_KEEP_ME", "yes")
	t.Setenv("GOPATH", home+"/go")
	t.Setenv("VIRTUAL_ENV", home+"/.venv")
	// /fake/homework проверяет границу: общий префикс строки это не вложенность.
	t.Setenv("PATH", home+"/bin:/usr/bin:/fake/homework:"+home)
	env := Env(home, "/tmp/newhome", "")
	joined := "\n" + strings.Join(env, "\n") + "\n"
	if !strings.Contains(joined, "\nHOME=/tmp/newhome\n") {
		t.Fatalf("нет временного HOME:\n%s", joined)
	}
	if strings.Count(joined, "\nHOME=") != 1 {
		t.Fatalf("HOME должен быть один:\n%s", joined)
	}
	if strings.Contains(joined, "\nCODEX_THREAD_ID=") {
		t.Fatal("temporary board inherited the parent Codex thread")
	}
	if strings.Contains(joined, "CLAUDE_CODE_TEST_MARKER") {
		t.Fatalf("переменная харнеса протекла:\n%s", joined)
	}
	if strings.Contains(joined, "\nGOPATH=") || strings.Contains(joined, "\nVIRTUAL_ENV=") {
		t.Fatalf("указатель внутрь живого дома протёк:\n%s", joined)
	}
	if !strings.Contains(joined, "\nFRESHTREE_KEEP_ME=yes\n") {
		t.Fatalf("обычная переменная потеряна:\n%s", joined)
	}
	if !strings.Contains(joined, "\nPATH=/usr/bin:/fake/homework\n") {
		t.Fatalf("PATH урезан неверно:\n%s", joined)
	}
}

// TestEnvDropsPipelineTail: хвост конвейера DEVKIT_* уносится из окружения
// прогона целиком. Ручной merge и обкатка из живой сессии задачи иначе дарят
// её окружение дочерним тестам, официальному тику хвост не задан с рождения
// (DK-1694, замечание 4 ревью).
func TestEnvDropsPipelineTail(t *testing.T) {
	t.Setenv("DEVKIT_TASK", "DK-1")
	t.Setenv("DEVKIT_RUN_DEPTH", "2")
	t.Setenv("FRESHTREE_KEEP_ME", "yes")
	env := Env("/fake/home", "/tmp/newhome", "")
	joined := "\n" + strings.Join(env, "\n") + "\n"
	if strings.Contains(joined, "DEVKIT_") {
		t.Fatalf("хвост конвейера протёк:\n%s", joined)
	}
	if !strings.Contains(joined, "\nFRESHTREE_KEEP_ME=yes\n") {
		t.Fatalf("обычная переменная потеряна:\n%s", joined)
	}
}

func TestTrimHomePath(t *testing.T) {
	if got := TrimHomePath("/a:/b", ""); got != "/a:/b" {
		t.Fatalf("пустой home не должен резать PATH: %q", got)
	}
	if got := TrimHomePath("/h/bin:/usr/bin:/h", "/h"); got != "/usr/bin" {
		t.Fatalf("каталоги под home остались: %q", got)
	}
}

// TestMakeCheckoutsCommitWithoutWorkTree: дерево выложено на названный коммит,
// незакоммиченный артефакт исходного чекаута в него не поехал, рядом стоит
// пустой временный HOME, а cleanup уносит и дерево, и запись о нём в гите.
func TestMakeCheckoutsCommitWithoutWorkTree(t *testing.T) {
	root := gitRepo(t)
	sha := gitT(t, root, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(root, "artifact.pyc"), []byte("след работы\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree, home, cleanup, err := Make(root, sha, "freshtree-test-")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tree, "file.txt")); err != nil {
		t.Fatalf("коммит не выложен: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tree, "artifact.pyc")); err == nil {
		t.Fatal("артефакт прогретого дерева поехал в свежее")
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("временный HOME должен быть пустым каталогом: %v, %d записей", err, len(entries))
	}
	cleanup()
	if _, err := os.Stat(tree); err == nil {
		t.Fatal("дерево после уборки на месте")
	}
	if wl := gitT(t, root, "worktree", "list"); strings.Count(wl, "\n") != 0 {
		t.Fatalf("запись о дереве в гите осталась:\n%s", wl)
	}
}

// TestMakeNamesGitFailure: неизвестный коммит это отказ с выводом гита, а не
// голое «exit status 128»: без причины разбирать нечего.
func TestMakeNamesGitFailure(t *testing.T) {
	root := gitRepo(t)
	_, _, _, err := Make(root, "0000000000000000000000000000000000000000", "freshtree-test-")
	if err == nil {
		t.Fatal("выкладка несуществующего коммита должна падать")
	}
	if !strings.Contains(err.Error(), "invalid reference") && !strings.Contains(err.Error(), "fatal") {
		t.Fatalf("отказ не несёт вывода гита: %v", err)
	}
}

func gitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("исходник\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "init", "-q", "-b", "main")
	gitT(t, root, "config", "user.email", "test@test")
	gitT(t, root, "config", "user.name", "test")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-q", "-m", "init")
	return root
}

func gitT(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestEnvKeepsHomeToolchains: тулчейны из-под дома остаются прогону видны.
// Каталоги названных тулчейнов держатся в PATH на своих местах, указатели
// (CARGO_HOME, RUSTUP_HOME) едут от настоящего дома, а прочие каталоги дома
// уходят как раньше. Без этого подменённый HOME уводит rustup от ~/.rustup, и
// прогон отдаёт «could not choose a version of cargo to run» вместо тестов.
func TestEnvKeepsHomeToolchains(t *testing.T) {
	home := t.TempDir()
	nvmBin := filepath.Join(home, ".nvm", "versions", "node", "v20", "bin")
	for _, dir := range []string{filepath.Join(home, ".cargo", "bin"), filepath.Join(home, ".rustup"), nvmBin, filepath.Join(home, "bin")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", strings.Join([]string{
		filepath.Join(home, ".cargo", "bin"), nvmBin, "/usr/bin", filepath.Join(home, "bin"),
	}, string(os.PathListSeparator)))
	joined := "\n" + strings.Join(Env(home, "/tmp/newhome", ""), "\n") + "\n"
	wantPath := "\nPATH=" + strings.Join([]string{
		filepath.Join(home, ".cargo", "bin"), nvmBin, "/usr/bin",
	}, string(os.PathListSeparator)) + "\n"
	if !strings.Contains(joined, wantPath) {
		t.Fatalf("каталоги тулчейнов не сохранены на своих местах:\n%s", joined)
	}
	for _, want := range []string{"CARGO_HOME=" + filepath.Join(home, ".cargo"),
		"RUSTUP_HOME=" + filepath.Join(home, ".rustup"),
		"NVM_DIR=" + filepath.Join(home, ".nvm")} {
		if !strings.Contains(joined, "\n"+want+"\n") {
			t.Fatalf("указателя %s в прогоне нет:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "PYENV_ROOT") {
		t.Fatalf("указатель тулчейна, которого на машине нет, протёк:\n%s", joined)
	}
}

// TestEnvLeavesSetToolchainVar: заданное пользователем значение сильнее
// умолчания, и второй копией переменная не задваивается.
func TestEnvLeavesSetToolchainVar(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".cargo"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CARGO_HOME", "/opt/cargo")
	joined := "\n" + strings.Join(Env(home, "/tmp/newhome", ""), "\n") + "\n"
	if !strings.Contains(joined, "\nCARGO_HOME=/opt/cargo\n") || strings.Count(joined, "\nCARGO_HOME=") != 1 {
		t.Fatalf("своё значение указателя не пережило сборку окружения:\n%s", joined)
	}
}

// TestEnvAddsGoCache: кеш сборки Go возвращается в прогон, когда каталог кеша
// на диске есть. Под временным домом он каждый раз пустой, и без указателя
// каждое слияние собирает всё с нуля.
func TestEnvAddsGoCache(t *testing.T) {
	home := t.TempDir()
	cacheDir := goCacheDir(home)
	if cacheDir == "" {
		t.Skip("платформа без известного каталога кеша Go")
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	joined := "\n" + strings.Join(Env(home, "/tmp/newhome", ""), "\n") + "\n"
	if !strings.Contains(joined, "\nGOCACHE="+cacheDir+"\n") {
		t.Fatalf("указателя кеша сборки Go в прогоне нет:\n%s", joined)
	}
}

// TestEnvSkipsGoCacheWhenAbsent: пустой дом без каталога кеша не даёт
// указателя в пустоту.
func TestEnvSkipsGoCacheWhenAbsent(t *testing.T) {
	home := t.TempDir()
	joined := "\n" + strings.Join(Env(home, "/tmp/newhome", ""), "\n") + "\n"
	if strings.Contains(joined, "GOCACHE=") {
		t.Fatalf("указатель кеша сборки Go в пустоту протёк:\n%s", joined)
	}
}

// TestEnvLeavesSetGoCache: заданное пользователем значение GOCACHE сильнее
// умолчания и второй копией не задваивается.
func TestEnvLeavesSetGoCache(t *testing.T) {
	home := t.TempDir()
	cacheDir := goCacheDir(home)
	if cacheDir == "" {
		t.Skip("платформа без известного каталога кеша Go")
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOCACHE", "/opt/gocache")
	joined := "\n" + strings.Join(Env(home, "/tmp/newhome", ""), "\n") + "\n"
	if !strings.Contains(joined, "\nGOCACHE=/opt/gocache\n") || strings.Count(joined, "\nGOCACHE=") != 1 {
		t.Fatalf("своё значение GOCACHE не пережило сборку окружения:\n%s", joined)
	}
}

// TestEnvPutsTreeBinFirst: утилиты проверяемого дерева стоят в PATH первыми и
// перекрывают одноимённые с машины.
func TestEnvPutsTreeBinFirst(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	joined := strings.Join(Env("/fake/home", "/tmp/newhome", "/tmp/run/bin"), "\n")
	if !strings.Contains(joined, "PATH=/tmp/run/bin"+string(os.PathListSeparator)+"/usr/bin") {
		t.Fatalf("каталог утилит дерева не первый в PATH:\n%s", joined)
	}
}

// TestToolsBuildsTreeUtilities: утилиты дерева собираются по тем же приметам,
// что у релиза. Go-каталог с go.mod становится бинарём, python-каталог с
// одноимённым файлом получает обёртку, и обе команды запускаются из bin.
func TestToolsBuildsTreeUtilities(t *testing.T) {
	tree := t.TempDir()
	writeTool(t, tree, "hello", "go.mod", "module hello\n\ngo 1.26\n")
	writeTool(t, tree, "hello", "main.go", "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"привет из дерева\") }\n")
	writeTool(t, tree, "pyctl", "pyctl.py", "print(\"питон из дерева\")\n")
	writeTool(t, tree, "docs", "README.md", "не утилита\n")
	bin := filepath.Join(t.TempDir(), "bin")
	names, problems := Tools(tree, bin)
	if len(problems) > 0 {
		t.Fatalf("сборка дерева дала находки: %v", problems)
	}
	if strings.Join(names, ",") != "hello,pyctl" {
		t.Fatalf("собрано не то: %v", names)
	}
	for name, want := range map[string]string{"hello": "привет из дерева", "pyctl": "питон из дерева"} {
		out, err := exec.Command(filepath.Join(bin, name)).CombinedOutput()
		if err != nil || !strings.Contains(string(out), want) {
			t.Fatalf("утилита %s из дерева не запустилась: %v\n%s", name, err, out)
		}
	}
}

// TestToolsNamesBrokenBuild: несобравшаяся утилита это находка с причиной, а не
// провал всего прогона: сценарий, которому она не нужна, зеленеет и без неё.
func TestToolsNamesBrokenBuild(t *testing.T) {
	tree := t.TempDir()
	writeTool(t, tree, "broken", "go.mod", "module broken\n\ngo 1.26\n")
	writeTool(t, tree, "broken", "main.go", "package main\n\nfunc main() { это не go }\n")
	writeTool(t, tree, "hello", "go.mod", "module hello\n\ngo 1.26\n")
	writeTool(t, tree, "hello", "main.go", "package main\n\nfunc main() {}\n")
	names, problems := Tools(tree, filepath.Join(t.TempDir(), "bin"))
	if strings.Join(names, ",") != "hello" {
		t.Fatalf("здоровая утилита не собралась: %v", names)
	}
	if len(problems) != 1 || !strings.HasPrefix(problems[0], "broken: сборка из дерева не прошла:") {
		t.Fatalf("находка не называет утилиту и причину: %v", problems)
	}
}

// TestDiagnoseNamesMissingCommand: отказ по нехватке команды называет саму
// команду и места, где прогон её искал. Разбираются обе формы отказа шелла
// (имя до слов и после), а несобравшаяся утилита объясняется своей находкой.
func TestDiagnoseNamesMissingCommand(t *testing.T) {
	run := &Run{Bin: "/tmp/run/bin", Tools: []string{"agentctl", "taskctl"},
		Env: []string{"PATH=/tmp/run/bin:/usr/bin"}}
	for _, out := range []string{"sh: taskctl: command not found\n", "zsh: command not found: taskctl\n"} {
		said := run.Diagnose(out)
		for _, want := range []string{"taskctl", "/tmp/run/bin", "/usr/bin"} {
			if !strings.Contains(said, want) {
				t.Fatalf("разбор отказа не называет %q: %q (вывод %q)", want, said, out)
			}
		}
	}
	if said := run.Diagnose("FAIL: ждали 2, получили 3\n"); said != "" {
		t.Fatalf("отказ не про команду разбирать нечего: %q", said)
	}
	broken := &Run{Bin: "/tmp/run/bin", Notes: []string{"taskctl: сборка из дерева не прошла: syntax error"}}
	if said := broken.Diagnose("sh: taskctl: command not found\n"); !strings.Contains(said, "syntax error") {
		t.Fatalf("разбор молчит про несобравшуюся утилиту: %q", said)
	}
}

// TestStartAssemblesRun: заход через Start отдаёт дерево, дом, каталог утилит в
// PATH и уборку, которая уносит всё разом.
func TestStartAssemblesRun(t *testing.T) {
	root := gitRepo(t)
	run, err := Start(root, gitT(t, root, "rev-parse", "HEAD"), "freshtree-test-")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains("\n"+strings.Join(run.Env, "\n"), "\nPATH="+run.Bin+string(os.PathListSeparator)) {
		t.Fatalf("каталога утилит дерева нет в PATH прогона: %v", run.Env)
	}
	if !strings.HasPrefix(run.Bin, filepath.Dir(run.Tree)) || !strings.HasPrefix(run.Home, filepath.Dir(run.Tree)) {
		t.Fatalf("дом и утилиты лежат не во временном корне прогона: %s, %s", run.Home, run.Bin)
	}
	run.Cleanup()
	if _, err := os.Stat(run.Tree); err == nil {
		t.Fatal("дерево после уборки на месте")
	}
}

func writeTool(t *testing.T, tree, tool, name, body string) {
	t.Helper()
	dir := filepath.Join(tree, "tools", tool)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// DoD DK-968: прогон, оборванный на середине, дерева за собой не оставляет.
// Ловимый сигнал сносит процесс мимо defer, и без перехвата запись о дереве
// оставалась в списке git насовсем: каталог на месте, и prunable git её не
// считает.
func TestMakeDropsTreeOnSignal(t *testing.T) {
	root := gitRepo(t)
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := exec.Command(os.Args[0], "-test.run=TestSignalHelper")
	cmd.Env = append(os.Environ(), "FRESHTREE_HELPER_ROOT="+root, "FRESHTREE_HELPER_READY="+ready)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	for i := 0; i < 600; i++ {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(ready); err != nil {
		t.Fatal("помощник не выложил дерево за отведённое время")
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	// Прибравшись, процесс обязан уйти тем же сигналом. Позвавший читает
	// причину смерти по коду выхода, и подмена её на свой код выхода выдала бы
	// убитый прогон за обычный отказ.
	st, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !st.Signaled() || st.Signal() != syscall.SIGTERM {
		t.Fatalf("помощник ушёл не сигналом TERM: %v", cmd.ProcessState)
	}
	if wl := gitT(t, root, "worktree", "list"); strings.Count(wl, "\n") != 0 {
		t.Fatalf("оборванный прогон оставил запись о дереве:\n%s", wl)
	}
	tmp, err := os.ReadFile(ready)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(string(tmp))); err == nil {
		t.Fatalf("оборванный прогон оставил каталог %s", filepath.Dir(string(tmp)))
	}
}

// TestSignalHelper это не тест, а тело помощника для теста выше: он
// выкладывает дерево и ждёт сигнала. Прогон без переменных окружения помощника
// проходит мимо.
func TestSignalHelper(t *testing.T) {
	root := os.Getenv("FRESHTREE_HELPER_ROOT")
	ready := os.Getenv("FRESHTREE_HELPER_READY")
	if root == "" || ready == "" {
		t.Skip("помощник поднимается своим тестом")
	}
	sha := gitT(t, root, "rev-parse", "HEAD")
	tree, _, _, err := Make(root, sha, "freshtree-signal-")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(tree), OwnerFile)); err != nil {
		t.Fatalf("метки владельца нет: %v", err)
	}
	if err := os.WriteFile(ready, []byte(tree), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Minute)
}

// Замечание ревью DK-968: префиксы названы один раз, и зовущие берут строку из
// перечня. Литерал в вызове прошёл бы мимо уборки навсегда, потому что каталог
// с незнакомым именем и без метки она не смотрит вовсе.
func TestCallersTakePrefixFromList(t *testing.T) {
	names := map[string]string{
		"freshtree.MergePrefix":    MergePrefix,
		"freshtree.RegcheckPrefix": RegcheckPrefix,
		"freshtree.RehearsePrefix": RehearsePrefix,
	}
	if len(names) != len(Prefixes) {
		t.Fatalf("сторож знает %d префиксов, а в перечне их %d", len(names), len(Prefixes))
	}
	call := regexp.MustCompile(`freshtree\.(?:Make|Start)\(([^)]*)\)`)
	seen := 0
	err := filepath.WalkDir(filepath.Join("..", "..", "tools"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range call.FindAllStringSubmatch(string(data), -1) {
			args := strings.Split(m[1], ",")
			arg := strings.TrimSpace(args[len(args)-1])
			seen++
			if _, ok := names[arg]; !ok {
				t.Errorf("%s: префикс прогона задан как %s, а не строкой перечня freshtree", path, arg)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen == 0 {
		t.Fatal("вызовов freshtree в tools не нашлось: сторож ослеп")
	}
}
