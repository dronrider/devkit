package publication

import (
	"path/filepath"
	"testing"
)

func TestPublishedTagUsesSamePinnedPushEndpointAsMain(t *testing.T) {
	for _, split := range []bool{false, true} {
		name := "rewrite"
		if split {
			name = "split-fetch-push"
		}
		t.Run(name, func(t *testing.T) {
			root, target, base := repo(t)
			decoy := filepath.Join(t.TempDir(), "decoy.git")
			testGit(t, root, "clone", "--bare", target, decoy)
			ref := "refs/tags/deployed"
			testGit(t, target, "update-ref", ref, base)
			testGit(t, decoy, "update-ref", ref, base)

			alias := "fixture-1841:primary"
			testGit(t, root, "config", "url."+target+".insteadOf", alias)
			testGit(t, root, "config", "url."+decoy+".insteadOf", target)
			if split {
				testGit(t, root, "remote", "set-url", "origin", decoy)
				testGit(t, root, "remote", "set-url", "--push", "origin", alias)
			} else {
				testGit(t, root, "remote", "set-url", "origin", alias)
			}
			sha := commit(t, root, "app.go", "version\n", "XR-005 version")
			sent := publish(t, root, Options{Autonomous: true})
			if sent.Record == nil || atOrigin(t, target) != sha || atOrigin(t, decoy) != base {
				t.Fatalf("publication used the wrong destination: %+v", sent)
			}
			if err := PushReleaseTag(root, *sent.Record, "deployed"); err != nil {
				t.Fatal(err)
			}
			if got := testGit(t, target, "rev-parse", ref); got != sha {
				t.Fatalf("tag on accepting origin: %s, want %s", got, sha)
			}
			if got := testGit(t, decoy, "rev-parse", ref); got != base {
				t.Fatalf("tag unexpectedly changed at other origin: %s", got)
			}
			testGit(t, root, "remote", "set-url", "--push", "origin", decoy)
			if err := PushReleaseTag(root, *sent.Record, "deployed"); err == nil {
				t.Fatal("previous publication authorized a tag push to a different destination")
			}
		})
	}
}
