package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

var (
	titleStyle = lipgloss.NewStyle().Bold(true)
	selStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
)

const helpText = `ctrl84 keys

j/k or arrows  move inside the current section
J/K            next or previous section
enter          open item, accept proposal, or answer question
i              register a project by path
s              settings
ctrl+p         command palette (view: j/k, i insert; insert: type)
tab            move between the work list and the chat
n              spawn a task inside the open project
c              focus the orchestrator chat in insert mode
esc            leave insert mode, or leave a maximized pane
i              insert mode in the chat, or register a project on the home screen
z              maximize the focused pane from view mode
t              attention queue
a              approve once (work view), or enter insert mode (chat)
A              approve a command for this session
b              approve similar requests in this project once
B              approve those requests and remember them for this session
p              approve and remember for this project
d              deny
y              confirm a destructive command
R              retry a blocked goal
S              skip a goal
C              cancel the current build
o              view completion results
P              permission suggestions
Y              copy selected text or message to clipboard
ctrl+shift+c   copy selected text or message to clipboard (alternative)
q              back, or quit from the dashboard
?              toggle this help
ctrl+c         quit
ctrl+p         command palette (view: j/k, i insert; insert: type)
`

func (m *Model) View() tea.View {
	body, hits := m.render()
	m.hits = hits
	v := tea.NewView(body)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

func (m *Model) render() (string, layout) {
	if m.palette.active {
		return m.paletteView(m.width, m.height), layout{}
	}
	if m.help {
		return helpText, layout{}
	}
	switch m.screen {
	case scrPlan:
		return m.renderPlan(), layout{}
	case scrRepo:
		return m.renderRepo(), layout{}
	case scrAttn:
		return m.renderAttention(), layout{}
	case scrAgent:
		return m.renderAgent(), layout{}
	case scrSpawn:
		return m.renderLine("New task", "enter starts the agent  esc cancels"), layout{}
	case scrInit:
		return m.renderLine("Register a project", "enter creates .ctrl84 and registers the directory  esc cancels"), layout{}
	case scrSettings:
		return m.renderSettings(m.width, m.height), layout{}
	case scrOutcome:
		return m.renderOutcome(m.width, m.height), layout{}
	case scrSuggest:
		return m.renderSuggest(m.width, m.height), layout{}
	case scrExpand:
		return m.renderExpand(m.width, m.height), layout{}
	default:
		return m.renderDash()
	}
}

func (m *Model) renderDash() (string, layout) {
	var b strings.Builder
	var hits layout
	line := 0
	write := func(s string) {
		b.WriteString(s)
		line += strings.Count(s, "\n")
	}
	write(titleStyle.Render("ctrl84") + "\n")
	write(m.statGrid() + "\n")
	write(dimStyle.Render(strings.Repeat("─", m.width)) + "\n")
	write("\n")
	write(titleStyle.Render("Projects") + "\n")
	hits.projectRow0 = line
	hits.nProjects = len(m.projects) + 1
	write(m.item(m.dashSel == 0, "+ New project") + "\n")
	if len(m.projects) == 0 {
		write(dimStyle.Render("  no projects yet") + "\n")
	}
	for i, p := range m.projects {
		label := homeProjectLine(projectLabel(p, m.width), m.workingBy[p], m.width-2)
		write(m.item(m.dashSel == i+1, label) + "\n")
	}
	write("\n")
	write(dimStyle.Render("j/k move  enter open  i add  s settings  t attention  q quit  ?") + "\n")
	if m.note != "" {
		write(warnStyle.Render(m.note) + "\n")
	}
	return b.String(), hits
}

func (m *Model) statGrid() string {
	agents, attention := m.agentTotal, m.attentionCount()
	working, done := m.workingTotal, m.doneTotal
	if m.width < 48 {
		return fmt.Sprintf("Agents %d    Attention %d\nWorking %d   Done %d", agents, attention, working, done)
	}
	col := (m.width - 1) / 2
	boxW := col - 2
	if boxW < 12 {
		boxW = 12
	}
	box := func(title string, n int) string {
		return lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("8")).
			Width(boxW).
			Padding(0, 1).
			Render(fmt.Sprintf("%s\n%d", title, n))
	}
	top := lipgloss.JoinHorizontal(lipgloss.Top, box("Agents", agents), " ", box("Attention", attention))
	bottom := lipgloss.JoinHorizontal(lipgloss.Top, box("Working", working), " ", box("Done", done))
	return lipgloss.JoinVertical(lipgloss.Left, top, bottom)
}

func projectLabel(path string, width int) string {
	base := filepath.Base(path)
	if width >= len(base)+len(path)+6 {
		return base + "  " + path
	}
	return base
}

func homeProjectLine(name string, n, width int) string {
	suffix := fmt.Sprintf("%d >", n)
	runes := []rune(name)
	room := width - len(suffix)
	if room < 2 {
		return name
	}
	if len(runes) > room-1 {
		runes = []rune(fitEnd(name, room-1))
	}
	gap := width - len(runes) - len(suffix)
	if gap < 1 {
		gap = 1
	}
	return string(runes) + strings.Repeat(" ", gap) + suffix
}

func (m *Model) renderRepo() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", titleStyle.Render(fitEnd(m.openRoot, m.width-2)))
	b.WriteString(titleStyle.Render("Efforts") + "\n")
	if len(m.efforts) == 0 {
		b.WriteString(dimStyle.Render("  none yet") + "\n")
	}
	for i, e := range m.efforts {
		b.WriteString(m.item(i == m.rowIdx, e.Name+"  "+e.ID) + "\n")
	}
	b.WriteString("\n")
	if m.namingEffort {
		b.WriteString(m.input.View() + "\n")
		b.WriteString(dimStyle.Render("enter creates  esc cancels") + "\n")
	} else {
		b.WriteString(dimStyle.Render("j/k move  enter open  n new effort  s settings  q home") + "\n")
	}
	if m.note != "" {
		b.WriteString(warnStyle.Render(m.note) + "\n")
	}
	return b.String()
}

func (m *Model) renderPlan() string {
	footer := m.planFooter()
	if m.note != "" {
		footer += "\n" + warnStyle.Render(m.note)
	}
	bodyH := m.height - 1
	if m.note != "" {
		bodyH--
	}
	if bodyH < 6 {
		bodyH = 6
	}
	if m.chatMax {
		return lipgloss.JoinVertical(lipgloss.Left, m.renderChat(m.width, bodyH), footer)
	}
	leftW, rightW, topH, bottomH, stack := m.paneSplit(bodyH)
	var left string
	if stack {
		if m.workMax {
			left = m.renderPlanDoc(m.width, topH)
		} else {
			left = m.renderWork(m.width, topH)
		}
		rule := dimStyle.Render(strings.Repeat("─", m.width))
		return lipgloss.JoinVertical(lipgloss.Left, left, rule, m.renderChat(m.width, bottomH), footer)
	}
	if m.workMax {
		left = m.renderPlanDoc(leftW, bodyH)
	} else {
		left = m.renderWork(leftW, bodyH)
	}
	rule := dimStyle.Render("│")
	mid := lipgloss.JoinHorizontal(lipgloss.Top, left, rule, m.renderChat(rightW, bodyH))
	return lipgloss.JoinVertical(lipgloss.Left, mid, footer)
}

func (m *Model) paneSplit(bodyH int) (leftW, rightW, topH, bottomH int, stack bool) {
	if m.width < 80 {
		avail := bodyH - 1
		if avail < 8 {
			avail = 8
		}
		topH = avail / 2
		if topH < 4 {
			topH = 4
		}
		bottomH = avail - topH
		if bottomH < 4 {
			bottomH = 4
		}
		return m.width, m.width, topH, bottomH, true
	}
	leftW = m.width * 2 / 5
	if leftW < 28 {
		leftW = 28
	}
	rightW = m.width - leftW - 1
	if rightW < 24 {
		rightW = 24
		leftW = m.width - rightW - 1
		if leftW < 20 {
			leftW = 20
		}
	}
	return leftW, rightW, bodyH, bodyH, false
}

func (m *Model) planFooter() string {
	var help string
	switch {
	case m.chatMax:
		if m.chatInsert {
			help = "esc view  enter send  z types"
		} else {
			help = "i insert  j/k scroll  z or esc split  q split"
		}
	case m.workMax:
		help = "j/k scroll  z or esc status  a accept  d deny  q back"
	case m.focus == focusChat && m.chatInsert:
		help = "esc view  enter send  tab work  @ file"
	case m.focus == focusChat:
		help = "i insert  j/k scroll  z maximize  tab work  q back"
	default:
		help = "j/k row  J/K section  tab chat  z plan  enter agent  n spawn  q back"
	}
	return dimStyle.Render(m.statusBarLine(m.width) + "  " + help)
}

func (m *Model) statusBarLine(width int) string {
	var parts []string
	phase := m.phaseLabel()
	activity := m.orchActivity
	if activity == "" {
		activity = "idle"
	}
	parts = append(parts, phase+" · "+activity)

	total := len(m.goals)
	done := 0
	if total > 0 {
		for _, mark := range m.goalMarks {
			if mark == "done" {
				done++
			}
		}
	}
	pct := 0
	if total > 0 {
		pct = done * 100 / total
	}
	parts = append(parts, fmt.Sprintf("%d/%d · %d%%", done, total, pct))

	if m.workingTotal > 0 {
		parts = append(parts, fmt.Sprintf("%d active", m.workingTotal))
	}
	if attn := m.attentionCount(); attn > 0 {
		parts = append(parts, fmt.Sprintf("%d attention", attn))
	}
	line := strings.Join(parts, " │ ")
	if len(line) > width-2 {
		line = line[:width-2]
	}
	return line
}

func (m *Model) renderPlanDoc(width, height int) string {
	title := "Plan"
	body := m.planBody
	if len(m.proposals) > 0 {
		title = "Proposed plan"
		body = m.proposals[0].Body
	}
	head := titleStyle.Render(title)
	if m.focus == focusWork && !m.chatMax {
		head = selStyle.Render(title)
	}
	vpH := height - 1
	if vpH < 1 {
		vpH = 1
	}
	if width < 4 {
		width = 4
	}
	m.planVP.SetWidth(width)
	m.planVP.SetHeight(vpH)
	if m.planWidth != width || m.planSource != body {
		m.planWidth = width
		m.planSource = body
		m.planPaints++
		rendered := RenderMarkdown(body, width)
		if rendered == "" {
			rendered = dimStyle.Render("empty plan")
		}
		m.planVP.SetContent(rendered)
	}
	footer := ""
	if len(m.proposals) > 0 {
		footer = "\n" + dimStyle.Render("a: Accept plan and start build  d: Keep current plan")
	}
	return lipgloss.NewStyle().Width(width).Render(head + "\n" + m.planVP.View() + footer)
}

func (m *Model) planText() string {
	if len(m.proposals) > 0 {
		return m.proposals[0].Body
	}
	return m.planBody
}

func (m *Model) planPreview(width int) string {
	body := strings.TrimSpace(m.planText())
	if body == "" {
		return dimStyle.Render("  empty")
	}
	lines := strings.Split(body, "\n")
	if len(lines) > 6 {
		lines = lines[:6]
	}
	var b strings.Builder
	for _, line := range lines {
		b.WriteString("  " + fitEnd(line, width-4) + "\n")
	}
	return b.String()
}

func (m *Model) renderWork(width, _ int) string {
	var b strings.Builder
	head := titleStyle.Render("Work")
	if m.focus == focusWork && !m.chatMax {
		head = selStyle.Render("Work")
	}
	fmt.Fprintf(&b, "%s  %s\n", head, fitEnd(m.openRoot, width-8))
	b.WriteString(m.sectionHead("goals", "Goals") + "\n")
	if m.goalNote != "" {
		b.WriteString(dimStyle.Render("  "+m.goalNote) + "\n")
	}
	if len(m.goals) == 0 && m.goalNote == "" {
		b.WriteString(dimStyle.Render("  no goals yet") + "\n")
	}
	allDone := len(m.goals) > 0
	for i, g := range m.goals {
		box := "[ ]"
		if i < len(m.goalMarks) && m.goalMarks[i] == "done" {
			box = "[x]"
		} else {
			allDone = false
		}
		mark := "  "
		if i == m.goalIdx && m.statusSection == "goals" && m.focus == focusWork {
			mark = " >"
		}
		b.WriteString(mark + " " + box + " " + fitEnd(g, width-8) + "\n")
	}
	if allDone {
		b.WriteString(dimStyle.Render("  The plan is built.") + "\n")
		if m.isEffortBuilt() {
			builtLabels := []string{"Continue this effort", "New effort from this one", "Review results"}
			if len(m.suggestions) > 0 {
				builtLabels = append(builtLabels, "Permission suggestions")
			}
			for i, label := range builtLabels {
				idx := len(m.goals) + i
				mark := "  "
				if m.goalIdx == idx && m.statusSection == "goals" && m.focus == focusWork {
					mark = " >"
				}
				b.WriteString(mark + "  " + label + "\n")
			}
		}
	} else {
		b.WriteString(dimStyle.Render("  R retry  S skip  C cancel build") + "\n")
	}
	b.WriteString("\n")
	active := m.rowsOf("active")
	capN := m.parallel
	if capN < 1 {
		capN = 1
	}
	m.writeSectionWidth(&b, fmt.Sprintf("Active %d/%d", len(active), capN), "active", active, width)
	m.writeSectionWidth(&b, "Done", "done", m.rowsOf("done"), width)
	m.writeSectionWidth(&b, "Attention", "attention", m.rowsOf("attention"), width)
	m.writeSectionWidth(&b, "Plan", "plan", m.rowsOf("plan"), width)
	if preview := m.planPreview(width); preview != "" {
		b.WriteString(preview)
		if !strings.HasSuffix(preview, "\n") {
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	if len(m.proposals) > 0 {
		b.WriteString(dimStyle.Render("  a: Accept & build  d: Keep current  z: View plan") + "\n")
	}
	if row, ok := m.selectedRow(); ok && row.kind == "plan" && m.focus == focusWork && row.proposal.ID != 0 {
		if body := diffBody(row.proposal.Display); body != "" {
			b.WriteString(colorDiff(body))
			if !strings.HasSuffix(body, "\n") {
				b.WriteByte('\n')
			}
		} else {
			b.WriteString(firstLine(row.proposal.Display) + "\n")
		}
		b.WriteString("\n")
	}
	if row, ok := m.selectedRow(); ok && row.kind == "attention" && m.focus == focusWork {
		if body := diffBody(row.request.Display); body != "" {
			b.WriteString(colorDiff(body))
			if !strings.HasSuffix(body, "\n") {
				b.WriteByte('\n')
			}
			b.WriteString("\n")
		}
	}
	if len(m.proposals) > 0 {
		b.WriteString(dimStyle.Render("  Start build: a or Enter on ▶ Start build") + "\n")
	}
	return lipgloss.NewStyle().Width(width).Render(b.String())
}

func (m *Model) renderChat(width, height int) string {
	head := titleStyle.Render("Chat")
	if m.focus == focusChat || m.chatMax {
		head = selStyle.Render("Chat")
	}
	vpH := height - 3
	if m.mentionOpen {
		vpH -= 6
	}
	if m.question.ID != 0 {
		vpH -= len(m.question.Options) + 2
	}
	if vpH < 1 {
		vpH = 1
	}
	if width < 4 {
		width = 4
	}
	m.input.SetWidth(width - 1)
	m.chatVP.SetWidth(width)
	m.chatVP.SetHeight(vpH)
	content := m.transcript(width)
	if content != m.chatRendered {
		m.chatRendered = content
		m.chatVP.SetContent(content)
		if m.chatFollow {
			m.chatVP.GotoBottom()
		}
	}
	var b strings.Builder
	b.WriteString(head + "\n")
	b.WriteString(m.chatVP.View())
	if !strings.HasSuffix(m.chatVP.View(), "\n") {
		b.WriteByte('\n')
	}
	if width >= 20 {
		b.WriteString(dimStyle.Render(strings.Repeat("─", width)) + "\n")
	}
	b.WriteString(dimStyle.Render(m.statusLine()) + "\n")
	if card := m.renderQuestion(width); card != "" {
		b.WriteString(card + "\n")
	}
	if m.focus == focusChat && m.chatInsert {
		b.WriteString(m.input.View())
	} else if strings.TrimSpace(m.input.Value()) != "" {
		b.WriteString(m.input.Value())
	} else {
		b.WriteString(dimStyle.Render(m.input.Placeholder))
	}
	if m.mentionOpen && m.focus == focusChat {
		b.WriteByte('\n')
		b.WriteString(m.renderMentions(width))
	}
	return lipgloss.NewStyle().Width(width).Render(b.String())
}

func (m *Model) renderMentions(width int) string {
	if len(m.mentionFiles) == 0 {
		return dimStyle.Render("  no files")
	}
	var b strings.Builder
	limit := len(m.mentionFiles)
	if limit > 6 {
		limit = 6
	}
	start := 0
	if m.mentionIdx >= limit {
		start = m.mentionIdx - limit + 1
	}
	for i := start; i < len(m.mentionFiles) && i < start+limit; i++ {
		label := fitEnd(m.mentionFiles[i], width-2)
		b.WriteString(m.item(i == m.mentionIdx, label))
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

type paintedChat struct {
	id    int64
	body  string
	width int
	text  string
}

func paintChatLine(line store.Chat, width int) string {
	if line.Role == "user" {
		return titleStyle.Render("you") + "\n" + wrapPlain(line.Body, width)
	}
	return titleStyle.Render("orchestrator") + "\n" + RenderMarkdown(line.Body, width)
}

func (m *Model) transcript(width int) string {
	if m.selActive {
		return m.renderSelectLines(width)
	}
	draft := m.draft
	if draft != "" && len(m.chats) > 0 {
		last := m.chats[len(m.chats)-1]
		if last.Role == "orchestrator" && last.Body == draft {
			draft = ""
		}
	}
	if len(m.chats) == 0 && draft == "" {
		return dimStyle.Render("quiet")
	}
	if len(m.chatPaint) > len(m.chats) {
		m.chatPaint = m.chatPaint[:len(m.chats)]
	}
	var b strings.Builder
	for i, line := range m.chats {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(m.cachedChatLine(i, line, width))
	}
	if draft != "" {
		if len(m.chats) > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(titleStyle.Render("orchestrator") + "\n")
		b.WriteString(m.cachedDraft(draft, width))
	}
	return b.String()
}

func (m *Model) renderSelectLines(width int) string {
	if len(m.selectLines) == 0 {
		return dimStyle.Render("(no content)")
	}
	start, end := m.selStart, m.selEnd
	if start.line > end.line || (start.line == end.line && start.col > end.col) {
		start, end = end, start
	}
	var b strings.Builder
	inv := lipgloss.NewStyle().Reverse(true)
	for i, sl := range m.selectLines {
		if i > 0 {
			b.WriteByte('\n')
		}
		raw := sl.raw
		runes := []rune(raw)
		if i >= start.line && i <= end.line {
			if i == start.line && i == end.line {
				// Same line.
				before := string(runes[:start.col])
				sel := string(runes[start.col:end.col])
				after := string(runes[end.col:])
				b.WriteString(dimStyle.Render(before))
				b.WriteString(inv.Render(sel))
				b.WriteString(dimStyle.Render(after))
			} else if i == start.line {
				before := string(runes[:start.col])
				sel := string(runes[start.col:])
				b.WriteString(dimStyle.Render(before))
				b.WriteString(inv.Render(sel))
			} else if i == end.line {
				sel := string(runes[:end.col])
				after := string(runes[end.col:])
				b.WriteString(inv.Render(sel))
				b.WriteString(dimStyle.Render(after))
			} else {
				b.WriteString(inv.Render(raw))
			}
		} else {
			b.WriteString(dimStyle.Render(raw))
		}
	}
	return b.String()
}

func (m *Model) cachedChatLine(i int, line store.Chat, width int) string {
	if i < len(m.chatPaint) {
		p := m.chatPaint[i]
		if p.id == line.ID && p.body == line.Body && p.width == width {
			return p.text
		}
	}
	text := paintChatLine(line, width)
	row := paintedChat{id: line.ID, body: line.Body, width: width, text: text}
	m.chatPaints++
	if i < len(m.chatPaint) {
		m.chatPaint[i] = row
		return text
	}
	if i == len(m.chatPaint) {
		m.chatPaint = append(m.chatPaint, row)
		return text
	}
	for len(m.chatPaint) < i {
		m.chatPaint = append(m.chatPaint, paintedChat{})
	}
	m.chatPaint = append(m.chatPaint, row)
	return text
}

func (m *Model) cachedDraft(draft string, width int) string {
	if m.draftSource == draft && m.draftWidth == width {
		return m.draftPaint
	}
	m.draftSource = draft
	m.draftWidth = width
	m.chatPaints++
	m.draftPaint = RenderMarkdown(draft, width) + dimStyle.Render("▌")
	return m.draftPaint
}

func (m *Model) renderQuestion(width int) string {
	if m.question.ID == 0 || m.question.Status != "pending" {
		return ""
	}
	var b strings.Builder
	b.WriteString(titleStyle.Render(fitEnd(m.question.Question, width)) + "\n")
	for i, opt := range m.question.Options {
		label := fmt.Sprintf("%d %s", i+1, opt)
		b.WriteString(m.item(m.focus == focusChat && !m.chatInsert && i == m.questionIdx, fitEnd(label, width-2)))
		if i < len(m.question.Options)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (m *Model) statusBusy() bool {
	if m.chatStatus == "sending" {
		return true
	}
	if m.orchActivity == "thinking" || m.orchActivity == "proposal pending" || m.orchActivity == "awaiting goals" || strings.HasPrefix(m.orchActivity, "tool:") {
		return true
	}
	if m.orchPhase == store.PhaseBuilding {
		return true
	}
	return false
}

func (m *Model) statusLine() string {
	text := m.statusText()
	if !m.statusBusy() {
		return text
	}
	return spinGlyph(m.spinFrame) + " " + text
}

func spinGlyph(frame int) string {
	const frames = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"
	r := []rune(frames)
	if len(r) == 0 {
		return ""
	}
	if frame < 0 {
		frame = 0
	}
	return string(r[frame%len(r)])
}

func (m *Model) statusText() string {
	if m.chatStatus == "sending" {
		return "sending"
	}
	if !m.orchRunning {
		return "orchestrator is not running"
	}
	if m.draft != "" && (m.orchActivity == "" || m.orchActivity == "thinking") {
		return m.phaseLabel()
	}
	if m.orchActivity != "" {
		switch m.orchActivity {
		case "thinking":
			return m.phaseLabel() + " · thinking"
		case "proposal pending":
			return m.phaseLabel() + " · Plan ready — a to accept, d to deny"
		case "awaiting goals":
			return m.phaseLabel() + " · awaiting goals"
		}
		if name, ok := strings.CutPrefix(m.orchActivity, "tool:"); ok {
			return m.phaseLabel() + " · " + toolStatus(name)
		}
		return m.phaseLabel() + " · " + m.orchActivity
	}
	return m.phaseLabel()
}

func (m *Model) phaseLabel() string {
	if m.orchPhase == store.PhaseBuilding {
		return "building"
	}
	if m.orchPhase == store.PhaseBuilt || m.isEffortBuilt() {
		return "built"
	}
	return "idle"
}

func toolStatus(name string) string {
	base, extra, _ := strings.Cut(name, " ")
	switch base {
	case "read_file":
		if extra != "" {
			return "reading " + extra
		}
		return "reading"
	case "search":
		return "searching"
	case "list_dir":
		return "listing"
	case "propose_plan":
		return "proposing a plan"
	case "spawn_task":
		return "starting a task"
	case "ask_user_question":
		return "asking a question"
	default:
		if extra != "" {
			return base + " " + extra
		}
		return base
	}
}

func (m *Model) sectionHead(section, title string) string {
	if m.focus == focusWork && !m.chatMax && !m.workMax && m.statusSection == section {
		return selStyle.Render(title)
	}
	return titleStyle.Render(title)
}

func (m *Model) writeSection(b *strings.Builder, title string, rows []planRow) {
	m.writeSectionWidth(b, title, "", rows, m.width)
}

func (m *Model) writeSectionWidth(b *strings.Builder, title, section string, rows []planRow, width int) {
	b.WriteString(m.sectionHead(section, title) + "\n")
	if len(rows) == 0 {
		b.WriteString(dimStyle.Render("  none") + "\n\n")
		return
	}
	for _, row := range rows {
		b.WriteString(m.item(m.rowIs(row), fitEnd(row.label, width-2)) + "\n")
	}
	b.WriteString("\n")
}

func (m *Model) renderAttention() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", titleStyle.Render("Attention"))
	if len(m.pending) == 0 {
		b.WriteString(dimStyle.Render("  nothing waiting") + "\n")
	}
	for i, r := range m.pending {
		mark := " "
		if r.Destructive {
			mark = "!"
		}
		label := fmt.Sprintf("%s %s  %s  %s", mark, r.AgentID, r.Kind, firstLine(r.Display))
		b.WriteString(m.item(i == m.attnIdx, fitEnd(label, m.width-2)) + "\n")
	}
	b.WriteString("\n")
	if m.attnIdx >= 0 && m.attnIdx < len(m.pending) {
		if body := diffBody(m.pending[m.attnIdx].Display); body != "" {
			b.WriteString("\n")
			b.WriteString(colorDiff(body))
			if !strings.HasSuffix(body, "\n") {
				b.WriteByte('\n')
			}
		}
	}
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("a once  A session  b batch  p project  d deny  y confirms destructive  q back") + "\n")
	if m.note != "" {
		b.WriteString(warnStyle.Render(m.note) + "\n")
	}
	return b.String()
}

func (m *Model) renderAgent() string {
	var b strings.Builder
	ag := m.detail
	fmt.Fprintf(&b, "%s\n", titleStyle.Render(ag.ID+"  "+ag.Status+"  "+ag.Title))
	if m.taskFile != nil {
		if m.taskFile.ModelName != "" {
			b.WriteString(dimStyle.Render("Model: "+m.taskFile.ModelName) + "\n")
			if m.taskFile.ModelBase != "" {
				b.WriteString(dimStyle.Render("URL: "+m.taskFile.ModelBase) + "\n")
			}
		}
		if m.taskFile.Goal != "" {
			b.WriteString("\nGoal\n")
			b.WriteString(RenderMarkdown(m.taskFile.Goal, m.width-4) + "\n")
		}
		if m.taskFile.Summary != "" {
			b.WriteString("\nSummary\n")
			b.WriteString(RenderMarkdown(m.taskFile.Summary, m.width-4) + "\n")
		}
		b.WriteString("\nProgress\n")
		for _, todo := range m.taskFile.Todos {
			box := " "
			if todo.Done {
				box = "x"
			}
			fmt.Fprintf(&b, "  [%s] %s\n", box, todo.Text)
		}
	}
	b.WriteString("\nLog\n")
	if len(m.logs) == 0 {
		b.WriteString(dimStyle.Render("  (empty)") + "\n")
	}
	for _, l := range m.logs {
		fmt.Fprintf(&b, "  %s\n", fitEnd(l.Body, m.width-2))
	}
	if req, ok := m.currentRequest(); ok {
		b.WriteString("\n")
		b.WriteString(warnStyle.Render("needs approval: "+firstLine(req.Display)) + "\n")
		if body := diffBody(req.Display); body != "" {
			b.WriteString(colorDiff(body))
			if !strings.HasSuffix(body, "\n") {
				b.WriteByte('\n')
			}
		}
	}
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("q back  a once  A session  d deny  j/k scroll") + "\n")
	if m.note != "" {
		b.WriteString(warnStyle.Render(m.note) + "\n")
	}
	// Render into viewport for scrolling.
	vpH := m.height - 2
	if vpH < 1 {
		vpH = 1
	}
	m.agentVP.SetWidth(m.width)
	m.agentVP.SetHeight(vpH)
	m.agentVP.SetContent(b.String())
	return m.agentVP.View()
}

func (m *Model) renderExpand(width, height int) string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(m.expandTitle) + "\n\n")
	b.WriteString(RenderMarkdown(m.expandContent, width-4) + "\n")
	b.WriteString(dimStyle.Render("q or esc to close") + "\n")
	if m.note != "" {
		b.WriteString(warnStyle.Render(m.note) + "\n")
	}
	return lipgloss.NewStyle().Width(width).Render(b.String())
}

func (m *Model) renderOutcome(width, height int) string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Built — "+filepath.Base(m.openRoot)) + "\n\n")
	content := m.outcomeContent
	if content == "" {
		content = "(loading...)"
	}
	vpH := height - 4
	if vpH < 1 {
		vpH = 1
	}
	if width < 4 {
		width = 4
	}
	m.outcomeVP.SetWidth(width)
	m.outcomeVP.SetHeight(vpH)
	rendered := RenderMarkdown(content, width)
	if rendered == "" {
		rendered = dimStyle.Render("(empty)")
	}
	m.outcomeVP.SetContent(rendered)
	b.WriteString(m.outcomeVP.View())
	if !strings.HasSuffix(m.outcomeVP.View(), "\n") {
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	b.WriteString(dimStyle.Render("j/k scroll  q: Back") + "\n")
	if m.note != "" {
		b.WriteString(warnStyle.Render(m.note) + "\n")
	}
	return lipgloss.NewStyle().Width(width).Render(b.String())
}

func (m *Model) renderSuggest(width, height int) string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Permission Suggestions") + "\n\n")
	if len(m.suggestions) == 0 {
		b.WriteString(dimStyle.Render("  none") + "\n")
	} else {
		for i, sug := range m.suggestions {
			mark := "  "
			if i == m.suggestSel {
				mark = "> "
			}
			label := fmt.Sprintf("%s  %s", sug.Kind, sug.Display)
			if i == m.suggestSel {
				b.WriteString(selStyle.Render(mark+label) + "\n")
			} else {
				b.WriteString(mark + label + "\n")
			}
		}
		b.WriteString("\n")
		if m.suggestSel >= 0 && m.suggestSel < len(m.suggestions) {
			sug := m.suggestions[m.suggestSel]
			b.WriteString(dimStyle.Render("Rule key: "+sug.RuleKey) + "\n")
			b.WriteString(dimStyle.Render("Traits: "+sug.Traits) + "\n")
			b.WriteString(dimStyle.Render("Status: "+sug.Status) + "\n")
			b.WriteString(dimStyle.Render("Type: "+sug.Kind) + "\n")
			if sug.CapID != "" {
				b.WriteString(dimStyle.Render("Capability: "+sug.CapID) + "\n")
			}
			b.WriteString("\n")
		}
		b.WriteString(dimStyle.Render("a: Accept  d: Dismiss  j/k move  q/esc close") + "\n")
	}
	if m.note != "" {
		b.WriteString(warnStyle.Render(m.note) + "\n")
	}
	return lipgloss.NewStyle().Width(width).Render(b.String())
}

func (m *Model) renderLine(title, hint string) string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(title) + "\n\n")
	b.WriteString(m.input.View() + "\n\n")
	b.WriteString(dimStyle.Render(hint) + "\n")
	if m.note != "" {
		b.WriteString(warnStyle.Render(m.note) + "\n")
	}
	return b.String()
}

func (m *Model) rowsOf(section string) []planRow {
	var out []planRow
	for _, row := range m.rows {
		if row.section == section {
			out = append(out, row)
		}
	}
	return out
}

func (m *Model) rowIs(row planRow) bool {
	if m.rowIdx < 0 || m.rowIdx >= len(m.rows) {
		return false
	}
	cur := m.rows[m.rowIdx]
	return cur.section == row.section && cur.label == row.label && cur.kind == row.kind
}

func (m *Model) item(selected bool, text string) string {
	prefix := "  "
	if selected {
		prefix = "> "
	}
	line := prefix + text
	if selected {
		return selStyle.Render(line)
	}
	return line
}

func (m *Model) attentionCount() int {
	return len(m.pending) + m.proposalCount
}

func activeStatus(status string) bool {
	switch status {
	case task.StatusPending, task.StatusInProgress, task.StatusBlocked:
		return true
	default:
		return false
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func diffBody(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return ""
}

func colorDiff(s string) string {
	var b strings.Builder
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		painted := line
		switch {
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---"):
			painted = dimStyle.Render(line)
		case strings.HasPrefix(line, "+"):
			painted = lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Render(line)
		case strings.HasPrefix(line, "-"):
			painted = lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Render(line)
		case strings.HasPrefix(line, "@@"):
			painted = dimStyle.Render(line)
		}
		b.WriteString(painted)
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func fitEnd(s string, width int) string {
	r := []rune(s)
	if width <= 1 || len(r) <= width {
		return s
	}
	return "…" + string(r[len(r)-(width-1):])
}
