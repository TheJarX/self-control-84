package tui

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type paletteItem struct {
	key   string
	label string
	desc  string
	run   func(m *Model) tea.Cmd
}

var paletteItems = []paletteItem{
	{key: "settings", label: "Settings", desc: "Configure model, API key, and provider", run: func(m *Model) tea.Cmd { m.startSettings(); return nil }},
	{key: "build", label: "Accept plan and build", desc: "Accept the pending proposal and start building", run: func(m *Model) tea.Cmd {
		if len(m.proposals) > 0 {
			m.acceptProposal(m.proposals[0])
			return m.loadCmd()
		}
		if m.openRoot != "" {
			m.note = "no pending proposal"
		}
		return nil
	}},
	{key: "attention", label: "Attention queue", desc: "View pending permission requests", run: func(m *Model) tea.Cmd { m.screen = scrAttn; return nil }},
	{key: "project", label: "New project", desc: "Register a new project", run: func(m *Model) tea.Cmd { return m.focusLine(scrInit, "directory path") }},
	{key: "help", label: "Help", desc: "Toggle key bindings help", run: func(m *Model) tea.Cmd { m.help = true; return nil }},
	{key: "quit", label: "Quit", desc: "Exit ctrl84", run: func(m *Model) tea.Cmd { return m.quit() }},
}

type paletteState struct {
	query  string
	sel    int
	items  []paletteItem
	active bool
	insert bool
}

func (m *Model) togglePalette() {
	m.palette.active = !m.palette.active
	if m.palette.active {
		m.palette.query = ""
		m.palette.sel = 0
		m.palette.items = paletteItems
		m.palette.insert = false
	}
}

func (m *Model) paletteView(width, height int) string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Command Palette") + "\n\n")

	// Input line
	prompt := dimStyle.Render("> ")
	input := m.palette.query
	if input == "" {
		input = dimStyle.Render("type to filter...")
	}
	b.WriteString(prompt + input + "\n\n")

	// Filtered items
	filtered := m.filteredPalette()
	if len(filtered) == 0 {
		b.WriteString(dimStyle.Render("  no matches") + "\n")
	} else {
		for i, item := range filtered {
			mark := "  "
			if i == m.palette.sel {
				mark = "> "
			}
			label := item.label
			if i == m.palette.sel {
				label = selStyle.Render(label)
			}
			b.WriteString(mark + label + "\n")
			if i == m.palette.sel && item.desc != "" {
				b.WriteString("    " + dimStyle.Render(item.desc) + "\n")
			}
		}
	}

	if m.palette.insert {
		b.WriteString(dimStyle.Render("[insert]  esc to view  type to filter") + "\n")
	} else {
		b.WriteString(dimStyle.Render("[view]  j/k move  i/a insert  enter select  esc close") + "\n")
	}

	return lipgloss.NewStyle().Width(width).Render(b.String())
}

func (m *Model) filteredPalette() []paletteItem {
	if m.palette.query == "" {
		return m.palette.items
	}
	q := strings.ToLower(m.palette.query)
	var out []paletteItem
	for _, item := range m.palette.items {
		if fuzzyMatch(q, strings.ToLower(item.label)) || fuzzyMatch(q, strings.ToLower(item.desc)) {
			out = append(out, item)
		}
	}
	return out
}

func (m *Model) paletteKey(msg tea.KeyPressMsg) tea.Cmd {
	if m.palette.insert {
		return m.paletteInsertKey(msg)
	}
	return m.paletteViewKey(keyOf(msg))
}

func (m *Model) paletteViewKey(k string) tea.Cmd {
	switch k {
	case "esc":
		m.palette.active = false
	case "i", "a":
		m.palette.insert = true
	case "enter":
		return m.runPaletteSelection()
	case "up", "k":
		m.movePaletteSelection(-1)
	case "down", "j":
		m.movePaletteSelection(1)
	}
	return nil
}

func (m *Model) paletteInsertKey(msg tea.KeyPressMsg) tea.Cmd {
	switch keyOf(msg) {
	case "esc":
		m.palette.insert = false
	case "enter":
		return m.runPaletteSelection()
	case "backspace":
		m.palette.query = handleBackspace(m.palette.query)
		m.palette.sel = 0
	case "up":
		m.movePaletteSelection(-1)
	case "down":
		m.movePaletteSelection(1)
	default:
		if printableText(msg.Text) {
			m.palette.query += msg.Text
			m.palette.sel = 0
		}
	}
	return nil
}

func (m *Model) palettePaste(text string) {
	if !m.palette.insert {
		return
	}
	text = singleLineText(text)
	if text == "" {
		return
	}
	m.palette.query += text
	m.palette.sel = 0
}

func (m *Model) runPaletteSelection() tea.Cmd {
	filtered := m.filteredPalette()
	if m.palette.sel < 0 || m.palette.sel >= len(filtered) {
		return nil
	}
	m.palette.active = false
	return filtered[m.palette.sel].run(m)
}

func (m *Model) movePaletteSelection(d int) {
	filtered := m.filteredPalette()
	if len(filtered) == 0 {
		m.palette.sel = 0
		return
	}
	m.palette.sel = (m.palette.sel + d) % len(filtered)
	if m.palette.sel < 0 {
		m.palette.sel += len(filtered)
	}
}

func fuzzyMatch(query, target string) bool {
	queryRunes := []rune(query)
	if len(queryRunes) == 0 {
		return true
	}
	qi := 0
	for _, r := range target {
		if qi < len(queryRunes) && unicode.ToLower(r) == unicode.ToLower(queryRunes[qi]) {
			qi++
		}
	}
	return qi == len(queryRunes)
}
