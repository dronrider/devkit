package reviewaudit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallManagedRuntimeProfileNamesInvalidBundleFields(t *testing.T) {
	pub, err := os.ReadFile(nameRuntimeTestKey(t) + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Join(strings.Fields(string(pub))[:2], " ")
	for _, tc := range []struct {
		name, field, mode, publicKey, knownHosts string
	}{
		{"empty key", "public_key", "team", "", ""},
		{"invalid key", "public_key", "team", "ssh-ed25519 invalid", ""},
		{"missing host key", "known_hosts", "team", key, ""},
		{"different host", "known_hosts", "team", key, "other.example.invalid " + key},
		{"different port", "known_hosts", "team", key, "[review.example.invalid]:2222 " + key},
		{"invalid host key", "known_hosts", "team", key, "review.example.invalid ssh-ed25519 invalid"},
		{"revoked host key", "known_hosts", "team", key, "@revoked review.example.invalid " + key},
		{"unexpected host key", "known_hosts", "local", key, "review.example.invalid " + key},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := RuntimeClient{Mode: tc.mode, Runner: "reviewer"}
			if tc.mode == "team" {
				profile.User, profile.Host, profile.Port = "requests", "review.example.invalid", 22
			} else {
				profile.Socket = "/run/devkit/review.sock"
			}
			const origin = "https://example.invalid/team"
			data, err := json.Marshal(runtimeProfileBundle{
				Origin: origin, PublicKey: tc.publicKey, KnownHosts: tc.knownHosts, Profile: profile,
			})
			if err != nil {
				t.Fatal(err)
			}
			system := t.TempDir()
			reject := func() {
				t.Helper()
				if _, err := installRuntimeProfile(system, uint32(os.Getuid()), data); err == nil || !strings.HasPrefix(err.Error(), tc.field+":") {
					t.Fatalf("диагностика для %s: %v", tc.field, err)
				}
			}
			reject()
			if entries, err := os.ReadDir(system); err != nil || len(entries) != 0 {
				t.Fatalf("отказ изменил системный каталог: %v, %v", entries, err)
			}
			dir := filepath.Join(system, managedTrustDir)
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			name := RuntimeProjectID(origin) + ".allowed_signers"
			trust := filepath.Join(dir, name)
			approved := "reviewer namespaces=\"devkit-style-001\" " + key + "\n"
			if err := os.WriteFile(trust, []byte(approved), 0644); err != nil {
				t.Fatal(err)
			}
			reject()
			current, err := os.ReadFile(trust)
			if err != nil || string(current) != approved {
				t.Fatalf("отказ изменил действующий список доверия: %v", err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != name {
				t.Fatalf("отказ изменил файлы профиля: %v, %v", entries, err)
			}
		})
	}
}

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
		Origin: origin, PublicKey: key, KnownHosts: "[review.example.invalid]:2222 " + key,
		Profile: RuntimeClient{Mode: "team", Runner: "reviewer", User: "requests", Host: "Review.Example.Invalid", Port: 2222},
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
