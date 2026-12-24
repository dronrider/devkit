package reviewaudit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedRuntimeClientUsesOnlyProtectedProfile(t *testing.T) {
	const origin = "git@example.invalid:team/review.git"
	root := t.TempDir()
	gitT(t, root, "init", "-q")
	gitT(t, root, "remote", "add", "origin", origin)
	system := t.TempDir()
	project := digest(origin)
	path := filepath.Join(system, managedTrustDir, project)
	owner := uint32(os.Getuid())
	p, err := loadRuntimeClient(system, owner, root)
	if err != nil || p != nil {
		t.Fatalf("системные профили отключены: %+v, %v", p, err)
	}
	write(t, path+".allowed_signers", "fixture")
	write(t, path+".json", `{"mode":"team","runner":"project-review","host":"example.invalid","user":"review","port":22}`)
	if _, err := loadRuntimeClient(system, owner, root); err == nil || !strings.Contains(err.Error(), ".known_hosts") {
		t.Fatalf("отсутствует закреплённый ключ узла: %v", err)
	}
	write(t, path+".known_hosts", "fixture")
	p, err = loadRuntimeClient(system, owner, root)
	if err != nil || p.Mode != "team" || p.ProjectID != project || p.KnownHosts != path+".known_hosts" {
		t.Fatalf("командный профиль: %+v, %v", p, err)
	}
	write(t, path+".json", `{"mode":"team","runner":"project-review","host":"-F/etc/passwd","user":"review","port":22}`)
	if _, err := loadRuntimeClient(system, owner, root); err == nil {
		t.Fatal("принято недопустимое имя узла")
	}
	write(t, path+".json", `{"mode":"local","runner":"project-review","socket":"/var/run/review.sock"}`)
	p, err = loadRuntimeClient(system, owner, root)
	if err != nil || p.Mode != "local" || p.Socket != "/var/run/review.sock" || p.KnownHosts != "" {
		t.Fatalf("локальный профиль: %+v, %v", p, err)
	}
	if err := os.Chmod(path+".json", 0664); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRuntimeClient(system, owner, root); err == nil || !strings.Contains(err.Error(), "защищённый файл") {
		t.Fatalf("профиль с записью для группы должен быть отклонён: %v", err)
	}
}

func TestRuntimeClientNamesInvalidProfileField(t *testing.T) {
	local := RuntimeClient{Mode: "local", Runner: "reviewer", Socket: "/var/run/review.sock"}
	team := RuntimeClient{Mode: "team", Runner: "reviewer", Host: "example.invalid", User: "review", Port: 22}
	for _, tc := range []struct {
		name    string
		profile RuntimeClient
		change  func(*RuntimeClient)
		wanted  string
	}{
		{"относительный сокет", local, func(p *RuntimeClient) { p.Socket = "relative.sock" }, "socket должен быть абсолютным"},
		{"сетевое поле в local", local, func(p *RuntimeClient) { p.Host = "example.invalid" }, "удалите поля host, user и port"},
		{"сокет в team", team, func(p *RuntimeClient) { p.Socket = local.Socket }, "удалите поле socket"},
		{"неверный узел", team, func(p *RuntimeClient) { p.Host = "wrong host" }, "в host укажите имя или IP-адрес"},
		{"неверный порт", team, func(p *RuntimeClient) { p.Port = 0 }, "в port укажите число от 1 до 65535"},
		{"пустая учётная запись", team, func(p *RuntimeClient) { p.User = "" }, "в user укажите учётную запись"},
		{"пустой подписант", local, func(p *RuntimeClient) { p.Runner = "" }, "в runner укажите имя подписанта"},
		{"неизвестный режим", local, func(p *RuntimeClient) { p.Mode = "invalid" }, "в mode укажите local или team"},
		{"несколько ошибок local", local, func(p *RuntimeClient) {
			p.Socket, p.Host = "relative.sock", "example.invalid"
		}, "socket должен быть абсолютным"},
		{"несколько ошибок team", team, func(p *RuntimeClient) {
			p.Host, p.Port = "wrong host", 0
		}, "в host укажите имя или IP-адрес"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := tc.profile
			tc.change(&profile)
			if err := profile.validate(); err == nil || !strings.Contains(err.Error(), tc.wanted) {
				t.Fatalf("ожидалась диагностика %q, получена %v", tc.wanted, err)
			}
		})
	}
}
