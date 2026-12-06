package tui

import (
	"os/exec"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type clipboardMsg struct {
	label string
	err   error
}

var writeClipboard = defaultClipboardWriter

func defaultClipboardWriter(text string) tea.Cmd {
	if runtime.GOOS == "darwin" {
		return func() tea.Msg {
			cmd := exec.Command("pbcopy")
			cmd.Stdin = strings.NewReader(text)
			if err := cmd.Run(); err != nil {
				return clipboardMsg{err: err}
			}
			return clipboardMsg{}
		}
	}
	return func() tea.Msg {
		_ = tea.SetClipboard(text)()
		return clipboardMsg{}
	}
}

func copyText(text string) tea.Cmd {
	return writeClipboard(text)
}
