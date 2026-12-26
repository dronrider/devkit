package plannext

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/trace"
)

// StageRecovery copies only the current run's facts and the test records
// verified against the current tree. The link token isolates incomplete writes.
func StageRecovery(l tasklink.Link) error {
	s, err := loadWithBoardLock(l.Clone.Root, l.ID, drafttx.TryAcquireSnapshot)
	if err != nil {
		return err
	}
	if s.snapshot == nil || s.fatal.state != "" || s.section == "archive" || s.section == "backlog" {
		return fmt.Errorf("сверьте действующий план и строку %s в %s: %s", l.ID, l.Clone.Root, s.evaluate().Reason.Message)
	}
	s.facts.Version = 1
	raw, err := json.Marshal(s.facts)
	if err != nil {
		return err
	}
	if err := drafttx.WriteLocal(filepath.Join(l.Dir(), "facts.json"), raw); err != nil {
		return err
	}
	if !s.hasTaskTree || s.subject == "" {
		return nil
	}
	for _, step := range s.snapshot.Current().Template.Stages {
		if step.Trace != trace.WordTests && step.Trace != trace.WordRegcheck {
			continue
		}
		result, err := trace.ReadScopedRunResult(s.root, step.Trace, s.testScope(step), s.subject)
		if err != nil {
			return err
		}
		if result == trace.RunMissing {
			continue
		}
		scope := digest(l.Token, s.id, s.track(), step.Key)
		if err := trace.StoreScopedRunResultAt(l.Chat.Root, s.ctx.LogRoot, step.Trace, scope, s.subject, result); err != nil {
			return err
		}
	}
	return nil
}
