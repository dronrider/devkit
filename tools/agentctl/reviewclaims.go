package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

// A claim is scoped to the evidence of its result or incidental finding.
// An empty open list is an explicit assertion, not the default for missing data.
type reviewClaim struct {
	Statement string          `json:"statement"`
	When      string          `json:"when"`
	Open      []reviewPremise `json:"open"`
}

type reviewPremise struct {
	Fact  string `json:"fact"`
	Check string `json:"check"`
}

// Legacy states stored free text. Keep it readable, but never infer a
// verification method for a new submission from that text.
func (p *reviewPremise) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		*p = reviewPremise{}
		return json.Unmarshal(data, &p.Fact)
	}
	type fields reviewPremise
	return decodeReviewJSON(bytes.NewReader(data), "open", (*fields)(p))
}

type claimGroup struct {
	label    string
	claims   []reviewClaim
	evidence []assignmentInput
}

func (r reviewReply) claimGroups() []claimGroup {
	var groups []claimGroup
	for i, v := range r.Results {
		groups = append(groups, claimGroup{fmt.Sprintf("results[%d]", i), v.Claims, v.Evidence})
	}
	for i, v := range r.Findings {
		groups = append(groups, claimGroup{fmt.Sprintf("findings[%d]", i), v.Claims, v.Evidence})
	}
	return groups
}

func (g claimGroup) validate(required bool) error {
	if required && len(g.claims) == 0 {
		return fmt.Errorf("%s: отсутствуют утверждения", g.label)
	}
	for i, c := range g.claims {
		if strings.TrimSpace(c.Statement) == "" || strings.TrimSpace(c.When) == "" || c.Open == nil || len(g.evidence) == 0 {
			return fmt.Errorf("%s.claims[%d]: нужны утверждение, условие, список предпосылок и свидетельство", g.label, i)
		}
		for _, p := range c.Open {
			if strings.TrimSpace(p.Fact) == "" || strings.TrimSpace(p.Check) == "" || strings.EqualFold(strings.TrimSpace(p.Fact), strings.TrimSpace(p.Check)) {
				return fmt.Errorf("%s.claims[%d]: нужны отдельные факт и способ проверки", g.label, i)
			}
		}
	}
	return nil
}

// The read-only route references the intact reply by index. It cannot accept
// evidence. Missing information increases the lead's work, never coverage.
func (r reviewReply) claimRoutes(job reviewAssignment) string {
	if !job.Review.RequireClaims {
		return ""
	}
	var inspect, challenge, missing []string
	for _, g := range r.claimGroups() {
		if g.validate(true) != nil {
			missing = append(missing, g.label)
			continue
		}
		for i, c := range g.claims {
			ref := fmt.Sprintf("%s.claims[%d]", g.label, i)
			if len(c.Open) > 0 {
				inspect = append(inspect, ref)
			}
			challenge = append(challenge, ref)
		}
	}
	if len(r.Results) == 0 {
		missing = append(missing, "results")
	}
	var out strings.Builder
	for _, part := range []struct {
		action string
		refs   []string
	}{
		{"Самостоятельно восстанови условия и выводы", missing},
		{"Проверь каждую предпосылку open или оставь вопрос открытым", inspect},
		{"Независимо проверь границы when и найди контрпример", challenge},
	} {
		if len(part.refs) > 0 {
			fmt.Fprintf(&out, "\n%s (%s).", part.action, strings.Join(part.refs, ", "))
		}
	}
	return out.String()
}

// Keep each unverified prerequisite distinct even when two claims refer to
// the same line. Existing dependency gates and refresh rules apply to it.
func (r reviewReply) claimDependencies() []reviewaudit.DelegationFollowUpItem {
	var items []reviewaudit.DelegationFollowUpItem
	for _, g := range r.claimGroups() {
		for i, c := range g.claims {
			for _, premise := range c.Open {
				item := reviewaudit.DelegationFollowUpItem{Kind: "dependency", Text: fmt.Sprintf("%s.claims[%d] %s (при %s). Предпосылка %s. Способ проверки %s", g.label, i, c.Statement, c.When, premise.Fact, premise.Check)}
				for _, e := range g.evidence {
					item.Evidence = append(item.Evidence, reviewaudit.DelegationEvidence(e))
				}
				items = append(items, item)
			}
		}
	}
	return items
}
