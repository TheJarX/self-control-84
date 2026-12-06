// Package tui is the ctrl84 dashboard.
package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/thejarx/self-control-84/internal/agent"
	"github.com/thejarx/self-control-84/internal/effort"
	"github.com/thejarx/self-control-84/internal/plan"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/redact"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

const pollEvery = 200 * time.Millisecond

type screen int

const (
	scrDash screen = iota
	scrPlan
	scrAttn
	scrAgent
	scrSpawn
	scrInit
	scrRepo
	scrSettings
	scrExpand
	scrOutcome
	scrSuggest
)

type focusPane int

const (
	focusWork focusPane = iota
	focusChat
)

// Config is the dashboard's runtime context.
type Config struct {
	ConfigDir string
	SessionID string
	DB        *store.Store
	Global    project.GlobalConfig
	CWD       string
}

func (m *Model) resolvedModel(role string) project.ModelConfig {
	projCfg, err := project.LoadProject(m.openRoot)
	if err != nil {
		return m.global.Model
	}
	return project.ResolveModel(m.global, projCfg, role)
}

// Model is the Bubble Tea model.
type Model struct {
	configDir string
	session   string
	db        *store.Store
	global    project.GlobalConfig
	cwd       string
	width     int
	height    int

	projects      []string
	agents        []agentRow
	pending       []store.Request
	logs          []store.Log
	taskFile      *task.File
	openRoot      string
	effort        string
	efforts       []effort.Info
	goals         []string
	goalNote      string
	planBody      string
	goalMarks     []string
	parallel      int
	statusSection string
	chats         []store.Chat
	draft         string
	question      store.Question
	questionIdx   int
	proposals     []store.Proposal
	proposalCount int
	agentTotal    int
	workingTotal  int
	doneTotal     int
	workingBy     map[string]int
	rows          []planRow
	rowIdx        int
	goalIdx       int
	detail        agentRow
	pin           string
	orchID        map[string]string

	screen        screen
	focus         focusPane
	chatInsert    bool
	chatMax       bool
	workMax       bool
	namingEffort  bool
	spinFrame     int
	chatVP        viewport.Model
	planVP        viewport.Model
	outcomeVP     viewport.Model
	agentVP       viewport.Model
	chatFollow    bool
	chatRendered  string
	chatPaint     []paintedChat
	draftSource   string
	draftWidth    int
	draftPaint    string
	planSource    string
	planWidth     int
	planPaints    int
	chatPaints    int
	spinning      bool
	chatStatus    string
	pendingChatID int64
	orchActivity  string
	orchPhase     string
	orchRunning   bool
	orchLiveID    string
	mentionOpen   bool
	mentionIdx    int
	mentionFiles  []string
	pendingSpawns []store.Spawn
	startedSpawns map[int64]bool
	dashSel       int
	attnIdx       int
	help          bool
	armed         bool
	armedID       int64
	note          string
	input         textinput.Model
	procs         map[string]*os.Process
	hits          layout

	sett settingsForm

	palette paletteState

	expandContent string
	expandTitle   string

	outcomeContent string
	forkParent     string

	suggestions   []store.Suggestion
	suggestSel    int
	suggestActive bool

	lastScreen screen
	lastFocus  focusPane

	selectedChatID int64

	// Text selection state for mouse drag.
	selectLines []selectLine
	selActive   bool
	selStart    textPos
	selEnd      textPos
}

// selectLine is one raw source line in the chat transcript.
type selectLine struct {
	msgID int64
	raw   string
}

// textPos is a position in the raw source, using rune indexes.
type textPos struct {
	line int
	col  int
}

type settingsForm struct {
	focus   int
	insert  bool
	dirty   bool
	global  project.GlobalConfig
	draft   project.ModelConfig
	note    string
	testing bool
	testOK  bool
}

type planRow struct {
	section  string
	kind     string
	label    string
	agent    agentRow
	request  store.Request
	proposal store.Proposal
}

type agentRow struct {
	store.Agent
	Title string
}

type layout struct {
	projectRow0 int
	nProjects   int
}

type procMsg struct {
	id     string
	root   string
	proc   *os.Process
	note   string
	failed bool
}

type pollMsg struct{}

type spinMsg struct{}

type snap struct {
	projects      []string
	agents        []agentRow
	pending       []store.Request
	logs          []store.Log
	taskFile      *task.File
	effort        string
	efforts       []effort.Info
	goals         []string
	goalNote      string
	planBody      string
	parallel      int
	chats         []store.Chat
	draft         string
	question      store.Question
	proposals     []store.Proposal
	proposalCount int
	agentTotal    int
	workingTotal  int
	doneTotal     int
	workingBy     map[string]int
	orchActivity  string
	orchPhase     string
	orchRunning   bool
	orchID        string
	spawns        []store.Spawn
	suggestions   []store.Suggestion
	err           error
}

// New builds a dashboard model.
func New(cfg Config) *Model {
	in := textinput.New()
	in.Placeholder = "message the orchestrator"
	in.CharLimit = 2000
	in.SetWidth(72)
	return &Model{
		configDir:     cfg.ConfigDir,
		session:       cfg.SessionID,
		db:            cfg.DB,
		global:        cfg.Global,
		cwd:           cfg.CWD,
		input:         in,
		procs:         map[string]*os.Process{},
		orchID:        map[string]string{},
		startedSpawns: map[int64]bool{},
		chatFollow:    true,
		chatVP:        viewport.New(viewport.WithWidth(40), viewport.WithHeight(8)),
		planVP:        viewport.New(viewport.WithWidth(40), viewport.WithHeight(8)),
		outcomeVP:     viewport.New(viewport.WithWidth(40), viewport.WithHeight(8)),
		agentVP:       viewport.New(viewport.WithWidth(40), viewport.WithHeight(8)),
		dashSel:       1,
		width:         80,
		height:        24,
	}
}

func (m *Model) Init() tea.Cmd { return m.loadCmd() }

func (m *Model) pollInterval() time.Duration {
	if m.draft != "" {
		return 50 * time.Millisecond
	}
	return pollEvery
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.width > 4 {
			m.input.SetWidth(m.width - 4)
		}
		return m, nil
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			m.click(msg.X, msg.Y)
		}
		return m, nil
	case tea.MouseMotionMsg:
		if m.selActive && msg.Button == tea.MouseLeft {
			m.selEnd = m.posFromMouse(msg.X, msg.Y)
			m.selActive = true
		}
		return m, nil
	case tea.MouseReleaseMsg:
		if m.selActive {
			// Normalize so start <= end.
			if m.selStart.line > m.selEnd.line || (m.selStart.line == m.selEnd.line && m.selStart.col > m.selEnd.col) {
				m.selStart, m.selEnd = m.selEnd, m.selStart
			}
		}
		return m, nil
	case tea.MouseWheelMsg:
		m.mouseWheel(msg.X, msg.Button)
		return m, nil
	case tea.KeyPressMsg:
		return m, m.onKey(msg)
	case tea.PasteStartMsg, tea.PasteEndMsg:
		return m, nil
	case tea.PasteMsg:
		m.handlePaste(msg.Content)
		return m, nil
	case procMsg:
		if msg.failed {
			delete(m.orchID, msg.root)
		}
		if msg.note != "" {
			m.note = msg.note
		}
		if msg.id != "" && msg.root != "" {
			m.orchID[msg.root] = msg.id
		}
		if msg.proc != nil && msg.id != "" {
			m.procs[msg.id] = msg.proc
		}
		return m, nil
	case snap:
		if msg.err != nil {
			m.note = msg.err.Error()
		}
		m.projects = msg.projects
		m.agents = msg.agents
		m.pending = msg.pending
		m.logs = msg.logs
		m.taskFile = msg.taskFile
		m.efforts = msg.efforts
		m.goals = msg.goals
		m.goalNote = msg.goalNote
		m.planBody = msg.planBody
		m.parallel = msg.parallel
		m.applyChats(msg.chats)
		m.draft = msg.draft
		if msg.question.ID != m.question.ID {
			m.questionIdx = 0
		}
		m.question = msg.question
		m.orchActivity = msg.orchActivity
		m.orchPhase = msg.orchPhase
		m.orchRunning = msg.orchRunning
		m.orchLiveID = msg.orchID
		m.pendingSpawns = msg.spawns
		m.suggestions = msg.suggestions
		m.proposals = msg.proposals
		m.proposalCount = msg.proposalCount
		m.agentTotal = msg.agentTotal
		m.workingTotal = msg.workingTotal
		m.doneTotal = msg.doneTotal
		m.workingBy = msg.workingBy
		m.dashSel = clamp(m.dashSel, len(m.projects)+1)
		m.attnIdx = clamp(m.attnIdx, len(m.pending))
		if m.pin != "" {
			for i, p := range m.projects {
				if p == m.pin {
					m.dashSel = i + 1
				}
			}
			m.pin = ""
		}
		m.rebuildRows()
		if m.armed && !m.pendingHas(m.armedID) {
			m.armed = false
		}
		m.kickSpawns()
		return m, tea.Batch(tea.Tick(m.pollInterval(), func(time.Time) tea.Msg { return pollMsg{} }), m.spinCmd())
	case settingsTestMsg:
		m.applyTestResult(msg)
		return m, nil
	case settingsSaveMsg:
		m.applySettings(msg)
		if msg.err == "" && m.screen == scrSettings {
			m.screen = scrDash
			if m.openRoot != "" {
				m.screen = scrRepo
			}
		}
		return m, nil
	case pollMsg:
		return m, m.loadCmd()
	case spinMsg:
		m.spinning = false
		if m.statusBusy() {
			m.spinFrame++
		}
		return m, m.spinCmd()
	}
	if m.composing() {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) onKey(msg tea.KeyPressMsg) tea.Cmd {
	k := keyOf(msg)
	if k == "ctrl+c" {
		return m.quit()
	}
	if m.palette.active {
		if k == "ctrl+p" {
			m.togglePalette()
			return nil
		}
		return m.paletteKey(k)
	}
	if k == "ctrl+p" {
		m.togglePalette()
		return nil
	}
	if m.armed && k != "y" {
		m.armed = false
		m.note = "confirmation cancelled"
		return nil
	}
	if m.help {
		m.help = false
		return nil
	}
	if m.screen == scrSettings {
		return m.settingsKey(msg)
	}
	if m.namingEffort || m.screen == scrSpawn || m.screen == scrInit {
		return m.lineKey(msg)
	}
	if m.armed {
		m.confirm()
		return nil
	}
	if m.screen == scrPlan && m.focus == focusChat {
		return m.chatKey(msg)
	}
	switch k {
	case "q":
		return m.back()
	case "?":
		m.help = true
	case "esc":
		if m.screen == scrSuggest {
			m.screen = scrPlan
			return nil
		}
		if m.screen == scrExpand {
			m.screen = scrPlan
			return nil
		}
		if m.screen == scrPlan && (m.workMax || m.chatMax) {
			m.workMax = false
			m.chatMax = false
			return nil
		}
	case "z":
		if m.screen == scrPlan && m.focus == focusWork {
			m.toggleFocusedMax()
			return nil
		}
	case "K":
		if m.screen == scrPlan && m.focus == focusWork {
			m.jumpSection(-1)
			return nil
		}
	case "J":
		if m.screen == scrPlan && m.focus == focusWork {
			m.jumpSection(1)
			return nil
		}
	case "up", "k":
		if m.screen == scrSuggest {
			m.suggestSel--
			if m.suggestSel < 0 {
				m.suggestSel = len(m.suggestions) - 1
			}
			return nil
		}
		if m.screen == scrOutcome {
			m.outcomeVP.ScrollUp(1)
			return nil
		}
		if m.screen == scrAgent {
			m.agentVP.ScrollUp(1)
			return nil
		}
		if m.readingPlan() {
			m.scrollPlan(-1)
			return nil
		}
		m.move(-1)
	case "down", "j":
		if m.screen == scrSuggest {
			m.suggestSel++
			if m.suggestSel >= len(m.suggestions) {
				m.suggestSel = 0
			}
			return nil
		}
		if m.screen == scrOutcome {
			m.outcomeVP.ScrollDown(1)
			return nil
		}
		if m.screen == scrAgent {
			m.agentVP.ScrollDown(1)
			return nil
		}
		if m.readingPlan() {
			m.scrollPlan(1)
			return nil
		}
		m.move(1)
	case "tab":
		if m.screen == scrPlan && m.openRoot != "" {
			return m.toggleFocus()
		}
	case "enter":
		if m.screen == scrDash {
			if m.dashSel == 0 {
				return m.focusLine(scrInit, "directory path")
			}
			return m.openRepo()
		}
		if m.screen == scrRepo {
			if m.rowIdx >= 0 && m.rowIdx < len(m.efforts) {
				return m.openEffort(m.efforts[m.rowIdx].ID)
			}
		}
		if m.screen == scrPlan {
			if row, ok := m.selectedRow(); ok && row.kind == "build_action" && row.proposal.ID != 0 {
				m.acceptProposal(row.proposal)
				return m.loadCmd()
			}
			if row, ok := m.selectedRow(); ok && row.kind == "agent" {
				m.detail = row.agent
				m.screen = scrAgent
				return nil
			}
			if m.focus == focusWork {
				if m.statusSection == "goals" && m.goalIdx >= 0 {
					goalsLen := len(m.goals)
					if m.goalIdx < goalsLen {
						m.expandTitle = "Goal"
						m.expandContent = m.goals[m.goalIdx]
						m.screen = scrExpand
						return nil
					}
					// Built actions
					actionIdx := m.goalIdx - goalsLen
					switch actionIdx {
					case 0: // Continue this effort
						if m.orchLiveID != "" {
							if err := agent.ContinueEffort(m.db, m.orchLiveID); err != nil {
								m.note = err.Error()
							} else {
								m.orchPhase = store.PhasePlanning
								m.note = "effort continued — propose new changes"
							}
							return m.loadCmd()
						}
					case 1: // New effort from this one
						if m.openRoot != "" && m.effort != "" {
							m.forkParent = m.effort
							suggested := effort.SuggestName(m.openRoot, m.efforts)
							m.focusLine(scrSpawn, "fork: "+suggested)
							m.note = "enter a name for the new effort"
							return nil
						}
					case 2: // Review results
						return m.openOutcome()
					}
				}
				if row, ok := m.selectedRow(); ok && row.kind == "attention" {
					m.expandTitle = "Request"
					m.expandContent = row.request.Display
					m.screen = scrExpand
					return nil
				}
			}
		}
	case "i":
		if m.screen == scrDash {
			return m.focusLine(scrInit, "directory path")
		}
	case "n":
		if m.screen == scrRepo && m.openRoot != "" {
			return m.startNaming()
		}
		if m.screen == scrPlan && m.openRoot != "" {
			return m.focusLine(scrSpawn, "describe the task")
		}
	case "o":
		if m.screen == scrPlan && m.isEffortBuilt() {
			return m.openOutcome()
		}
	case "c":
		if m.screen == scrPlan && m.openRoot != "" {
			m.focus = focusChat
			m.chatInsert = true
			m.input.Placeholder = "message the orchestrator"
			return m.input.Focus()
		}
	case "s":
		if m.screen == scrDash || m.screen == scrRepo || (m.screen == scrPlan && m.focus == focusWork && !m.chatInsert) {
			m.startSettings()
		}
	case "C":
		if m.screen == scrPlan && m.focus == focusWork && m.orchPhase == store.PhaseBuilding && m.orchLiveID != "" {
			if err := m.db.SetPhase(m.orchLiveID, store.PhasePlanning); err != nil {
				m.note = err.Error()
			} else {
				m.orchPhase = store.PhasePlanning
				m.note = "build cancelled"
			}
			return m.loadCmd()
		}
	case "R":
		if m.screen == scrPlan && m.focus == focusWork && m.orchLiveID != "" && len(m.goals) > 0 && m.goalIdx < len(m.goals) {
			goal := m.goals[m.goalIdx]
			tf, err := agent.RetryGoal(m.db, m.openRoot, m.effort, goal)
			if err != nil {
				m.note = err.Error()
			} else {
				m.note = "retrying " + tf.ID
				if m.orchPhase == store.PhaseBuilt || m.orchPhase == store.PhasePlanning {
					if err := m.db.SetPhase(m.orchLiveID, store.PhaseBuilding); err != nil {
						m.note = err.Error()
					} else {
						m.orchPhase = store.PhaseBuilding
					}
				}
			}
			return m.loadCmd()
		}
	case "S":
		if m.screen == scrPlan && m.focus == focusWork && len(m.goals) > 0 && m.goalIdx < len(m.goals) {
			goal := m.goals[m.goalIdx]
			if err := agent.SkipGoal(m.openRoot, m.effort, goal); err != nil {
				m.note = err.Error()
			} else {
				m.note = "skipped goal"
			}
			return m.loadCmd()
		}
	case "t":
		if m.screen == scrDash {
			m.screen = scrAttn
		}
	case "a":
		if m.screen == scrSuggest {
			if m.suggestSel >= 0 && m.suggestSel < len(m.suggestions) {
				sug := m.suggestions[m.suggestSel]
				if err := agent.ApplySuggestion(m.openRoot, sug); err != nil {
					m.note = err.Error()
				} else if err := m.db.ResolveSuggestion(sug.ID, "accepted"); err != nil {
					m.note = err.Error()
				} else {
					m.note = "permission rule accepted"
				}
				return m.loadCmd()
			}
		}
		if m.screen == scrPlan {
			if p, ok := m.planProposal(); ok {
				m.acceptProposal(p)
				return m.loadCmd()
			}
			if row, ok := m.selectedRow(); ok && row.kind == "build_action" && row.proposal.ID != 0 {
				m.acceptProposal(row.proposal)
				return m.loadCmd()
			}
			if m.focus == focusWork && len(m.proposals) > 0 {
				row, ok := m.selectedRow()
				if !ok || (row.kind != "attention" && row.kind != "agent") {
					m.acceptProposal(m.proposals[0])
					return m.loadCmd()
				}
			}
			// If the selected row is an attention request, resolve it.
			if row, ok := m.selectedRow(); ok && row.kind == "attention" {
				m.resolve("approved_once")
			} else if m.orchPhase == store.PhaseBuilding {
				m.note = "build in progress — C to cancel, R/S for goals"
			} else if m.orchPhase == store.PhaseBuilt {
				m.note = "build complete — R to retry, S to skip goals"
			} else if len(m.proposals) == 0 {
				m.note = "no proposal yet — ask the orchestrator in the chat"
			} else {
				m.resolve("approved_once")
			}
		} else if m.screen == scrAttn || m.screen == scrAgent {
			m.resolve("approved_once")
		} else if m.screen == scrDash || m.screen == scrRepo {
			m.note = "open an effort first"
		}
	case "P":
		if m.screen == scrPlan && len(m.suggestions) > 0 {
			m.suggestSel = 0
			m.suggestActive = true
			m.screen = scrSuggest
		}
	case "A":
		if m.screen == scrPlan {
			if row, ok := m.selectedRow(); ok && row.kind == "plan" {
				m.note = "a plan change cannot be remembered for the session"
				return nil
			}
		}
		m.resolve("approved_session")
	case "d":
		if m.screen == scrSuggest {
			if m.suggestSel >= 0 && m.suggestSel < len(m.suggestions) {
				if err := m.db.ResolveSuggestion(m.suggestions[m.suggestSel].ID, "dismissed"); err != nil {
					m.note = err.Error()
				} else {
					m.note = "suggestion dismissed"
				}
				return m.loadCmd()
			}
		}
		if m.screen == scrPlan {
			if p, ok := m.planProposal(); ok {
				if err := m.db.ResolveProposal(p.ID, "denied"); err != nil {
					m.note = err.Error()
				} else {
					m.note = "plan kept"
				}
				return m.loadCmd()
			}
			if m.focus == focusWork && len(m.proposals) > 0 {
				row, ok := m.selectedRow()
				if !ok || (row.kind != "attention" && row.kind != "agent") {
					if err := m.db.ResolveProposal(m.proposals[0].ID, "denied"); err != nil {
						m.note = err.Error()
					} else {
						m.note = "plan kept"
					}
					return m.loadCmd()
				}
			}
			if row, ok := m.selectedRow(); ok && row.kind == "attention" {
				m.resolve("denied")
			} else if m.orchPhase == store.PhaseBuilding {
				m.note = "build in progress — C to cancel, R/S for goals"
			} else if m.orchPhase == store.PhaseBuilt {
				m.note = "build complete — R to retry, S to skip goals"
			} else if len(m.proposals) == 0 {
				m.note = "no proposal yet — ask the orchestrator in the chat"
			} else {
				m.resolve("denied")
			}
		} else if m.screen == scrAttn || m.screen == scrAgent {
			m.resolve("denied")
		} else if m.screen == scrDash || m.screen == scrRepo {
			m.note = "open an effort first"
		}
	case "b":
		m.batch(false)
	case "B":
		m.batch(true)
	case "p":
		m.rememberProject()
	case "y":
		m.confirm()
	}
	return nil
}

func (m *Model) composing() bool {
	return m.namingEffort || m.screen == scrSpawn || m.screen == scrInit || (m.screen == scrPlan && m.focus == focusChat && m.chatInsert)
}

func (m *Model) readingPlan() bool {
	return m.screen == scrPlan && m.focus == focusWork && m.workMax
}

func (m *Model) planProposal() (store.Proposal, bool) {
	if m.screen != scrPlan || m.focus == focusChat {
		return store.Proposal{}, false
	}
	row, ok := m.selectedRow()
	if !ok || row.kind != "plan" {
		return store.Proposal{}, false
	}
	if row.proposal.ID != 0 {
		return row.proposal, true
	}
	return store.Proposal{}, false
}

func (m *Model) toggleFocus() tea.Cmd {
	if m.focus == focusChat {
		m.focus = focusWork
		m.chatInsert = false
		m.mentionOpen = false
		m.input.Blur()
		return nil
	}
	m.focus = focusChat
	m.chatInsert = true
	m.input.Placeholder = "message the orchestrator"
	return m.input.Focus()
}

func (m *Model) toggleFocusedMax() {
	if m.focus == focusChat {
		m.workMax = false
		m.chatMax = !m.chatMax
		return
	}
	if m.workMax {
		m.workMax = false
		return
	}
	if row, ok := m.selectedRow(); ok && row.kind == "plan" {
		m.chatMax = false
		m.workMax = true
	}
}

func (m *Model) spinCmd() tea.Cmd {
	if !m.statusBusy() {
		m.spinning = false
		return nil
	}
	if m.spinning {
		return nil
	}
	m.spinning = true
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return spinMsg{} })
}

func (m *Model) focusLine(next screen, placeholder string) tea.Cmd {
	m.screen = next
	m.note = ""
	m.input.Placeholder = placeholder
	m.input.SetValue("")
	return m.input.Focus()
}

func (m *Model) lineKey(msg tea.KeyPressMsg) tea.Cmd {
	switch keyOf(msg) {
	case "enter":
		if m.namingEffort {
			return m.submitEffort()
		}
		switch m.screen {
		case scrInit:
			return m.submitInit()
		default:
			return m.submit()
		}
	case "esc":
		m.input.Blur()
		m.input.Placeholder = "message the orchestrator"
		if m.namingEffort {
			m.namingEffort = false
			m.input.SetValue("")
			return nil
		}
		switch m.screen {
		case scrInit:
			m.screen = scrDash
		default:
			if m.openRoot != "" {
				m.screen = scrPlan
			} else {
				m.screen = scrDash
			}
		}
		return nil
	default:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return cmd
	}
}

func (m *Model) move(d int) {
	switch m.screen {
	case scrDash:
		m.dashSel = clamp(m.dashSel+d, len(m.projects)+1)
	case scrRepo:
		m.rowIdx = clamp(m.rowIdx+d, len(m.efforts))
	case scrPlan:
		m.moveInSection(d)
	case scrAttn:
		m.attnIdx = clamp(m.attnIdx+d, len(m.pending))
	}
}

func (m *Model) click(x, y int) {
	if m.help {
		return
	}
	if m.screen == scrDash {
		if m.hits.nProjects > 0 && y >= m.hits.projectRow0 && y < m.hits.projectRow0+m.hits.nProjects {
			m.dashSel = y - m.hits.projectRow0
		}
		return
	}
	if m.screen == scrPlan {
		// Determine which pane was clicked based on layout.
		mid := m.width * 2 / 5
		if m.width < 80 {
			if y < m.height/2 {
				m.focus = focusWork
				m.chatInsert = false
				m.input.Blur()
				return
			}
		} else {
			if x < mid {
				m.focus = focusWork
				m.chatInsert = false
				m.input.Blur()
				return
			}
		}
		// Clicked on chat pane.
		if m.focus == focusWork || m.chatInsert {
			m.focus = focusChat
			m.chatInsert = true
			_ = m.input.Focus()
			return
		}
		// Already focused on chat in view mode — start selection.
		m.buildSelectLines()
		pos := m.posFromMouse(x, y)
		m.selStart = pos
		m.selEnd = pos
		m.selActive = true
	}
}

func (m *Model) mouseWheel(x int, button tea.MouseButton) {
	if m.screen == scrOutcome {
		if button == tea.MouseWheelUp {
			m.outcomeVP.ScrollUp(3)
		} else {
			m.outcomeVP.ScrollDown(3)
		}
		return
	}
	if m.screen == scrAgent {
		if button == tea.MouseWheelUp {
			m.agentVP.ScrollUp(3)
		} else {
			m.agentVP.ScrollDown(3)
		}
		return
	}
	if m.screen == scrExpand {
		return // no scrolling in expand
	}
	if m.screen == scrPlan {
		mid := m.width * 2 / 5
		if m.width < 80 {
			if m.chatMax {
				m.scrollChat(0)
				return
			}
			// Stacked: wheel always scrolls chat for now.
			if button == tea.MouseWheelUp {
				m.scrollChat(-3)
			} else {
				m.scrollChat(3)
			}
			return
		}
		if x >= mid {
			if button == tea.MouseWheelUp {
				m.scrollChat(-3)
			} else {
				m.scrollChat(3)
			}
		}
		// Work pane wheel has no viewport, so no scrolling needed.
	}
}

func (m *Model) resolve(status string) {
	req, ok := m.currentRequest()
	if !ok {
		m.note = "nothing to approve"
		return
	}
	if req.Destructive && status == "approved_session" {
		m.note = "session grant is not available for this action"
		return
	}
	if req.Destructive && status == "approved_once" {
		m.armed = true
		m.armedID = req.ID
		m.note = "press y to confirm"
		return
	}
	if err := m.db.Resolve(req.ID, status); err != nil {
		m.note = err.Error()
		return
	}
	m.armed = false
	m.note = status
}

func (m *Model) rememberProject() {
	if m.screen == scrPlan {
		if row, ok := m.selectedRow(); ok && row.kind == "plan" {
			m.note = "a plan change cannot be remembered for the project"
			return
		}
	}
	req, ok := m.currentRequest()
	if !ok {
		m.note = "nothing to approve"
		return
	}
	if req.Destructive {
		m.note = "a destructive command cannot be remembered for the project"
		return
	}
	if req.RuleKey == "" {
		m.note = "this request has no rule to remember"
		return
	}
	if err := m.db.AddProjectGrant(req.ProjectPath, req.RuleKey); err != nil {
		m.note = err.Error()
		return
	}
	m.resolve("approved_once")
	m.note = "remembered for project"
}

func (m *Model) batch(session bool) {
	req, ok := m.currentRequest()
	if !ok {
		m.note = "nothing to approve"
		return
	}
	if req.Destructive {
		m.note = "a destructive command cannot be batch approved"
		return
	}
	if req.RuleKey == "" {
		m.note = "this request has no rule to match"
		return
	}
	status := "approved_once"
	if session {
		status = "approved_session"
		if err := m.db.AddGrant(m.session, req.ProjectPath, req.RuleKey); err != nil {
			m.note = err.Error()
			return
		}
	}
	approved, skipped := 0, 0
	for _, r := range m.pending {
		if r.ProjectPath != req.ProjectPath {
			continue
		}
		if r.Destructive {
			skipped++
			continue
		}
		if r.RuleKey != req.RuleKey {
			continue
		}
		if err := m.db.Resolve(r.ID, status); err != nil {
			m.note = err.Error()
			return
		}
		approved++
	}
	m.armed = false
	m.note = fmt.Sprintf("approved %d, skipped %d destructive", approved, skipped)
}

func (m *Model) confirm() {
	if !m.armed {
		return
	}
	if err := m.db.Resolve(m.armedID, "approved_once"); err != nil {
		m.note = err.Error()
	} else {
		m.note = "approved"
	}
	m.armed = false
}

func (m *Model) currentRequest() (store.Request, bool) {
	switch m.screen {
	case scrAttn:
		if m.attnIdx >= 0 && m.attnIdx < len(m.pending) {
			return m.pending[m.attnIdx], true
		}
	case scrPlan:
		if row, ok := m.selectedRow(); ok && row.kind == "attention" {
			return row.request, true
		}
	case scrAgent:
		if m.detail.ID == "" {
			return store.Request{}, false
		}
		for _, r := range m.pending {
			if r.AgentID == m.detail.ID {
				return r, true
			}
		}
	}
	return store.Request{}, false
}

func (m *Model) submit() tea.Cmd {
	name := strings.TrimSpace(m.input.Value())
	if name == "" {
		m.note = "name is empty"
		return nil
	}
	root := m.openRoot
	if root == "" {
		root = m.selectedProject()
	}
	if root == "" {
		m.note = "no project selected"
		return nil
	}

	// Fork mode: create a new effort from the current one.
	if m.forkParent != "" {
		parent := m.forkParent
		m.forkParent = ""
		newID, err := agent.ForkEffort(root, parent, name)
		if err != nil {
			m.note = err.Error()
			return nil
		}
		m.input.SetValue("")
		m.input.Blur()
		m.screen = scrRepo
		m.openRoot = root
		m.effort = ""
		m.note = "created " + newID
		return m.loadCmd()
	}

	goal := name
	if m.global.Model.BaseURL == "" || m.global.Model.Name == "" {
		m.note = "set model.base_url and model in " + m.configDir + "/config.yaml"
		return nil
	}
	resolved := m.resolvedModel("agent")
	if resolved.BaseURL == "" || resolved.Name == "" {
		m.note = "model is not configured for coding agents"
		return nil
	}
	pcfg, err := project.LoadProject(root)
	if err != nil {
		m.note = err.Error()
		return nil
	}
	id, err := agent.NewID()
	if err != nil {
		m.note = err.Error()
		return nil
	}
	var tf task.File
	if m.effort != "" {
		tf, err = task.CreateIn(effort.TasksDir(root, m.effort), m.effort, goal, pcfg.DefaultTraits, id, resolved.Name, resolved.BaseURL)
	} else {
		tf, err = task.Create(root, goal, pcfg.DefaultTraits, id, resolved.Name, resolved.BaseURL)
	}
	if err != nil {
		m.note = err.Error()
		return nil
	}
	note, ok := m.launch(root, tf)
	if !ok {
		m.note = note
		return nil
	}
	m.input.SetValue("")
	m.input.Blur()
	m.input.Placeholder = "message the orchestrator"
	if m.openRoot != "" {
		m.screen = scrPlan
	} else {
		m.screen = scrDash
	}
	m.note = note
	return m.loadCmd()
}

func (m *Model) quit() tea.Cmd {
	pids := make([]int, 0, len(m.procs))
	for _, p := range m.procs {
		if p != nil {
			pids = append(pids, p.Pid)
		}
	}
	session := m.session
	db := m.db
	return func() tea.Msg {
		stopAgents(db, session, pids)
		return tea.Quit()
	}
}

func (m *Model) selectedProject() string {
	if m.dashSel < 1 || m.dashSel > len(m.projects) {
		return ""
	}
	return m.projects[m.dashSel-1]
}

func (m *Model) selectedRow() (planRow, bool) {
	if m.rowIdx < 0 || m.rowIdx >= len(m.rows) {
		return planRow{}, false
	}
	return m.rows[m.rowIdx], true
}

func (m *Model) pendingHas(id int64) bool {
	for _, r := range m.pending {
		if r.ID == id {
			return true
		}
	}
	return false
}

func (m *Model) loadCmd() tea.Cmd {
	openRoot := m.openRoot
	agentID := m.detail.ID
	effortID := m.effort
	dir, cwd, session, db := m.configDir, m.cwd, m.session, m.db
	return func() tea.Msg {
		return loadSnap(dir, cwd, session, db, openRoot, effortID, agentID)
	}
}

func loadSnap(configDir, cwd, session string, db *store.Store, projectPath, effortID, agentID string) snap {
	var s snap
	paths, err := db.Reap(alive)
	if err != nil {
		s.err = err
		return s
	}
	for _, p := range paths {
		failTask(p)
	}
	s.projects, err = project.VisibleProjects(configDir, cwd)
	if err != nil {
		s.err = err
		return s
	}
	if projectPath != "" {
		list, err := db.ListAgents(projectPath, 50)
		if err != nil {
			s.err = err
			return s
		}
		s.efforts, err = effort.List(projectPath)
		if err != nil {
			s.err = err
			return s
		}
		for _, a := range list {
			if effortID != "" && !strings.Contains(a.TaskPath, "/efforts/"+effortID+"/tasks/") {
				continue
			}
			row := agentRow{Agent: a, Title: a.TaskID}
			if tf, err := task.Load(a.TaskPath); err == nil {
				row.Title = tf.Title
				if a.ID == agentID {
					copied := tf
					s.taskFile = &copied
				}
			}
			s.agents = append(s.agents, row)
		}
		if agentID != "" {
			s.logs, err = db.Logs(agentID, 200)
			if err != nil {
				s.err = err
				return s
			}
		}
		var doc plan.Doc
		if effortID != "" {
			doc, err = plan.LoadPath(effort.PlanPath(projectPath, effortID))
		} else {
			doc, err = plan.Load(projectPath)
		}
		if err != nil {
			s.err = err
			return s
		}
		s.goals = doc.Goals
		s.planBody = doc.Body
		s.parallel = 1
		if pcfg, err := project.LoadProject(projectPath); err == nil && pcfg.Agent.Parallel > 0 {
			s.parallel = pcfg.Agent.Parallel
		}
		if !doc.Structured {
			s.goalNote = "goals are not in a list yet"
			if strings.TrimSpace(doc.Body) != "" {
				s.goals = []string{strings.TrimSpace(doc.Body)}
			}
		}
		orchID := ""
		if o, ok, err := db.RunningFor(session, projectPath, effortID); err != nil {
			s.err = err
			return s
		} else if ok {
			s.orchRunning = true
			s.orchID = o.ID
			s.orchActivity = o.Activity
			s.orchPhase = o.Phase
			orchID = o.ID
		}
		if effortID != "" {
			s.chats, s.draft, err = db.ChatViewEffort(projectPath, effortID, orchID, 200)
		} else {
			s.chats, s.draft, err = db.ChatView(projectPath, orchID, 200)
		}
		if err != nil {
			s.err = err
			return s
		}
		scope := projectPath
		if effortID != "" {
			scope = effort.Dir(projectPath, effortID)
		}
		s.proposals, err = db.PendingProposals(scope)
		if err != nil {
			s.err = err
			return s
		}
		if q, ok, err := db.PendingQuestion(projectPath); err != nil {
			s.err = err
			return s
		} else if ok {
			s.question = q
		}
	}
	counts, err := db.StatusCounts()
	if err != nil {
		s.err = err
		return s
	}
	s.workingBy = map[string]int{}
	for project, byStatus := range counts {
		for status, n := range byStatus {
			s.agentTotal += n
			if activeStatus(status) {
				s.workingTotal += n
				s.workingBy[project] += n
			}
			if status == task.StatusDone {
				s.doneTotal += n
			}
		}
	}
	s.pending, err = db.Pending()
	if err != nil {
		s.err = err
		return s
	}
	all, err := db.PendingProposals("")
	if err != nil {
		s.err = err
		return s
	}
	s.proposalCount = len(all)
	s.spawns, err = db.PendingSpawns("")
	if err != nil {
		s.err = err
		return s
	}
	if effortID != "" {
		s.suggestions, err = db.PendingSuggestions(effort.Dir(projectPath, effortID))
		if err != nil {
			s.err = err
			return s
		}
	}
	return s
}

func (m *Model) rebuildRows() {
	var rows []planRow
	for _, a := range m.agents {
		if a.ProjectPath != "" && m.openRoot != "" && a.ProjectPath != m.openRoot {
			continue
		}
		section := "done"
		if activeStatus(a.Status) {
			section = "active"
		}
		rows = append(rows, planRow{
			section: section, kind: "agent",
			label: fmtAgent(a), agent: a,
		})
	}
	for _, r := range m.pending {
		if m.openRoot != "" && r.ProjectPath != m.openRoot {
			continue
		}
		mark := " "
		if r.Destructive {
			mark = "!"
		}
		rows = append(rows, planRow{
			section: "attention", kind: "attention",
			label: mark + " " + r.AgentID + "  " + firstLine(r.Display), request: r,
		})
	}
	if m.openRoot != "" {
		label := "current"
		proposal := store.Proposal{}
		if len(m.proposals) > 0 {
			label = "proposed"
			proposal = m.proposals[0]
			rows = append(rows, planRow{section: "plan", kind: "build_action", label: "▶ Start build", proposal: proposal})
		}
		rows = append(rows, planRow{section: "plan", kind: "plan", label: label, proposal: proposal})
	}
	m.rows = rows
	m.markGoals()
	if m.screen != scrPlan {
		if m.screen == scrRepo {
			m.rowIdx = clamp(m.rowIdx, len(m.efforts))
		}
		return
	}
	if m.statusSection == "" {
		m.statusSection = "goals"
	}
	if m.statusSection == "goals" {
		m.rowIdx = -1
		return
	}
	if m.rowIdx >= 0 && m.rowIdx < len(m.rows) && m.rows[m.rowIdx].section == m.statusSection {
		return
	}
	m.selectSection(m.statusSection)
}

func (m *Model) markGoals() {
	m.goalMarks = make([]string, len(m.goals))
	var tasks []task.File
	for _, a := range m.agents {
		if m.openRoot != "" && a.ProjectPath != "" && a.ProjectPath != m.openRoot {
			continue
		}
		if a.TaskPath == "" {
			continue
		}
		tf, err := task.Load(a.TaskPath)
		if err != nil {
			continue
		}
		tasks = append(tasks, tf)
	}
	for i, goal := range m.goals {
		m.goalMarks[i] = goalMark(goal, tasks)
	}
}

var statusOrder = []string{"goals", "active", "done", "attention", "plan"}

func (m *Model) jumpSection(dir int) {
	if m.workMax {
		if dir < 0 {
			m.workMax = false
			m.selectSection("attention")
		}
		return
	}
	cur := m.statusSection
	if cur == "" {
		cur = "goals"
	}
	i := 0
	for n, name := range statusOrder {
		if name == cur {
			i = n
		}
	}
	next := i + dir
	if next < 0 {
		next = 0
	}
	if next >= len(statusOrder) {
		if cur == "plan" && dir > 0 {
			m.chatMax = false
			m.workMax = true
		}
		return
	}
	m.selectSection(statusOrder[next])
}

func (m *Model) selectSection(name string) {
	m.statusSection = name
	if name == "goals" {
		m.rowIdx = -1
		return
	}
	for i, row := range m.rows {
		if row.section == name {
			m.rowIdx = i
			return
		}
	}
	m.rowIdx = -1
}

func (m *Model) builtActions() int {
	if m.isEffortBuilt() {
		return 3
	}
	return 0
}

// isEffortBuilt reports whether the effort is durably complete by inspecting
// the plan and task files. It does not depend on the current orchestrator phase.
func (m *Model) isEffortBuilt() bool {
	if m.openRoot == "" || m.effort == "" {
		return false
	}
	if m.orchPhase == store.PhaseBuilt {
		return true
	}
	doc, err := plan.LoadPath(effort.PlanPath(m.openRoot, m.effort))
	if err != nil {
		return false
	}
	if !doc.Structured || len(doc.Goals) == 0 {
		return false
	}
	tasks, err := task.LoadAll(effort.TasksDir(m.openRoot, m.effort))
	if err != nil {
		return false
	}
	// Every goal must be done and no active task may remain.
	allDone := true
	for _, goal := range doc.Goals {
		done := false
		for _, tf := range tasks {
			if tf.Goal == goal || strings.HasPrefix(tf.Goal, goal+"\n\n") {
				if tf.Status == task.StatusDone {
					done = true
				} else if taskActiveStatus(tf.Status) {
					return false
				}
			}
		}
		if !done {
			allDone = false
		}
	}
	return allDone
}

func (m *Model) moveInSection(d int) {
	if m.statusSection == "goals" {
		maxIdx := len(m.goals) + m.builtActions() - 1
		if maxIdx < 0 {
			return
		}
		m.goalIdx += d
		if m.goalIdx < 0 {
			m.goalIdx = 0
		}
		if m.goalIdx > maxIdx {
			m.goalIdx = maxIdx
		}
		return
	}
	if m.statusSection == "" {
		return
	}
	var idxs []int
	for i, row := range m.rows {
		if row.section == m.statusSection {
			idxs = append(idxs, i)
		}
	}
	if len(idxs) == 0 {
		return
	}
	pos := 0
	found := false
	for i, idx := range idxs {
		if idx == m.rowIdx {
			pos = i
			found = true
			break
		}
	}
	if !found {
		m.rowIdx = idxs[0]
		return
	}
	pos += d
	if pos < 0 {
		pos = 0
	}
	if pos >= len(idxs) {
		pos = len(idxs) - 1
	}
	m.rowIdx = idxs[pos]
}

func goalMark(goal string, tasks []task.File) string {
	prefix := goal + "\n\nPrevious attempt failed:\n"
	done := false
	active := false
	for _, tf := range tasks {
		if tf.Goal != goal && !strings.HasPrefix(tf.Goal, prefix) {
			continue
		}
		switch tf.Status {
		case task.StatusDone:
			done = true
		case task.StatusPending, task.StatusInProgress, task.StatusBlocked:
			active = true
		}
	}
	if done {
		return "done"
	}
	if active {
		return "active"
	}
	return ""
}

func fmtAgent(a agentRow) string {
	return a.ID + "  " + a.TaskID + "  " + a.Status + "  " + a.Title
}

func (m *Model) openOutcome() tea.Cmd {
	compPath := filepath.Join(effort.Dir(m.openRoot, m.effort), "completion.md")
	if b, err := os.ReadFile(compPath); err == nil {
		m.outcomeContent = string(b)
	} else {
		// Build a live summary from the current task files.
		planPath := effort.PlanPath(m.openRoot, m.effort)
		tasksDir := effort.TasksDir(m.openRoot, m.effort)
		doc, _ := plan.LoadPath(planPath)
		tasks, _ := task.LoadAll(tasksDir)
		report := m.deterministicReport(doc, tasks)
		if report != "" {
			m.outcomeContent = report
		} else {
			m.outcomeContent = "(no completion report yet)"
		}
	}
	m.screen = scrOutcome
	return nil
}

// deterministicReport builds a plain goal-checklist report from plan and task data.
func (m *Model) deterministicReport(doc plan.Doc, tasks []task.File) string {
	var b strings.Builder
	b.WriteString("## Goals\n\n")
	for _, g := range doc.Goals {
		mark := " "
		for _, tf := range tasks {
			if (tf.Goal == g || strings.HasPrefix(tf.Goal, g+"\n\n")) && tf.Status == task.StatusDone {
				mark = "x"
				break
			}
		}
		b.WriteString(fmt.Sprintf("- [%s] %s\n", mark, g))
	}
	b.WriteString("\n## Evidence\n\n")
	for _, tf := range tasks {
		b.WriteString(fmt.Sprintf("- **%s** (%s): %s\n", tf.ID, tf.Status, tf.Summary))
	}
	return b.String()
}

func (m *Model) handlePaste(text string) {
	if m.palette.active && m.palette.insert {
		m.palette.query += text
		m.palette.sel = 0
		return
	}
	if m.screen == scrSettings && m.sett.insert {
		m.sett.dirty = true
		switch m.sett.focus {
		case settFieldURL:
			m.sett.draft.BaseURL += text
		case settFieldModel:
			m.sett.draft.Name += text
		case settFieldKey:
			m.sett.draft.APIKey += text
		}
		return
	}
	if m.composing() {
		old := m.input.Value()
		m.input.SetValue(old + text)
		return
	}
}

func (m *Model) back() tea.Cmd {
	if m.screen == scrSuggest {
		m.screen = scrPlan
		return nil
	}
	if m.screen == scrOutcome {
		m.screen = scrPlan
		return nil
	}
	if m.screen == scrExpand {
		m.screen = scrPlan
		return nil
	}
	if m.chatMax || m.workMax {
		m.chatMax = false
		m.workMax = false
		return nil
	}
	if m.screen == scrAgent && m.openRoot != "" {
		m.screen = scrPlan
		return nil
	}
	if m.screen == scrPlan && m.effort != "" {
		m.focus = focusWork
		m.chatInsert = false
		m.namingEffort = false
		m.input.Blur()
		m.screen = scrRepo
		m.rowIdx = 0
		for i, e := range m.efforts {
			if e.ID == m.effort {
				m.rowIdx = i
				break
			}
		}
		return nil
	}
	if m.screen == scrDash {
		return m.quit()
	}
	m.focus = focusWork
	m.screen = scrDash
	return nil
}

func (m *Model) openRepo() tea.Cmd {
	root := m.selectedProject()
	if root == "" {
		m.note = "no project selected"
		return nil
	}
	m.openRoot = root
	m.effort = ""
	m.namingEffort = false
	m.screen = scrRepo
	m.rowIdx = 0
	return m.loadCmd()
}

func (m *Model) startNaming() tea.Cmd {
	m.namingEffort = true
	m.note = ""
	m.input.Placeholder = "effort name"
	m.input.SetValue(effort.SuggestName(m.openRoot, m.efforts))
	return m.input.Focus()
}

func (m *Model) openEffort(id string) tea.Cmd {
	m.effort = id
	m.screen = scrPlan
	m.statusSection = "goals"
	m.rowIdx = -1
	m.focus = focusWork
	return tea.Batch(m.loadCmd(), m.ensureOrchestrator(m.openRoot, id))
}

func orchKey(root, effortID string) string {
	if effortID == "" {
		return root
	}
	return root + "\n" + effortID
}

func (m *Model) ensureOrchestrator(root, effortID string) tea.Cmd {
	key := orchKey(root, effortID)
	if id := m.orchID[key]; id != "" {
		if p := m.procs[id]; p != nil && alive(p.Pid) {
			return nil
		}
	}
	resolved := m.resolvedModel("orchestrator")
	if resolved.BaseURL == "" || resolved.Name == "" {
		return func() tea.Msg {
			return procMsg{note: "model is not configured for the orchestrator"}
		}
	}
	id, err := agent.NewOrchestratorID()
	if err != nil {
		m.note = err.Error()
		return nil
	}
	m.orchID[key] = id
	db, session, configDir := m.db, m.session, m.configDir
	return func() tea.Msg {
		if o, ok, err := db.RunningFor(session, root, effortID); err == nil && ok && alive(o.PID) {
			return procMsg{id: o.ID, root: root}
		}
		cmd, err := agent.StartOrchestrator(root, session, dbPath(configDir), configDir, id, effortID)
		if err != nil {
			return procMsg{root: root, failed: true, note: err.Error()}
		}
		go func() { _ = cmd.Wait() }()
		return procMsg{id: id, root: root, proc: cmd.Process}
	}
}

func (m *Model) submitInit() tea.Cmd {
	path, err := project.ResolveUserPath(m.input.Value(), m.cwd)
	if err != nil {
		m.note = err.Error()
		return nil
	}
	if err := project.Init(path, m.configDir); err != nil {
		m.note = err.Error()
		return nil
	}
	m.pin = path
	m.note = path
	m.input.SetValue("")
	m.input.Blur()
	m.screen = scrDash
	return m.loadCmd()
}

func (m *Model) submitChat() tea.Cmd {
	if m.mentionOpen && len(m.mentionFiles) > 0 {
		m.insertMention()
		return nil
	}
	m.mentionOpen = false
	text := strings.TrimSpace(m.input.Value())
	if text == "" {
		m.note = "message is empty"
		return nil
	}
	resolved := m.resolvedModel("orchestrator")
	if resolved.BaseURL == "" || resolved.Name == "" {
		m.note = "model is not configured for the orchestrator"
		return nil
	}
	text = redact.FromProcess().Scrub(text)
	id, err := m.db.AddChatEffort(m.openRoot, m.effort, m.session, "user", text)
	if err != nil {
		m.note = err.Error()
		return nil
	}
	m.chats = append(m.chats, store.Chat{
		ID: id, ProjectPath: m.openRoot, SessionID: m.session, Role: "user", Body: text,
	})
	m.pendingChatID = id
	m.chatStatus = "sending"
	m.chatFollow = true
	m.chatRendered = ""
	m.input.SetValue("")
	m.mentionOpen = false
	m.note = ""
	return m.loadCmd()
}

func (m *Model) submitEffort() tea.Cmd {
	info, err := effort.Create(m.openRoot, m.input.Value())
	if err != nil {
		m.note = err.Error()
		return nil
	}
	m.namingEffort = false
	m.input.SetValue("")
	m.input.Blur()
	m.input.Placeholder = "message the orchestrator"
	return m.openEffort(info.ID)
}

func (m *Model) acceptProposal(p store.Proposal) {
	inPlace, err := agent.AcceptProposal(m.db, m.openRoot, m.effort, m.orchLiveID, p)
	if err != nil {
		m.note = err.Error()
		return
	}
	if inPlace {
		if _, err := m.db.AddChatEffort(m.openRoot, m.effort, m.session, "orchestrator", agent.InPlaceLine); err != nil {
			m.note = err.Error()
			return
		}
	}
	if m.orchLiveID == "" {
		m.note = "plan updated; orchestrator is not running"
		return
	}
	m.orchPhase = store.PhaseBuilding
	m.note = "building"
}

func stopAgents(db *store.Store, session string, pids []int) {
	for _, pid := range pids {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
	}
	if len(pids) > 0 {
		time.Sleep(200 * time.Millisecond)
	}
	for _, pid := range pids {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	paths, err := db.MarkSessionStopped(session)
	if err == nil {
		for _, p := range paths {
			failTask(p)
		}
	}
	_ = db.DeleteSession(session)
}

func failTask(path string) {
	tf, err := task.Load(path)
	if err != nil {
		return
	}
	if tf.Status == task.StatusDone || tf.Status == task.StatusFailed {
		return
	}
	tf.Status = task.StatusFailed
	_ = tf.Write()
}

func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func dbPath(configDir string) string {
	return filepath.Join(configDir, "state.db")
}

func taskActiveStatus(status string) bool {
	return status == task.StatusPending || status == task.StatusInProgress || status == task.StatusBlocked
}

func clamp(i, n int) int {
	if n <= 0 || i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

func keyOf(k tea.KeyPressMsg) string {
	if k.Mod&tea.ModCtrl != 0 {
		if k.Code == 'c' || k.Text == "c" {
			return "ctrl+c"
		}
		if k.Code == 'p' || k.Text == "\x10" {
			return "ctrl+p"
		}
		if k.Mod&tea.ModShift != 0 && (k.Code == 'c' || k.Text == "C") {
			return "ctrl+shift+c"
		}
	}
	switch k.Code {
	case tea.KeyUp:
		return "up"
	case tea.KeyDown:
		return "down"
	case tea.KeyEnter:
		return "enter"
	case tea.KeyTab:
		return "tab"
	case tea.KeyEsc:
		return "esc"
	case tea.KeyPgUp:
		return "pgup"
	case tea.KeyPgDown:
		return "pgdown"
	}
	if k.Text != "" {
		return k.Text
	}
	return k.String()
}
