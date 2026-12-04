// Package paths holds the on-disk names for ctrl84.
package paths

import (
	"os"
	"path/filepath"
)

const (
	// ProjectMeta is the directory inside a project.
	ProjectMeta = ".ctrl84"
	// ConfigDirName is the directory under the user's config home.
	ConfigDirName = "ctrl84"
)

// DefaultConfigDir is ~/.config/ctrl84.
func DefaultConfigDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", ConfigDirName), nil
}

// TasksDir is the task directory for a project root.
func TasksDir(projectRoot string) string {
	return filepath.Join(projectRoot, ProjectMeta, "tasks")
}
