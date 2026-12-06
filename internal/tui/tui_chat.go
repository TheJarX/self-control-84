package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/thejarx/self-control-84/internal/agent"
	"github.com/thejarx/self-control-84/internal/project"
	"github.com/thejarx/self-control-84/internal/store"
	"github.com/thejarx/self-control-84/internal/task"
)

func (m *Model) chatKey(msg tea.KeyPressMsg) tea.Cmd {
	k := keyOf(msg)
	if m.chatInsert {
		return m.insertKey(msg, k)
	}
	return m.viewKey(k)
}

func (m *Model) insertKey(msg tea.KeyPressMsg, k string) tea.Cmd {
	if m.mentionOpen {
		switch k {
		case "up":
			if len(m.mentionFiles) > 0 {
				m.mentionIdx = clamp(m.mentionIdx-1, len(m.mentionFiles))
			}
			return nil
		case "down":
			if len(m.mentionFiles) > 0 {
				m.mentionIdx = clamp(m.mentionIdx+1, len(m.mentionFiles))
			}
			return nil
		case "enter", "tab":
			if len(m.mentionFiles) > 0 {
				m.insertMention()
				return nil
			}
			if k == "tab" {
				m.mentionOpen = false
				return m.toggleFocus()
			}
		case "esc":
			m.mentionOpen = false
			return nil
		}
	}
	switch k {
	case "enter":
		return m.submitChat()
	case "esc":
		m.chatInsert = false
		m.input.Blur()
		return nil
	case "tab":
		return m.toggleFocus()
	case "pgup":
		m.pageChat(false)
		return nil
	case "pgdown":
		m.pageChat(true)
		return nil
	case "up":
		m.scrollChat(-1)
		return nil
	case "down":
		m.scrollChat(1)
		return nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refreshMentions()
	return cmd
}

func (m *Model) viewKey(k string) tea.Cmd {
	if m.question.ID != 0 && m.question.Status == "pending" {
		switch k {
		case "j", "down":
			m.questionIdx = clamp(m.questionIdx+1, len(m.question.Options))
			return nil
		case "k", "up":
			m.questionIdx = clamp(m.questionIdx-1, len(m.question.Options))
			return nil
		case "enter":
			if m.questionIdx >= 0 && m.questionIdx < len(m.question.Options) {
				return m.answerQuestion(m.question.Options[m.questionIdx])
			}
			return nil
		case "d":
			return m.denyQuestion()
		}
		if len(k) == 1 && k[0] >= '1' && k[0] <= '6' {
			n := int(k[0] - '1')
			if n < len(m.question.Options) {
				return m.answerQuestion(m.question.Options[n])
			}
		}
	}
	switch k {
	case "j", "down":
		m.scrollChat(1)
	case "k", "up":
		m.scrollChat(-1)
	case "pgup":
		m.pageChat(false)
	case "pgdown":
		m.pageChat(true)
	case "z":
		m.toggleFocusedMax()
	case "a", "i":
		m.chatInsert = true
		return m.input.Focus()
	case "enter":
		if m.question.ID == 0 || m.question.Status != "pending" {
			if len(m.proposals) > 0 {
				m.acceptProposal(m.proposals[0])
				return m.loadCmd()
			}
		}
		return nil
	case "Y", "ctrl+shift+c":
		return m.copyLatestReply()
	case "esc":
		if m.chatMax || m.workMax {
			m.chatMax = false
			m.workMax = false
			return nil
		}
		m.focus = focusWork
		return nil
	case "d":
		if len(m.proposals) > 0 {
			if err := m.db.ResolveProposal(m.proposals[0].ID, "denied"); err != nil {
				m.note = err.Error()
			} else {
				m.note = "plan kept"
			}
			return m.loadCmd()
		}
		m.denyQuestion()
	case "tab":
		return m.toggleFocus()
	case "q":
		return m.back()
	}
	return nil
}

func (m *Model) answerQuestion(opt string) tea.Cmd {
	if m.db == nil || m.question.ID == 0 {
		return nil
	}
	if err := m.db.ResolveQuestion(m.question.ID, "answered", opt); err != nil {
		m.note = err.Error()
		return nil
	}
	m.question = store.Question{}
	m.note = opt
	return m.loadCmd()
}

func (m *Model) denyQuestion() tea.Cmd {
	if m.db == nil || m.question.ID == 0 {
		return nil
	}
	if err := m.db.ResolveQuestion(m.question.ID, "denied", ""); err != nil {
		m.note = err.Error()
		return nil
	}
	m.question = store.Question{}
	m.note = "question dismissed"
	return m.loadCmd()
}

func (m *Model) scrollPlan(lines int) {
	if lines > 0 {
		m.planVP.ScrollDown(lines)
	} else if lines < 0 {
		m.planVP.ScrollUp(-lines)
	}
}

func (m *Model) scrollChat(lines int) {
	if lines > 0 {
		m.chatVP.ScrollDown(lines)
	} else if lines < 0 {
		m.chatVP.ScrollUp(-lines)
	}
	m.chatFollow = m.chatVP.AtBottom()
}

func (m *Model) pageChat(down bool) {
	if down {
		m.chatVP.PageDown()
	} else {
		m.chatVP.PageUp()
	}
	m.chatFollow = m.chatVP.AtBottom()
}

func (m *Model) refreshMentions() {
	q, ok := mentionQuery(m.input.Value())
	if !ok || m.openRoot == "" {
		m.mentionOpen = false
		m.mentionFiles = nil
		return
	}
	m.mentionFiles = projectFiles(m.openRoot, q)
	m.mentionOpen = true
	if len(m.mentionFiles) == 0 {
		m.mentionIdx = 0
		return
	}
	m.mentionIdx = clamp(m.mentionIdx, len(m.mentionFiles))
}

func (m *Model) insertMention() {
	if m.mentionIdx < 0 || m.mentionIdx >= len(m.mentionFiles) {
		m.mentionOpen = false
		return
	}
	path := m.mentionFiles[m.mentionIdx]
	val := m.input.Value()
	i := strings.LastIndex(val, "@")
	if i < 0 {
		m.mentionOpen = false
		return
	}
	m.input.SetValue(val[:i] + "@" + path + " ")
	m.mentionOpen = false
	m.mentionFiles = nil
}

func (m *Model) applyChats(chats []store.Chat) {
	m.chats = chats
	if m.pendingChatID == 0 {
		return
	}
	for _, c := range chats {
		if c.ID == m.pendingChatID {
			m.pendingChatID = 0
			if m.chatStatus == "sending" {
				m.chatStatus = ""
			}
			return
		}
	}
}

func (m *Model) launch(root string, tf task.File) (string, bool) {
	pcfg, err := project.LoadProject(root)
	if err != nil {
		return err.Error(), false
	}
	tf.Status = task.StatusInProgress
	if err := tf.Write(); err != nil {
		return err.Error(), false
	}
	work := root
	if tf.Effort != "" {
		dest, inPlace, err := agent.PrepareEffortWorktree(root, tf.Effort)
		if err != nil {
			tf.Status = task.StatusFailed
			_ = tf.Write()
			return err.Error(), false
		}
		work = dest
		if inPlace {
			work = root
		}
	} else {
		var err error
		work, err = agent.PrepareWorkRoot(root, tf.ID, pcfg.Agent.Worktree)
		if err != nil {
			tf.Status = task.StatusFailed
			_ = tf.Write()
			return err.Error(), false
		}
	}
	cmd, err := agent.Start(agent.Options{
		TaskPath:  tf.Path,
		SessionID: m.session,
		DBPath:    dbPath(m.configDir),
		ConfigDir: m.configDir,
		WorkRoot:  work,
	})
	if err != nil {
		tf.Status = task.StatusFailed
		_ = tf.Write()
		return err.Error(), false
	}
	go func() { _ = cmd.Wait() }()
	if cmd.Process != nil {
		m.procs[tf.Agent] = cmd.Process
	}
	return "started " + tf.Agent, true
}

func latestOrchestratorReply(chats []store.Chat) (string, bool) {
	for i := len(chats) - 1; i >= 0; i-- {
		if chats[i].Role == "orchestrator" && chats[i].Body != "" {
			return chats[i].Body, true
		}
	}
	return "", false
}

func (m *Model) copyLatestReply() tea.Cmd {
	body, ok := latestOrchestratorReply(m.chats)
	if !ok {
		m.note = "nothing to copy"
		return nil
	}
	// OSC52 is fire-and-forget; terminals do not acknowledge a clipboard write.
	m.note = "copy sent to terminal"
	return tea.SetClipboard(body)
}

func (m *Model) kickSpawns() {
	if m.db == nil {
		return
	}
	for _, sp := range m.pendingSpawns {
		if m.startedSpawns[sp.ID] {
			continue
		}
		tf, err := task.Load(sp.TaskPath)
		if err != nil {
			_ = m.db.SetSpawnStatus(sp.ID, "failed")
			m.note = err.Error()
			continue
		}
		if tf.Status != task.StatusPending {
			status := "started"
			if tf.Status == task.StatusFailed {
				status = "failed"
			}
			_ = m.db.SetSpawnStatus(sp.ID, status)
			continue
		}
		ok, err := m.db.ClaimSpawn(sp.ID)
		if err != nil {
			m.note = err.Error()
			continue
		}
		if !ok {
			continue
		}
		note, ok := m.launch(sp.ProjectPath, tf)
		if !ok {
			_ = m.db.SetSpawnStatus(sp.ID, "failed")
			m.note = note
			continue
		}
		m.startedSpawns[sp.ID] = true
		m.note = note
	}
}
