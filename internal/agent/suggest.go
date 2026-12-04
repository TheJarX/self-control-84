package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/thejarx/self-control-84/internal/permissions"
	"github.com/thejarx/self-control-84/internal/redact"
	"github.com/thejarx/self-control-84/internal/store"
)

// SuggestPermissions analyzes permission requests for a completed effort and
// generates rule suggestions for rules that the user approved multiple times.
// It inserts pending suggestions into the database. Destructive, shell, denied,
// and secret-containing requests are excluded.
func SuggestPermissions(st *store.Store, root, effortID, session string) error {
	// Gather agents for this effort. Use a broad query then filter by path.
	agents, err := st.ListAgents(root, 200)
	if err != nil {
		return err
	}
	effortPrefix := "/efforts/" + effortID + "/tasks/"
	var effortAgents []string
	for _, a := range agents {
		if strings.Contains(a.TaskPath, effortPrefix) {
			effortAgents = append(effortAgents, a.ID)
		}
	}
	if len(effortAgents) == 0 {
		return nil
	}
	pending, err := st.Pending()
	if err != nil {
		return err
	}
	allReqs := pending
	for _, aID := range effortAgents {
		reqs, err := st.RequestsByAgent(aID)
		if err != nil {
			continue
		}
		allReqs = append(allReqs, reqs...)
	}
	// Count approved rules.
	type cand struct {
		countOnce int
		hasSess   bool
		req       store.Request
	}
	groups := map[string]*cand{}
	for _, r := range allReqs {
		if r.Destructive || strings.HasPrefix(r.Kind, "command") == false {
			continue
		}
		if r.Status != "approved_once" && r.Status != "approved_session" {
			continue
		}
		// Skip if the display contains redacted markers (secret).
		if redact.FromProcess().Scrub(r.Display) != r.Display {
			continue
		}
		key := r.RuleKey
		if key == "" {
			continue
		}
		if groups[key] == nil {
			groups[key] = &cand{req: r}
		}
		g := groups[key]
		if r.Status == "approved_session" {
			g.hasSess = true
		} else {
			g.countOnce++
		}
	}
	// Check existing project grants and capabilities.
	existingGrants, _ := st.ProjectGrants(root)
	permPath := root + "/.ctrl84/permissions.yaml"
	eng, _ := permissions.LoadFile(permPath)
	knownCaps := map[string]bool{}
	if eng != nil {
		for _, id := range eng.ListCapabilityIDs() {
			knownCaps[id] = true
		}
	}
	red := redact.FromProcess()
	for key, g := range groups {
		if !g.hasSess && g.countOnce < 2 {
			continue
		}
		// Skip if already in project grants.
		found := false
		for _, eg := range existingGrants {
			if eg == key {
				found = true
				break
			}
		}
		if found {
			continue
		}
		// Determine kind and payload.
		kind := "argv"
		capID := ""
		traits := g.req.Payload // use payload to extract argv; for cap, use existing ID.
		if strings.HasPrefix(key, "cap:") {
			kind = "cap"
			capID = strings.TrimPrefix(key, "cap:")
			if knownCaps[capID] {
				// Already a known capability; suggest changing confirm to never.
			}
		}
		display := red.Scrub(g.req.Display)
		if display == "" {
			display = key
		}
		sug := store.Suggestion{
			ProjectPath: root,
			EffortID:    effortID,
			RuleKey:     key,
			Kind:        kind,
			Display:     display,
			Payload:     traits,
			CapID:       capID,
			Traits:      "LocalDev",
		}
		if _, err := st.InsertSuggestion(sug); err != nil {
			return err
		}
	}
	return nil
}

// ApplySuggestion applies an accepted suggestion to the project's permissions.yaml.
func ApplySuggestion(root string, sug store.Suggestion) error {
	permPath := root + "/.ctrl84/permissions.yaml"
	doc, err := permissions.LoadFile(permPath)
	if err != nil {
		return fmt.Errorf("load permissions: %w", err)
	}
	switch sug.Kind {
	case "cap":
		// Set confirm: never for the existing capability.
		if err := doc.SetConfirm(sug.CapID, "never"); err != nil {
			return fmt.Errorf("set confirm: %w", err)
		}
	case "argv":
		// Parse payload to extract the argv array.
		var payload struct {
			Argv []string `json:"argv"`
		}
		if err := json.Unmarshal([]byte(sug.Payload), &payload); err != nil || len(payload.Argv) == 0 {
			return fmt.Errorf("cannot parse argv from payload")
		}
		newID := "project." + cleanCapID(strings.Join(payload.Argv, "-"))
		if err := doc.AddCapability(newID, payload.Argv, sug.Traits); err != nil {
			return fmt.Errorf("add capability: %w", err)
		}
	}
	return doc.WriteFile(permPath)
}

func cleanCapID(s string) string {
	var out []rune
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			out = append(out, r)
		} else if r >= 'A' && r <= 'Z' {
			out = append(out, r)
		}
	}
	id := string(out)
	if len(id) > 40 {
		id = id[:40]
	}
	return id
}
