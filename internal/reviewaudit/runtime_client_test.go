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
	if err != nil || p.Mode != "team" || p.Project != project || p.KnownHosts != path+".known_hosts" {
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
}
