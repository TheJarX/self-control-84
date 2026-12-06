package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/rivo/uniseg"
	"github.com/thejarx/self-control-84/internal/model"
	"github.com/thejarx/self-control-84/internal/project"
)

const (
	settFieldURL   = 0
	settFieldModel = 1
	settFieldKey   = 2
	settFields     = 3
)

var (
	settLabelStyle = lipgloss.NewStyle().Width(14).Align(lipgloss.Right).Bold(true)
	settValueStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("15"))
	settNoteStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	settOKStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
)

func (m *Model) startSettings() {
	// Read raw file config so environment secrets are never displayed
	// or accidentally persisted.
	raw, _ := project.RawGlobal(m.configDir)
	if m.screen != scrSettings {
		m.lastScreen = m.screen
		m.lastFocus = m.focus
	}
	m.screen = scrSettings
	m.sett = settingsForm{
		dirty:  false,
		insert: false,
		global: raw,
		draft:  raw.Model,
	}
	m.note = ""
}

func (m *Model) closeSettings() {
	m.screen = m.lastScreen
	m.focus = m.lastFocus
}

func (m *Model) renderSettings(width, height int) string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Settings") + "\n\n")

	if m.sett.note != "" {
		style := settNoteStyle
		if m.sett.testOK {
			style = settOKStyle
		}
		b.WriteString(style.Render(m.sett.note) + "\n\n")
	}

	fields := []struct {
		label  string
		value  string
		masked bool
	}{
		{"Base URL", m.sett.draft.BaseURL, false},
		{"Model", m.sett.draft.Name, false},
		{"API key", m.keyDisplay(m.sett.draft.APIKey), true},
	}

	for i, f := range fields {
		mark := " "
		if i == m.sett.focus {
			mark = ">"
		}
		label := settLabelStyle.Render(f.label + ":")
		val := settValueStyle.Render(f.value)
		if f.value == "" {
			val = dimStyle.Render("(not set)")
		}
		if f.masked && f.value != "" && i != m.sett.focus {
			val = dimStyle.Render("••••••••")
		}
		fmt.Fprintf(&b, " %s %s %s\n", mark, label, val)
	}

	b.WriteString("\n")

	if m.sett.insert {
		b.WriteString(dimStyle.Render("[insert]  esc to view mode") + "\n")
	} else {
		b.WriteString(dimStyle.Render("[view]  j/k move  i insert  s save  t test  esc close") + "\n")
	}

	// Show effective resolved config for reference
	global := m.sett.global
	projCfg, _ := project.LoadProject(m.openRoot)
	orch := project.ResolveModel(global, projCfg, "orchestrator")
	agt := project.ResolveModel(global, projCfg, "agent")

	b.WriteString("\n" + dimStyle.Render("Effective — orchestrator") + "\n")
	b.WriteString(fmt.Sprintf("  %s  %s\n", dimStyle.Render("URL:"), orch.BaseURL))
	b.WriteString(fmt.Sprintf("  %s  %s\n", dimStyle.Render("Model:"), orch.Name))
	b.WriteString(fmt.Sprintf("  %s  %s\n", dimStyle.Render("Key:"), m.keyStatus(orch.APIKey, m.sett.global.Model.APIKey)))

	b.WriteString("\n" + dimStyle.Render("Effective — coding agents") + "\n")
	b.WriteString(fmt.Sprintf("  %s  %s\n", dimStyle.Render("URL:"), agt.BaseURL))
	b.WriteString(fmt.Sprintf("  %s  %s\n", dimStyle.Render("Model:"), agt.Name))
	b.WriteString(fmt.Sprintf("  %s  %s\n", dimStyle.Render("Key:"), m.keyStatus(agt.APIKey, m.sett.global.Model.APIKey)))

	if m.openRoot != "" {
		b.WriteString("\n" + dimStyle.Render(fmt.Sprintf("Project: %s", filepath.Base(m.openRoot))) + "\n")
	}

	return lipgloss.NewStyle().Width(width).Render(b.String())
}

func (m *Model) keyDisplay(k string) string {
	if k == "" {
		if os.Getenv("CTRL84_API_KEY") != "" {
			return "(from CTRL84_API_KEY)"
		}
		return ""
	}
	return "(saved)"
}

func (m *Model) keyStatus(effective, raw string) string {
	if effective == "" {
		return dimStyle.Render("none")
	}
	if raw == "" && effective != "" {
		return dimStyle.Render("overridden by CTRL84_API_KEY")
	}
	return dimStyle.Render("configured")
}

func (m *Model) settingsKey(msg tea.KeyPressMsg) tea.Cmd {
	k := keyOf(msg)
	if m.sett.insert {
		return m.settInsertKey(msg, k)
	}
	return m.settViewKey(k)
}

func (m *Model) settInsertKey(msg tea.KeyPressMsg, k string) tea.Cmd {
	switch k {
	case "esc":
		m.sett.insert = false
		return nil
	case "enter":
		return nil
	case "backspace":
		m.sett.dirty = true
		switch m.sett.focus {
		case settFieldURL:
			m.sett.draft.BaseURL = handleBackspace(m.sett.draft.BaseURL)
		case settFieldModel:
			m.sett.draft.Name = handleBackspace(m.sett.draft.Name)
		case settFieldKey:
			m.sett.draft.APIKey = handleBackspace(m.sett.draft.APIKey)
		}
		return nil
	default:
		if !printableText(msg.Text) {
			return nil
		}
		m.sett.dirty = true
		m.settAppend(msg.Text)
		return nil
	}
}

func (m *Model) settViewKey(k string) tea.Cmd {
	switch k {
	case "esc":
		if m.sett.dirty {
			m.note = "changes discarded"
		}
		m.closeSettings()
		return nil
	case "i", "a":
		m.sett.insert = true
		return nil
	case "up", "k":
		m.sett.focus--
		if m.sett.focus < 0 {
			m.sett.focus = settFields - 1
		}
		return nil
	case "down", "j":
		m.sett.focus++
		if m.sett.focus >= settFields {
			m.sett.focus = 0
		}
		return nil
	case "enter":
		m.sett.insert = true
		return nil
	case "t":
		return m.testConnection()
	case "s":
		if !m.sett.dirty {
			m.note = "no changes to save"
			return nil
		}
		return m.saveSettings()
	}
	return nil
}

func handleBackspace(val string) string {
	if val == "" {
		return val
	}
	gr := uniseg.NewGraphemes(val)
	lastStart := 0
	for gr.Next() {
		lastStart, _ = gr.Positions()
	}
	return val[:lastStart]
}

func printableText(text string) bool {
	if text == "" {
		return false
	}
	for _, r := range text {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func singleLineText(text string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\r', '\n', '\t':
			return ' '
		}
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, text)
}

func (m *Model) settAppend(text string) {
	switch m.sett.focus {
	case settFieldURL:
		m.sett.draft.BaseURL += text
	case settFieldModel:
		m.sett.draft.Name += text
	case settFieldKey:
		m.sett.draft.APIKey += text
	}
}

func (m *Model) settPaste(text string) {
	if !m.sett.insert {
		return
	}
	text = singleLineText(text)
	if text == "" {
		return
	}
	m.sett.dirty = true
	m.settAppend(text)
}

func (m *Model) testConnection() tea.Cmd {
	m.sett.testing = true
	m.sett.testOK = false
	m.sett.note = "testing..."
	url := m.sett.draft.BaseURL
	modelName := m.sett.draft.Name
	key := m.sett.draft.APIKey
	return func() tea.Msg {
		cl := model.New(url, key, modelName)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.Complete(ctx, []model.Message{
			{Role: "user", Content: "Respond with exactly one word: ok"},
		}, nil)
		if err != nil {
			return settingsTestMsg{err: err.Error()}
		}
		return settingsTestMsg{ok: true}
	}
}

type settingsTestMsg struct {
	ok  bool
	err string
}

func (m *Model) saveSettings() tea.Cmd {
	m.sett.note = ""
	model := m.sett.draft
	m.sett.dirty = false
	dir := m.configDir
	return func() tea.Msg {
		if err := project.SaveGlobalModel(dir, model); err != nil {
			return settingsSaveMsg{err: err.Error()}
		}
		return settingsSaveMsg{ok: true}
	}
}

type settingsSaveMsg struct {
	ok  bool
	err string
}

func (m *Model) applySettings(msg settingsSaveMsg) {
	if msg.err != "" {
		m.sett.note = msg.err
		return
	}
	m.sett.draft = m.sett.draft
	m.global.Model = m.sett.draft
	m.sett.note = "saved"
	m.sett.testOK = false
}

func (m *Model) applyTestResult(msg settingsTestMsg) {
	m.sett.testing = false
	if msg.err != "" {
		m.sett.note = msg.err
		m.sett.testOK = false
		return
	}
	m.sett.note = "connection OK"
	m.sett.testOK = true
}
