package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAttestRepairUsesPinnedKeyBeforePublishing(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("key-changed=%t", changed), func(t *testing.T) {
			repair, service, profilePath := runtimeRepairFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			service.Source, service.Standards = initRuntimeMirror(t), repoRoot(t)
			service.State = t.TempDir()
			pin, err := service.initKey(ctx)
			if err != nil {
				t.Fatal(err)
			}
			project := service.projectID()
			originalSocket := service.Socket
			keyPath := filepath.Join(repair.profileDirectory(), project+".allowed_signers")
			writeRepairFixture(t, keyPath, []byte(pin+"\n"))
			if changed {
				service.State = t.TempDir()
				if _, err := service.initKey(ctx); err != nil {
					t.Fatal(err)
				}
			}
			socketDir, err := os.MkdirTemp("/tmp", "dk-repair-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(socketDir)
			service.Socket = filepath.Join(socketDir, "r.sock")
			listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: service.Socket, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			assignments := testRuntimeAssignments(t, service.State, 0)
			served := make(chan error, 1)
			go func() {
				conn, err := listener.AcceptUnix()
				if err == nil {
					service.handle(ctx, conn, assignments)
				}
				served <- err
			}()
			probed := false
			message, err := repair.apply(project, *service.RequesterUID, func(candidate localRuntimeCandidate) error {
				probed = true
				if _, err := os.Lstat(profilePath); !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("профиль опубликован до пробы: %v", err)
				}
				candidate.profile.Socket = service.Socket
				return candidate.verifyProbe()
			})
			if !probed {
				t.Fatal("восстановление пропустило пробу")
			}
			if changed {
				if err == nil || !strings.Contains(err.Error(), "не подтвердила закреплённый ключ") || message != "" {
					t.Fatalf("смена ключа: %q, %v", message, err)
				}
				if _, err := os.Lstat(profilePath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("создан профиль для нового ключа: %v", err)
				}
			} else {
				if err != nil || !strings.Contains(message, "восстановлен профиль") {
					t.Fatalf("восстановление: %q, %v", message, err)
				}
				body, err := os.ReadFile(profilePath)
				var got map[string]string
				if err != nil || json.Unmarshal(body, &got) != nil || len(got) != 3 || got["mode"] != "local" ||
					got["runner"] != service.Runner || got["socket"] != originalSocket {
					t.Fatalf("восстановлен неверный профиль: %s, %v", body, err)
				}
			}
			if err := <-served; err != nil {
				t.Fatal(err)
			}
			if body, err := os.ReadFile(keyPath); err != nil || string(body) != pin+"\n" {
				t.Fatalf("изменилось закреплённое доверие: %s, %v", body, err)
			}
		})
	}
}

func TestAttestRepairSkipsProfilesOutsideLocalRecovery(t *testing.T) {
	for _, condition := range []string{"existing", "team", "no-pin", "external", "wrong-client"} {
		t.Run(condition, func(t *testing.T) {
			repair, service, profilePath := runtimeRepairFixture(t)
			project := service.projectID()
			pin := filepath.Join(repair.profileDirectory(), project+".allowed_signers")
			writeRepairFixture(t, pin, []byte(service.Runner+` namespaces="devkit-style-001" ssh-ed25519 test`+"\n"))
			requester := *service.RequesterUID
			switch condition {
			case "existing":
				writeRepairFixture(t, profilePath, []byte("существующий профиль\n"))
			case "team":
				writeRepairFixture(t, filepath.Join(repair.profileDirectory(), project+".known_hosts"), []byte("закреплённый ключ узла\n"))
			case "no-pin":
				if err := os.Remove(pin); err != nil {
					t.Fatal(err)
				}
			case "external":
				if err := os.Remove(filepath.Join(repair.settings, "style-services", project+".json")); err != nil {
					t.Fatal(err)
				}
			case "wrong-client":
				requester++
			}
			status, err := repair.apply(project, requester, func(localRuntimeCandidate) error {
				t.Fatal("отправлена проба для случая вне восстановления")
				return nil
			})
			if (err != nil) != (condition == "wrong-client") || status != "" {
				t.Fatalf("результат пропуска: %q, %v", status, err)
			}
			body, err := os.ReadFile(profilePath)
			if condition == "existing" {
				if err != nil || string(body) != "существующий профиль\n" {
					t.Fatalf("изменился имеющийся профиль: %s, %v", body, err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("появился неожиданный профиль: %s, %v", body, err)
			}
		})
	}
}

func runtimeRepairFixture(t *testing.T) (localRuntimeRepair, runtimeService, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repair := localRuntimeRepair{settings: filepath.Join(root, "devkit"), owner: uint32(os.Geteuid())}
	uid := uint32(501)
	service := runtimeService{Origin: "https://example.invalid/review", TaskPrefix: "XR", RequesterUID: &uid}
	project := service.projectID()
	service.Runner = "devkit-rt-" + project[:16]
	setupRuntimeServicePaths(&service, project)
	body, err := json.Marshal(service)
	if err != nil {
		t.Fatal(err)
	}
	writeRepairFixture(t, filepath.Join(repair.settings, "style-services", project+".json"), body)
	writeRepairFixture(t, filepath.Join(repair.profileDirectory(), project+".managed"), []byte("managed\n"))
	return repair, service, filepath.Join(repair.profileDirectory(), project+".json")
}

func writeRepairFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}
