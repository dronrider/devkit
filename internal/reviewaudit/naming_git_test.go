package reviewaudit

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNameGitTagWrite(t *testing.T) {
	const command = `gitrun.Run(root, []string{
    "push", "--no-mirror", "--no-follow-tags", "--recurse-submodules=no",
    "--force-with-lease=" + d.ref + ":", "--", remote, d.commit + ":" + d.ref,
   }, 0)`
	const code = `package sample
import "github.com/dronrider/devkit/internal/gitrun"
type publishMode uint8
const (
 verifyTag publishMode = iota
 publishMissing
)
func dispatch(action, root, remote, revision string) {
 switch action {
 case "send":
  publishTag(root, remote, revision, publishMissing)
 }
}
func publishTag(root, remote, revision string, mode publishMode) {
 d := struct { ref, commit string }{ref: "refs/tags/material/" + revision, commit: revision}
 if remote != "" && mode == publishMissing {
  _, _ = ` + command + `
 }
}
`
	type shape struct {
		Code, Command, Remote, Ref, Commit, Mode string
		RevisionArg                              string
	}
	for _, tc := range []struct {
		name string
		edit func(*shape)
		want string
	}{
		{name: "one operation through command dispatcher"},
		{name: "wrong command", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `"push"`, `"fetch"`, 1)
		}, want: "proof.effect"},
		{name: "different import", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "github.com/dronrider/devkit", "example.net/mirror", 1)
		}, want: "proof.effect"},
		{name: "wrong remote", edit: func(s *shape) { s.Remote = `"origin"` }, want: "remote"},
		{name: "wrong ref", edit: func(s *shape) { s.Ref = `"refs/tags/other"` }, want: "refspec"},
		{name: "wrong commit", edit: func(s *shape) { s.Commit = `"HEAD"` }, want: "refspec"},
		{name: "remote substituted in source", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `"--", remote,`, `"--", "mirror",`, 1)
		}, want: "remote"},
		{name: "ref substituted in source", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `d.commit + ":" + d.ref`, `d.commit + ":" + "refs/tags/other"`, 1)
		}, want: "refspec"},
		{name: "commit substituted in source", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `d.commit + ":" + d.ref`, `"HEAD" + ":" + d.ref`, 1)
		}, want: "refspec"},
		{name: "deletion refspec", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `d.commit + ":" + d.ref`, `":" + d.ref`, 1)
		}, want: "refspec"},
		{name: "literal refspec", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `"--force-with-lease=" + d.ref + ":", `, "", 1)
			s.Command = strings.Replace(s.Command, `d.commit + ":" + d.ref`, `"HEAD:refs/tags/test"`, 1)
			s.Commit, s.Ref = `"HEAD"`, `"refs/tags/test"`
		}},
		{name: "branch instead of tag", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "refs/tags/material/", "refs/heads/material/", 1)
		}, want: "refs/tags/"},
		{name: "extra refspec", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `d.commit + ":" + d.ref,`, `d.commit + ":" + d.ref, "HEAD:refs/heads/main",`, 1)
		}, want: "proof.effect"},
		{name: "empty commit field deletes tag", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "commit: revision", `commit: ""`, 1)
		}, want: "коммит"},
		{name: "force marker without a commit also deletes tag", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "commit: revision", `commit: "+"`, 1)
		}, want: "коммит"},
		{name: "dynamic commit without creation lease", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `"--force-with-lease=" + d.ref + ":", `, "", 1)
		}, want: "динамического коммита"},
		{name: "wildcard commit is not a single refspec", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "commit: revision", `commit: "refs/tags/*"`, 1)
		}, want: "коммит"},
		{name: "wildcard destination", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, `"refs/tags/material/" + revision`, `"refs/tags/material/*"`, 1)
		}, want: "refs/tags/"},
		{name: "ref expression is evaluated twice", edit: func(s *shape) {
			s.Ref = `"refs/tags/volatile/" + next()`
			s.Command = strings.ReplaceAll(s.Command, "d.ref", "("+s.Ref+")")
		}, want: "устойчивую ссылку"},
		{name: "empty commit comes from caller", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "remote, revision, publishMissing)", `remote, "", publishMissing)`, 1)
			s.RevisionArg = `""`
		}, want: "коммит"},
		{name: "empty remote cannot publish", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `"--", remote,`, `"--", "",`, 1)
			s.Remote = `""`
		}, want: "remote"},
		{name: "contradictory branches", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "  publishTag(root, remote, revision, publishMissing)", `  if remote == "" {
   if remote != "" {
    publishTag(root, remote, revision, publishMissing)
   }
  }`, 1)
		}, want: "достижим"},
		{name: "switch branch contradicts nested condition", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "  publishTag(root, remote, revision, publishMissing)", `  if action != "send" {
   publishTag(root, remote, revision, publishMissing)
  }`, 1)
		}, want: "вложенные ветви"},
		{name: "nested condition uses alias", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, ` switch action {
 case "send":
  publishTag(root, remote, revision, publishMissing)
 }`, ` if remote == "" {
  sameRemote := remote
  if sameRemote != "" {
   publishTag(root, remote, revision, publishMissing)
  }
 }`, 1)
		}, want: "вложенные ветви"},
		{name: "single condition uses unknown local alias", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, ` switch action {
 case "send":
  publishTag(root, remote, revision, publishMissing)
 }`, ` sameRemote := remote
 if remote == "" && sameRemote != "" {
  publishTag(root, remote, revision, publishMissing)
 }`, 1)
		}, want: "условие"},
		{name: "assignment after returning guard in a switch case", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "  publishTag(root, remote, revision, publishMissing)", `  if remote == "" { return }
  remote = "origin"
  publishTag(root, remote, revision, publishMissing)`, 1)
		}},
		{name: "guard follows a returning branch", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, " if remote !=", ` if remote != "" { return }
 if remote !=`, 1)
		}, want: "достижим"},
		{name: "local flag stops publication", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, ` if remote != "" &&`, ` enabled := false
 if enabled &&`, 1)
		}, want: "достижим"},
		{name: "opaque function guard cannot prove reachability", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, ` if remote != "" &&`, ` if func() bool { return false }() &&`, 1)
		}, want: "достижим"},
		{name: "early return on empty remote", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, " if remote !=", ` if remote == "" { return }
 if remote !=`, 1)
		}},
		{name: "dry run", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `"--no-mirror"`, `"--dry-run"`, 1)
		}, want: "proof.effect"},
		{name: "wrong lease", edit: func(s *shape) {
			s.Command = strings.Replace(s.Command, `"--force-with-lease=" + d.ref + ":"`, `"--force-with-lease=refs/tags/other:"`, 1)
		}, want: "proof.effect"},
		{name: "read-only mode", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "revision, publishMissing)", "revision, verifyTag)", 1)
			s.Mode = "verifyTag"
		}, want: "достижим"},
		{name: "constant switch elsewhere", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "switch action", `switch "inspect"`, 1)
		}, want: "достижим"},
		{name: "substituted binding", edit: func(s *shape) {
			s.Mode = "verifyTag"
		}, want: "bindings"},
		{name: "shadowed callee", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, " switch action", " publishTag := func(string, string, string, publishMode) {}\n switch action", 1)
		}, want: "calls"},
		{name: "never-invoked closure", edit: func(s *shape) {
			s.Code = strings.Replace(s.Code, "  publishTag(root, remote, revision, publishMissing)", "  _ = func() {\n   publishTag(root, remote, revision, publishMissing)\n  }", 1)
		}, want: "достижим"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := shape{Code: code, Command: command, Remote: "remote", Ref: "d.ref", Commit: "d.commit", Mode: "publishMissing", RevisionArg: "revision"}
			if tc.edit != nil {
				tc.edit(&s)
			}
			s.Code = strings.Replace(s.Code, command, s.Command, 1)
			source, at := nameCurrentProofFixture(t, s.Code)
			input := map[string]any{
				"check": "writes", "result": "checked",
				"object_comparison": map[string]any{
					"expected": []string{"dispatch"}, "actual": "tag", "actual_at": "@gitrun.Run",
					"proof": map[string]any{
						"expression": s.Command, "effect": map[string]string{"kind": "git_tag", "remote": s.Remote},
						"words": []NameProofWord{{
							Word: "dispatch", Role: "context", Fact: ReviewFact{
								Location: "@publishTag(root", Quote: "publishTag(root",
								Value: "publishTag", Text: "Диспетчер вызывает публикацию.",
							},
						}},
					},
				},
				"write_evidence": map[string]any{
					"word": "dispatch", "target": s.Ref, "value": s.Commit, "write_at": "@gitrun.Run",
					"calls": []NameWriteCall{{
						At: "@publishTag(root", Declaration: "@func publishTag",
						Bindings: []NameCallBinding{{"root", "root"}, {"remote", "remote"}, {"revision", s.RevisionArg}, {"mode", s.Mode}},
					}},
				},
			}
			body, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			e := namingWire(t, string(body), at)
			assertTargetCheck(t, checkNameEntry(e, at("func dispatch"), []string{"dispatch"}, source), tc.want)
		})
	}
}

func TestNameGitTagWritePrecludesReadOnly(t *testing.T) {
	source, at := nameCurrentProofFixture(t, `package sample
import "github.com/dronrider/devkit/internal/gitrun"
func publish(write bool) {
 if write {
  gitrun.Run(".", []string{"push", "--", "origin", "HEAD:refs/tags/material"}, 0)
 }
}
func verifyOnly() { publish(false) }
func allowWrite() { publish(true) }
func follow(value string) {
 if value == "other" { publish(true) }
 if len(value) > 8 { return }
 follow(value + "x")
}
func recursive() { follow("") }
func read() {
 gitrun.Run(".", []string{"ls-remote", "--", "origin", "refs/tags/material"}, 0)
}
`)
	e := Evidence{Check: "writes", Result: "not_applicable"}
	assertTargetCheck(t, checkNameObjectNoWrites(e, at("func publish"), []string{"publish"}, source), "git push")
	assertTargetCheck(t, checkNameObjectNoWrites(e, at("func read"), []string{"read"}, source), "")
	assertTargetCheck(t, checkNameObjectNoWrites(e, at("func verifyOnly"), []string{"verify", "Only"}, source), "")
	assertTargetCheck(t, checkNameObjectNoWrites(e, at("func allowWrite"), []string{"allow", "Write"}, source), "git push")
	assertTargetCheck(t, checkNameObjectNoWrites(e, at("func recursive"), []string{"recursive"}, source), "git push")
}

func TestNameNoWritesResolvesCloseReceiver(t *testing.T) {
	source, at := nameCurrentProofFixture(t, `package sample
import "os"
type stagingBoard struct { path string }
func (b *stagingBoard) Close() error { return os.RemoveAll(b.path) }
type otherBoard struct{}
func (b *otherBoard) Close() error { return nil }
func closeFile(path string) error {
 f, err := os.Open(path)
 if err != nil { return err }
 return f.Close()
}
func closeOther() error {
 b := &otherBoard{}
 return b.Close()
}
func removeStagingBoard() error {
 b := &stagingBoard{path: "staging"}
 return b.Close()
}
`)
	e := Evidence{Check: "writes", Result: "not_applicable"}
	for _, scenario := range []struct{ fn, want string }{
		{"closeFile", ""}, {"closeOther", ""}, {"removeStagingBoard", "RemoveAll"},
	} {
		t.Run(scenario.fn, func(t *testing.T) {
			assertTargetCheck(t, checkNameObjectNoWrites(e, at("func "+scenario.fn), identifierWords(scenario.fn), source), scenario.want)
		})
	}
}

func TestNameGitPathFollowReturnsNext(t *testing.T) {
	source, at := nameCurrentProofFixture(t, `package sample
func entry() {
 publish("origin")
}
func publish(remote string) {}
`)
	g := newQueryGoSource(source)
	entry, err := g.declaration(at("func entry"))
	if err != nil {
		t.Fatal(err)
	}
	path := nameGitPath{g: g, fn: entry, packages: map[queryFunc]*nameStateSource{}}
	next, err := path.follow(NameWriteCall{
		At: at(`publish("origin")`), Declaration: at("func publish"),
		Bindings: []NameCallBinding{{Parameter: "remote", Argument: `"origin"`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if path.fn != entry || len(path.bindings) != 0 || next.fn.node.Name.Name != "publish" {
		t.Fatal("переход должен вернуть другую функцию и сохранить исходный путь")
	}
	remote := next.fn.node.Type.Params.List[0].Names[0].Obj
	if bound := next.bindings[remote]; bound == nil || bound.ExactString() != `"origin"` {
		t.Fatalf("аргумент remote не перенесён: %v", bound)
	}
}
