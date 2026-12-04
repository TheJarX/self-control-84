package agent

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/thejarx/self-control-84/internal/effort"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/store"
)

// proposalScope returns the store scope for one effort.
func proposalScope(root, effortID string) string {
	if effortID == "" {
		return root
	}
	return effort.Dir(root, effortID)
}

// planPath returns the plan file for one effort.
func planPath(root, effortID string) string {
	if effortID == "" {
		return filepath.Join(root, ".ctrl84", "plan.md")
	}
	return effort.PlanPath(root, effortID)
}

// AcceptProposal validates a pending proposal, prepares the effort worktree,
// writes the plan, resolves the proposal, and moves the orchestrator to building.
func AcceptProposal(db *store.Store, root, effortID, orchID string, p store.Proposal) (bool, error) {
	if p.Status != "pending" {
		return false, fmt.Errorf("proposal %d is not pending", p.ID)
	}
	if want := proposalScope(root, effortID); p.ProjectPath != want {
		return false, fmt.Errorf("proposal %d belongs to %s, not %s", p.ID, p.ProjectPath, want)
	}
	doc := plan.ParseBody(p.Body)
	if !doc.Structured || len(doc.Goals) == 0 {
		return false, fmt.Errorf("proposal has no goals")
	}
	path := planPath(root, effortID)
	previous, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	inPlace := false
	if effortID != "" {
		_, inPlace, err = PrepareEffortWorktree(root, effortID)
		if err != nil {
			return false, err
		}
	}
	if err := plan.WritePath(path, p.Body); err != nil {
		return false, err
	}
	if err := db.ResolveProposal(p.ID, "approved"); err != nil {
		if len(previous) > 0 {
			_ = plan.WritePath(path, string(previous))
		}
		return false, err
	}
	if orchID != "" {
		if err := db.SetPhase(orchID, store.PhaseBuilding); err != nil {
			return false, err
		}
	}
	return inPlace, nil
}

// StartBuild accepts a pending proposal when one exists and always moves the
// orchestrator into the building phase after validating the plan.
func StartBuild(db *store.Store, root, effortID, orchID string, pending []store.Proposal) (string, error) {
	if len(pending) > 0 {
		inPlace, err := AcceptProposal(db, root, effortID, orchID, pending[0])
		if err != nil {
			return "", err
		}
		if inPlace {
			return inPlaceToken, nil
		}
		return "building", nil
	}
	path := planPath(root, effortID)
	doc, err := plan.LoadPath(path)
	if err != nil {
		return "error: " + err.Error(), nil
	}
	if !doc.Structured || len(doc.Goals) == 0 {
		return "error: plan.md has no goals", nil
	}
	if effortID != "" {
		_, inPlace, err := PrepareEffortWorktree(root, effortID)
		if err != nil {
			return err.Error(), nil
		}
		if orchID != "" {
			if err := db.SetPhase(orchID, store.PhaseBuilding); err != nil {
				return "", err
			}
		}
		if inPlace {
			return inPlaceToken, nil
		}
	}
	if orchID != "" {
		if err := db.SetPhase(orchID, store.PhaseBuilding); err != nil {
			return "", err
		}
	}
	return "building", nil
}
