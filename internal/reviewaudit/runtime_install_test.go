package reviewaudit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallManagedRuntimeProfileRepairsPartialInstallWithoutChangingTrust(t *testing.T) {
	root := t.TempDir()
	system := t.TempDir()
	gitT(t, root, "init", "-q")
	const origin = "https://example.invalid/team"
	gitT(t, root, "remote", "add", "origin", origin)
	pub, err := os.ReadFile(nameRuntimeTestKey(t) + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Join(strings.Fields(string(pub))[:2], " ")
	b := runtimeProfileBundle{
		Origin: origin, PublicKey: key, KnownHosts: "review.example.invalid " + key,
		Profile: RuntimeClient{Mode: "team", Runner: "reviewer", User: "requests", Host: "review.example.invalid", Port: 22},
	}
	install := func() error {
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		_, err = installRuntimeProfile(system, uint32(os.Getuid()), data)
		return err
	}
	if err := install(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(system, managedTrustDir)
	base := filepath.Join(dir, RuntimeProjectID(origin))
	if err := os.Remove(base + ".known_hosts"); err != nil {
		t.Fatal(err)
	}
	if err := install(); err != nil {
		t.Fatalf("повтор не восстановил недостающий файл: %v", err)
	}
	p, err := loadRuntimeClient(system, uint32(os.Getuid()), root)
	if err != nil || p.Mode != "team" || p.Runner != "reviewer" {
		t.Fatalf("установленный профиль: %+v, %v", p, err)
	}
	pub, err = os.ReadFile(nameRuntimeTestKey(t) + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	b.PublicKey = strings.Join(strings.Fields(string(pub))[:2], " ")
	if err := install(); err == nil || !strings.Contains(err.Error(), "уже отличается") {
		t.Fatalf("смена ключа без подтверждения: %v", err)
	}
	list, err := os.ReadFile(base + ".allowed_signers")
	if err != nil || !strings.Contains(string(list), key) || strings.Contains(string(list), b.PublicKey) {
		t.Fatalf("заменён открытый ключ: %v", err)
	}
}
