package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShipDeployAttemptRejectsMainDrift(t *testing.T) {
	root := attemptTrain(t)
	attachAttemptOrigin(t, root)
	sha := gitT(t, root, "rev-parse", "main")
	marker := filepath.Join(root, ".git", "install-count")
	hook := filepath.Join(root, ".git", "hooks", "pre-push")
	script := "#!/bin/sh\nrm .git/hooks/pre-push\necho changed > drift.txt\ngit add drift.txt\ngit -c commit.gpgsign=false commit -m 'feat: XR-099 drift' >/dev/null\n"
	if err := os.WriteFile(hook, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	_, err := cmdShip(root, ShipParams{Deploy: "touch " + marker, Push: true})
	if err == nil || !strings.Contains(err.Error(), "изменился после выбора состава") {
		t.Fatalf("дрейф не остановил выкат: %v", err)
	}
	if got := gitT(t, root, "rev-parse", "main"); got == sha {
		t.Fatal("хук не изменил main")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("установка запущена: %v", err)
	}
	if _, err := os.Stat(testAttemptPath(root)); !os.IsNotExist(err) {
		t.Fatalf("записана попытка со смешанным составом: %v", err)
	}
}
