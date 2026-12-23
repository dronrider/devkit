package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mergeAttemptFixture(t *testing.T, step string) (string, string, string) {
	t.Helper()
	root, _ := setup(t, rowInProg, "")
	branchWithFix(t, root)
	sha := gitT(t, root, "rev-parse", "main^{commit}")
	gitT(t, root, "tag", "--no-sign", "-f", deployTag, sha)
	a := attemptRecord{ID: "previous-attempt", Tasks: []string{"XR-003"}, Base: sha, SHA: sha, Step: step}
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	path := testAttemptPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return root, sha, filepath.Join(root, ".git", "deploy-marker")
}

func TestShipAttemptBlocksMachineDeployAfterLocalMerge(t *testing.T) {
	for _, step := range []string{"installing", "installed"} {
		for _, mode := range []string{"explicit", "configured"} {
			t.Run(step+"/"+mode, func(t *testing.T) {
				root, sha, marker := mergeAttemptFixture(t, step)
				p := MergeParams{ID: "XR-001", Test: "true"}
				if mode == "explicit" {
					p.Deploy = "touch " + marker
				} else {
					addRemote(t, root)
					write(t, root, ".devkit/deploy.local", "deploy = touch "+marker+"\nautonomous = true\n")
				}
				if _, err := cmdMerge(root, p); err != nil {
					t.Fatalf("попытка выката удержала локальное слияние: %v", err)
				}
				local := gitT(t, root, "rev-parse", "main^{commit}")
				if local == sha {
					t.Fatal("локальное слияние не продвинуло main")
				}
				_, err := cmdShip(root, ShipParams{Deploy: p.Deploy})
				if err == nil || !strings.Contains(err.Error(), "previous-attempt") || !strings.Contains(err.Error(), step) {
					t.Fatalf("незавершённая попытка не остановила выкат: %v", err)
				}
				if got := gitT(t, root, "rev-parse", "main^{commit}"); got != local {
					t.Fatalf("выкат изменил main: %s != %s", got, local)
				}
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatalf("установка запущена: %v", err)
				}
			})
		}
	}
}

func TestMergeShipAttemptAllowsTrainAndManual(t *testing.T) {
	for _, mode := range []string{"train", "manual", "completed"} {
		t.Run(mode, func(t *testing.T) {
			step := "installed"
			if mode == "completed" {
				step = "complete"
			}
			root, _, marker := mergeAttemptFixture(t, step)
			p := MergeParams{ID: "XR-001", Test: "true"}
			if mode == "train" {
				p.Train = true
			}
			if mode == "completed" {
				p.Deploy = "touch " + marker
			}
			if _, err := cmdMerge(root, p); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("merge запустил установку: %v", err)
			}
			if mode == "completed" {
				if _, err := cmdShip(root, ShipParams{Deploy: p.Deploy}); err != nil {
					t.Fatal(err)
				}
			}
			_, err := os.Stat(marker)
			if mode == "completed" && err != nil {
				t.Fatalf("установка не выполнена: %v", err)
			}
			if mode != "completed" && !os.IsNotExist(err) {
				t.Fatalf("установка запущена: %v", err)
			}
		})
	}
}

func TestShipAttemptBlocksComponentsAfterLocalMerge(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	writeDeployCfg(t, root, webWorkerCfg(root, false))
	addRemote(t, root)
	componentWorktree(t, root, "xr-001-fix", map[string]string{"web/a.go": "package web\n", "web/a_test.go": "package web\n"})
	sha := gitT(t, root, "rev-parse", "main^{commit}")
	gitT(t, root, "tag", "--no-sign", "-f", deployTag, sha)
	data, err := json.Marshal(attemptRecord{ID: "previous-attempt", Tasks: []string{"XR-003"}, Base: sha, SHA: sha, Step: "installed"})
	if err != nil {
		t.Fatal(err)
	}
	path := testAttemptPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatalf("локальное слияние не прошло: %v", err)
	}
	if _, err := cmdShip(root, ShipParams{}); err == nil || !strings.Contains(err.Error(), "previous-attempt") {
		t.Fatalf("установка компонента не остановлена: %v", err)
	}
	if got := gitT(t, root, "rev-parse", "main^{commit}"); got == sha {
		t.Fatal("локальное слияние не продвинуло main")
	}
	if _, err := os.Stat(filepath.Join(root, "web.marker")); !os.IsNotExist(err) {
		t.Fatalf("компонент запущен: %v", err)
	}
}
