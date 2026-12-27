package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/dronrider/devkit/internal/gitrun"
)

// The index is a navigation aid. A citation never proves coverage and is
// never used as a filename for reading or as input to a command.
func (s reviewStore) reviewRoutes(job reviewAssignment, final string) (string, error) {
	scope := job.Review.Scope
	names, err := gitrun.RunRaw(s.tree, []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-z", scope.BaseSHA, scope.HeadSHA, "--"}, gitrun.DefaultTimeout)
	if err != nil {
		return "", err
	}
	refs := map[string][]int{}
	// Only decode the first JSON object. A separately forwarded alert may follow it.
	var reply reviewReply
	var claims string
	if err := json.NewDecoder(strings.NewReader(final)).Decode(&reply); err == nil {
		claims = reply.claimRoutes(job)
		collect := func(evidence []assignmentInput) {
			for _, e := range evidence {
				i := strings.LastIndexByte(e.Source, ':')
				if i <= 0 || e.Version != scope.HeadSHA {
					continue
				}
				line, err := strconv.Atoi(e.Source[i+1:])
				if err == nil && line > 0 {
					refs[e.Source[:i]] = append(refs[e.Source[:i]], line)
				}
			}
		}
		for _, r := range reply.Results {
			collect(r.Evidence)
		}
		for _, f := range reply.Findings {
			collect(f.Evidence)
		}
	}
	if job.Review.RequireClaims && claims == "" {
		claims = "\nФорма неполна. Восстанови весь вопрос и его предпосылки самостоятельно."
	}
	var explore, verify strings.Builder
	for _, path := range strings.Split(names, "\x00") {
		if path == "" {
			continue
		}
		lines := refs[path]
		if len(lines) == 0 {
			fmt.Fprintf(&explore, "%q\n", path)
			continue
		}
		slices.Sort(lines)
		fmt.Fprintf(&verify, "%q %v\n", path, slices.Compact(lines))
	}
	return claims + "\nИзменения без ссылок на HEAD в ответе, исследуй самостоятельно:\n" + explore.String() +
		"\nИзменения со ссылками помощника, сверь строки и проверь остальные участки:\n" + verify.String(), nil
}
