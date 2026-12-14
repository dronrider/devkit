package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/draftproposal"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/trace"
	"github.com/dronrider/devkit/internal/uigate"
)

func validatePreparedUI(root string, board *Board, proposals []draftproposal.Proposal) error {
	cards := make(map[string]draftproposal.Proposal, len(proposals))
	for _, p := range proposals {
		cards[p.ID] = p
	}
	for _, p := range proposals {
		if p.Status != "" || p.Outcome != "add" {
			continue
		}
		id := preparedTaskID(p)
		if err := validateTaskUI(id, p.Text, false); err != nil {
			return proposalStageError(p.ID, err)
		}
		record, err := uigate.ReadRecord(p.Text)
		if err != nil {
			return proposalStageError(p.ID, err)
		}
		if record == nil || record.Role != uigate.Implementation || record.Basis != uigate.Design {
			continue
		}
		if slices.Contains(p.After, p.ID) || (id != "" && slices.Contains(p.After, id)) {
			return fmt.Errorf("%s: зависимость after ведёт на эту же задачу", p.ID)
		}
		if record.Material != nil && uigate.ProposedDesignApproved(root, id, p.Text) {
			continue
		}
		if board == nil {
			board, err = LoadBoard(boardPath(root))
			if err != nil {
				return err
			}
		}
		if !hasPreparedUIDependency(root, board, cards, p.After, record.ConsentTask) {
			return fmt.Errorf("%s: для реализации по дизайну укажите в after задачу LLD с ролью preparation, приёмкой user и барьером «согласие» или укажите действующий согласованный комплект", p.ID)
		}
	}
	return nil
}

func preparedTaskID(p draftproposal.Proposal) string {
	if p.BoardID != "" {
		return p.BoardID
	}
	if idRe.MatchString(p.ID) {
		return p.ID
	}
	return ""
}

func hasPreparedUIDependency(root string, board *Board, cards map[string]draftproposal.Proposal, after []string, consent string) bool {
	for _, dep := range after {
		if p, ok := cards[dep]; ok {
			if p.Outcome != "add" {
				continue
			}
			switch p.Status {
			case "":
				if (consent == "" || consent == preparedTaskID(p)) && isPreparedUIPredecessor(p) {
					return true
				}
				continue
			case "accepted":
				if p.Result == nil || len(p.Result.IDs) == 0 {
					continue
				}
				dep = p.Result.IDs[0]
			default:
				continue
			}
		}
		if consent != "" && consent != dep {
			continue
		}
		row := board.find(dep)
		if row == nil || row.Type != "LLD" || acceptOf(row.Title) != acceptUser {
			continue
		}
		data, err := os.ReadFile(taskFileAbs(root, dep))
		if err != nil {
			continue
		}
		doc := string(data)
		if hasUIConsentBarrier(doc) && isUIPreparation(doc) {
			return true
		}
	}
	return false
}

func isPreparedUIPredecessor(p draftproposal.Proposal) bool {
	barrier, _, _ := strings.Cut(p.Barrier, ":")
	if p.BoardType != "LLD" || p.Accept != acceptUser || strings.TrimSpace(barrier) != "согласие" {
		return false
	}
	// При заведении строки готовый раздел приёмки сохраняется из описания.
	if _, found, _ := readSectionFromText(p.Text, acceptanceHeading); found && !hasUIConsentBarrier(p.Text) {
		return false
	}
	return isUIPreparation(p.Text)
}

func hasUIConsentBarrier(doc string) bool {
	barrier, _ := trace.Acceptance(strings.Join(taskform.SectionLines(doc, taskform.Acceptance), "\n"))
	return barrier == "согласие"
}

func isUIPreparation(doc string) bool {
	record, err := uigate.ReadRecord(doc)
	return err == nil && record != nil && record.Role == uigate.Preparation && record.Validate() == nil
}
