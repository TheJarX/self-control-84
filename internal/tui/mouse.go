package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type mouseAction int

const (
	mouseNone mouseAction = iota
	mouseFocusWork
	mouseFocusChat
	mouseOpenRepo
	mouseOpenEffort
	mouseOpenAgent
	mouseOpenPlanDoc
	mouseOpenOutcome
	mouseOpenExpand
	mouseCloseOverlay
	mouseStartInsert
	mouseSaveSettings
	mouseTestSettings
	mouseScrollChat
	mouseScrollPlan
	mouseScrollAgent
	mouseScrollOutcome
)

type hitRegion struct {
	kind mouseAction
	x, y int
	w, h int
}

type selState struct {
	active   bool
	dragging bool
	vStart   int
	vEnd     int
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
	default:
		break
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
	leftW, rightW, topH, bottomH, stack := m.paneSplit(bodyH)
	if stack {
		addRect(&m.mouseRegions, mouseScrollPlan, 0, 0, w, topH)
		addRect(&m.mouseRegions, mouseScrollChat, 0, topH, w, bottomH)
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
		_, ok := hit(m.mouseRegions, x, y)
		if !ok {
			return
		}
		idx, ok := hit(m.mouseRegions, x, y)
		if !ok {
			return
		}
		reg := m.mouseRegions[idx]
		if reg.kind == mouseScrollChat {
			m.focus = focusChat
			m.chatInsert = true
			_ = m.input.Focus()
		} else if reg.kind == mouseScrollPlan {
			m.focus = focusWork
			m.chatInsert = false
			m.input.Blur()
			m.startSelection(x, y)
		}
		return
	}
}

func (m *Model) mouseMotion(x, y int, btn tea.MouseButton) {
	if btn != tea.MouseLeft || !m.selState.active {
		return
	}
	if len(m.chatLines) == 0 {
		return
	}
	scrollOffset := m.chatVP.YOffset()
	lineIdx := y + scrollOffset - 1
	if lineIdx < 0 {
		lineIdx = 0
	}
	if lineIdx >= len(m.chatLines) {
		lineIdx = len(m.chatLines) - 1
	}
	m.selState.vEnd = lineIdx
	_ = x
}

func (m *Model) mouseRelease(x, y int, btn tea.MouseButton) {
	if btn != tea.MouseLeft || !m.selState.active {
		return
	}
	m.selState.dragging = false
	if m.selState.vStart == m.selState.vEnd {
		m.selState.active = false
	}
}

func (m *Model) mouseWheel(x, y int, btn tea.MouseButton) {
	_, ok := hit(m.mouseRegions, x, y)
	if !ok {
		return
	}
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
	case mouseScrollAgent:
		m.agentVP.ScrollUp(-delta)
	case mouseScrollOutcome:
		m.outcomeVP.ScrollUp(-delta)
	}
}

func (m *Model) startSelection(x, y int) {
	if len(m.chats) == 0 {
		return
	}
	content := m.chatVP.GetContent()
	lines := strings.Split(content, "\n")
	m.chatLines = nil
	for _, l := range lines {
		m.chatLines = append(m.chatLines, ansi.Strip(l))
	}
	scrollOffset := m.chatVP.YOffset()
	lineIdx := y + scrollOffset - 1
	if lineIdx < 0 {
		lineIdx = 0
	}
	if lineIdx >= len(m.chatLines) {
		lineIdx = len(m.chatLines) - 1
	}
	m.selState.active = true
	m.selState.dragging = false
	m.selState.vStart = lineIdx
	m.selState.vEnd = lineIdx
}

func selectedText(lines []string, start, end int) string {
	if start > end {
		start, end = end, start
	}
	if start < 0 {
		start = 0
	}
	if end >= len(lines) {
		end = len(lines) - 1
	}
	if start == end {
		return lines[start]
	}
	var parts []string
	for i := start; i <= end; i++ {
		parts = append(parts, lines[i])
	}
	return strings.Join(parts, "\n")
}

func hit(regions []hitRegion, x, y int) (int, bool) {
	for i, r := range regions {
		if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h {
			return i, true
		}
	}
	return 0, false
}
