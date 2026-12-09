package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestAttemptLockHelper(t *testing.T) {
	root := os.Getenv("SHIP_LOCK_TEST_ROOT")
	if root == "" {
		return
	}
	unlock, err := acquireLock(root, "second ship")
	if err == nil {
		unlock()
		t.Fatal("второй запуск взял замок")
	}
	if !errors.Is(err, errLockBusy) {
		t.Fatalf("неожиданный отказ: %v", err)
	}
}

func TestMachineDeployCreatesLockWithoutDevkit(t *testing.T) {
	for _, mode := range []string{"ship", "merge"} {
		t.Run(mode, func(t *testing.T) {
			var root string
			if mode == "ship" {
				root = attemptTrain(t)
			} else {
				root, _ = setup(t, rowInProg, "")
				branchWithFix(t, root)
			}
			if err := os.RemoveAll(filepath.Join(root, ".devkit")); err != nil {
				t.Fatal(err)
			}
			command := "SHIP_LOCK_TEST_ROOT=" + strconv.Quote(root) + " " + strconv.Quote(os.Args[0]) + " -test.run=^TestAttemptLockHelper$"
			var err error
			if mode == "ship" {
				_, err = cmdShip(root, ShipParams{Deploy: command})
			} else {
				_, err = cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Deploy: command})
			}
			if err != nil {
				t.Fatalf("выкат или проверка замка: %v", err)
			}
		})
	}
}
