package tui

import (
	"os/exec"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type clipboardMsg struct {
	label string
	err   error
}

type mouseAction int

const (
	mouseScrollChat mouseAction = iota
	mouseScrollPlan
)

type hitRegion struct {
	kind mouseAction
	x, y int
	w, h int
}

type selState struct {
	pressed  bool
	dragging bool
	active   bool
	vStart   int
	vEnd     int
}

func (m *Model) clearSelection() {
	m.selState = selState{}
	m.chatLines = nil
}

func (m *Model) buildRegions() {
	m.mouseRegions = nil
	if m.palette.active || m.help {
		return
	}
	w := m.width
	h := m.height
	switch m.screen {
	case scrPlan:
		m.buildPlanRegions(w, h)
	}
}

func (m *Model) buildPlanRegions(w, h int) {
	bodyH := m.height - 1
	if m.note != "" {
		bodyH--
	}
	if bodyH < 6 {
		bodyH = 6
	}
	if m.chatMax {
		addRect(&m.mouseRegions, mouseScrollChat, 0, 0, w, bodyH)
		return
	}
	leftW, rightW, topH, _, stack := m.paneSplit(bodyH)
	if stack {
		addRect(&m.mouseRegions, mouseScrollPlan, 0, 0, w, topH)
		// Chat pane starts after the separator row.
		chatY := topH + 1
		if chatY+1 >= bodyH {
			return
		}
		chatH := bodyH - chatY
		addRect(&m.mouseRegions, mouseScrollChat, 0, chatY, w, chatH)
	} else {
		addRect(&m.mouseRegions, mouseScrollPlan, 0, 0, leftW, bodyH)
		addRect(&m.mouseRegions, mouseScrollChat, leftW+1, 0, rightW, bodyH)
	}
}

func addRect(regions *[]hitRegion, kind mouseAction, x, y, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	*regions = append(*regions, hitRegion{kind: kind, x: x, y: y, w: w, h: h})
}

// chatTranscriptY returns the screen-y of the first transcript line and the
// visible-line count of the chat viewport.  Returns false if the vp is not
// ready.
func (m *Model) chatTranscriptArea() (y, h int, ok bool) {
	vpH := m.chatVP.Height()
	if vpH <= 0 {
		return 0, 0, false
	}
	paneY, ok := m.chatPaneOrigin()
	if !ok {
		return 0, 0, false
	}
	return paneY + 1, vpH, true
}

func (m *Model) chatPaneOrigin() (int, bool) {
	if m.screen != scrPlan {
		return 0, false
	}
	if m.palette.active || m.help {
		return 0, false
	}
	if m.chatMax {
		return 0, true
	}
	bodyH := m.height - 1
	if m.note != "" {
		bodyH--
	}
	if bodyH < 6 {
		bodyH = 6
	}
	_, _, topH, _, stack := m.paneSplit(bodyH)
	if stack {
		return topH + 1, true
	}
	return 0, true
}

func (m *Model) mouseClick(x, y int, btn tea.MouseButton) {
	if btn != tea.MouseLeft {
		return
	}
	if m.palette.active || m.help {
		return
	}
	switch m.screen {
	case scrDash:
		if m.hits.nProjects > 0 && y >= m.hits.projectRow0 && y < m.hits.projectRow0+m.hits.nProjects {
			m.dashSel = y - m.hits.projectRow0
		}
		return
	case scrPlan:
		idx, ok := hit(m.mouseRegions, x, y)
		if !ok {
			return
		}
		reg := m.mouseRegions[idx]
		if reg.kind == mouseScrollChat {
			transcriptY, transcriptH, transOK := m.chatTranscriptArea()
			if transOK && y >= transcriptY && y < transcriptY+transcriptH {
				m.clearSelection()
				m.focus = focusChat
				m.chatInsert = false
				m.input.Blur()
				m.newSelection(x, y)
			} else {
				// Click on separator, status, or input area: focus chat and enter insert.
				m.clearSelection()
				m.focus = focusChat
				m.chatInsert = true
				_ = m.input.Focus()
			}
		} else {
			// Work pane click.
			m.clearSelection()
			m.focus = focusWork
			m.chatInsert = false
			m.input.Blur()
		}
		return
	}
}

func (m *Model) mouseMotion(x, y int, btn tea.MouseButton) {
	if !m.selState.pressed {
		return
	}
	transcriptY, _, transOK := m.chatTranscriptArea()
	if !transOK || len(m.chatLines) == 0 {
		return
	}
	scrollOffset := m.chatVP.YOffset()
	lineIdx := y + scrollOffset - transcriptY
	if lineIdx < 0 {
		lineIdx = 0
	}
	if lineIdx >= len(m.chatLines) {
		lineIdx = len(m.chatLines) - 1
	}
	if !m.selState.dragging && lineIdx != m.selState.vStart {
		m.selState.dragging = true
		m.selState.active = true
	}
	if m.selState.active && m.selState.dragging {
		m.selState.vEnd = lineIdx
	}
	_ = x
}

func (m *Model) mouseRelease(x, y int, btn tea.MouseButton) tea.Cmd {
	if !m.selState.pressed {
		return nil
	}
	m.selState.pressed = false
	if m.selState.dragging {
		m.selState.dragging = false
		if m.selState.vStart == m.selState.vEnd {
			m.clearSelection()
			return nil
		}
		return m.copySelection()
	}
	// Click without drag: enter insert mode.
	m.clearSelection()
	m.chatInsert = true
	return m.input.Focus()
}

func (m *Model) mouseWheel(x, y int, btn tea.MouseButton) {
	idx, ok := hit(m.mouseRegions, x, y)
	if !ok {
		return
	}
	reg := m.mouseRegions[idx]
	delta := 3
	if btn == tea.MouseWheelUp {
		delta = -3
	} else if btn != tea.MouseWheelDown {
		return
	}
	switch reg.kind {
	case mouseScrollChat:
		if m.screen == scrPlan {
			m.scrollChat(delta)
		}
	case mouseScrollPlan:
		m.scrollPlan(delta)
	}
}

func (m *Model) newSelection(x, y int) {
	if len(m.chats) == 0 {
		return
	}
	content := m.chatVP.GetContent()
	lines := strings.Split(content, "\n")
	m.chatLines = nil
	for _, l := range lines {
		m.chatLines = append(m.chatLines, ansi.Strip(l))
	}
	transcriptY, _, transOK := m.chatTranscriptArea()
	if !transOK {
		return
	}
	scrollOffset := m.chatVP.YOffset()
	lineIdx := y + scrollOffset - transcriptY
	if lineIdx < 0 {
		lineIdx = 0
	}
	if lineIdx >= len(m.chatLines) {
		lineIdx = len(m.chatLines) - 1
	}
	m.selState.pressed = true
	m.selState.dragging = false
	m.selState.active = false
	m.selState.vStart = lineIdx
	m.selState.vEnd = lineIdx
	_ = x
}

func selectedText(lines []string, start, end int) string {
	if len(lines) == 0 {
		return ""
	}
	if start > end {
		start, end = end, start
	}
	if start < 0 {
		start = 0
	}
	if start >= len(lines) {
		return ""
	}
	if end >= len(lines) {
		end = len(lines) - 1
	}
	if start == end {
		return strings.TrimRight(lines[start], " \t")
	}
	var parts []string
	for i := start; i <= end; i++ {
		parts = append(parts, strings.TrimRight(lines[i], " \t"))
	}
	return strings.Join(parts, "\n")
}

func (m *Model) copySelection() tea.Cmd {
	if !m.selState.active || len(m.chatLines) == 0 {
		return nil
	}
	text := selectedText(m.chatLines, m.selState.vStart, m.selState.vEnd)
	if text == "" {
		m.note = "nothing to copy"
		return nil
	}
	m.note = "copying selection…"
	return copyText(text, "selection")
}

func copyText(text, label string) tea.Cmd {
	if runtime.GOOS == "darwin" {
		return func() tea.Msg {
			cmd := exec.Command("pbcopy")
			cmd.Stdin = strings.NewReader(text)
			if err := cmd.Run(); err != nil {
				return clipboardMsg{label: label, err: err}
			}
			return clipboardMsg{label: label}
		}
	}
	return func() tea.Msg {
		// Fire-and-forget OSC52; terminals do not acknowledge a clipboard write.
		_ = tea.SetClipboard(text)()
		return clipboardMsg{label: label}
	}
}

func (m *Model) highlightSelection(view string) string {
	if !m.selState.active || len(m.chatLines) == 0 {
		return view
	}
	lines := strings.Split(view, "\n")
	selStart, selEnd := m.selState.vStart, m.selState.vEnd
	if selStart > selEnd {
		selStart, selEnd = selEnd, selStart
	}
	yOff := m.chatVP.YOffset()
	revStyle := lipgloss.NewStyle().Reverse(true)
	for i := range lines {
		contentIdx := yOff + i
		if contentIdx >= selStart && contentIdx <= selEnd {
			lines[i] = revStyle.Render(ansi.Strip(lines[i]))
		}
	}
	return strings.Join(lines, "\n")
}

func hit(regions []hitRegion, x, y int) (int, bool) {
	for i, r := range regions {
		if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h {
			return i, true
		}
	}
	return 0, false
}
