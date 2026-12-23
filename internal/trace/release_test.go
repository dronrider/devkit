package trace

import (
	"os"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/runsguard"
)

func TestMain(m *testing.M) { os.Exit(runsguard.Guard(m)) }

func TestVerifySmokeFollowsReleaseApplicability(t *testing.T) {
	root := gitRepo(t)
	for _, test := range []struct {
		ref, want string
	}{
		{"main", "отметки smoke"},
		{"dk-x", "нет записи прогона"},
	} {
		sha, err := git(root, "rev-parse", test.ref)
		if err != nil {
			t.Fatal(err)
		}
		ctx := Ctx{Root: root, ID: "DK-101",
			Doc: "## Выкат\n\n- Слито: " + sha + "\n\n## Проверка\n\nВывод сценария.\n"}
		if err := VerifyWithSources(ctx, nil, nil); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: ждали %q, получили %v", test.ref, test.want, err)
		}
	}
}
