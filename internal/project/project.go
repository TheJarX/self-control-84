// Package project creates and loads a ctrl84 project and the global config.
package project

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/thejarx/self-control-84/internal/paths"
	"github.com/thejarx/self-control-84/internal/permissions"
	"gopkg.in/yaml.v3"
)

// ModelConfig is the OpenAI-compatible endpoint.
type ModelConfig struct {
	BaseURL string `yaml:"base_url"`
	Name    string `yaml:"model"`
	APIKey  string `yaml:"api_key,omitempty"`
}

// RoleModelConfig holds per-role model overrides. An empty field means inherit the global default.
type RoleModelConfig struct {
	BaseURL string `yaml:"base_url,omitempty"`
	Name    string `yaml:"model,omitempty"`
}

// ProjectModelConfig holds per-project model overrides for the orchestrator and coding agents.
type ProjectModelConfig struct {
	Orchestrator *RoleModelConfig `yaml:"orchestrator,omitempty"`
	Agent        *RoleModelConfig `yaml:"agent,omitempty"`
}

// GlobalConfig is ~/.config/ctrl84/config.yaml.
type GlobalConfig struct {
	Model    ModelConfig `yaml:"model"`
	Projects []string    `yaml:"projects"`
}

// ProjectConfig is .ctrl84/config.yaml.
type ProjectConfig struct {
	DefaultTraits []string `yaml:"default_traits"`
	Agent         struct {
		MaxTurns int  `yaml:"max_turns"`
		Worktree bool `yaml:"worktree"`
		Parallel int  `yaml:"parallel"`
	} `yaml:"agent"`
	Models ProjectModelConfig `yaml:"models,omitempty"`
}

// EnsureConfigDir creates the global directory and a config file when missing.
// The returned config is the file on disk. It does not apply CTRL84_API_KEY.
func EnsureConfigDir(dir string) (GlobalConfig, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return GlobalConfig{}, err
	}
	path := filepath.Join(dir, "config.yaml")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		cfg := GlobalConfig{}
		if err := saveGlobal(path, cfg); err != nil {
			return GlobalConfig{}, err
		}
	}
	return readGlobal(dir)
}

// LoadGlobal reads the global config and applies CTRL84_API_KEY.
func LoadGlobal(dir string) (GlobalConfig, error) {
	cfg, err := readGlobal(dir)
	if err != nil {
		return GlobalConfig{}, err
	}
	if v := os.Getenv("CTRL84_API_KEY"); v != "" {
		cfg.Model.APIKey = v
	}
	return cfg, nil
}

// RawGlobal reads the global config without applying environment overrides.
func RawGlobal(dir string) (GlobalConfig, error) {
	return readGlobal(dir)
}

func readGlobal(dir string) (GlobalConfig, error) {
	b, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil {
		return GlobalConfig{}, err
	}
	var cfg GlobalConfig
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return GlobalConfig{}, err
	}
	return cfg, nil
}

// LoadProject reads .ctrl84/config.yaml and fills defaults.
func LoadProject(root string) (ProjectConfig, error) {
	b, err := os.ReadFile(filepath.Join(root, paths.ProjectMeta, "config.yaml"))
	if err != nil {
		return ProjectConfig{}, err
	}
	var cfg ProjectConfig
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return ProjectConfig{}, err
	}
	if len(cfg.DefaultTraits) == 0 {
		cfg.DefaultTraits = []string{"LocalDev"}
	}
	if cfg.Agent.MaxTurns <= 0 {
		cfg.Agent.MaxTurns = 40
	}
	if cfg.Agent.Parallel <= 0 {
		cfg.Agent.Parallel = 1
	}
	if cfg.Agent.Parallel > 8 {
		cfg.Agent.Parallel = 8
	}
	return cfg, nil
}

// Init creates .ctrl84 if needed and registers the project.
func Init(projectPath, configDir string) error {
	root, err := filepath.Abs(projectPath)
	if err != nil {
		return err
	}
	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", root)
	}
	meta := filepath.Join(root, paths.ProjectMeta)
	if err := os.MkdirAll(filepath.Join(meta, "tasks"), 0o755); err != nil {
		return err
	}
	files := map[string][]byte{
		filepath.Join(meta, "plan.md"):          []byte("# Plan\n\n## Goals\n\n## Notes\n"),
		filepath.Join(meta, "permissions.yaml"): permissions.DefaultYAML(),
		filepath.Join(meta, "config.yaml"):      []byte("default_traits:\n  - LocalDev\nagent:\n  max_turns: 40\n  parallel: 1\n"),
	}
	for path, body := range files {
		if _, err := os.Stat(path); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.WriteFile(path, body, 0o644); err != nil {
			return err
		}
	}
	cfg, err := EnsureConfigDir(configDir)
	if err != nil {
		return err
	}
	for _, p := range cfg.Projects {
		if p == root {
			return nil
		}
	}
	cfg.Projects = append(cfg.Projects, root)
	return saveGlobal(filepath.Join(configDir, "config.yaml"), cfg)
}

// ResolveModel resolves the effective model config for a role.
// Project overrides take precedence over the global default.
// An API key is only inherited when the effective base URL matches the global default.
func ResolveModel(global GlobalConfig, project ProjectConfig, role string) ModelConfig {
	m := global.Model
	var over *RoleModelConfig
	switch role {
	case "orchestrator":
		over = project.Models.Orchestrator
	case "agent":
		over = project.Models.Agent
	}
	if over == nil {
		return m
	}
	resolved := m
	if over.BaseURL != "" {
		resolved.BaseURL = over.BaseURL
	}
	if over.Name != "" {
		resolved.Name = over.Name
	}
	if resolved.BaseURL != global.Model.BaseURL {
		resolved.APIKey = ""
	}
	return resolved
}

// SaveGlobalModel atomically updates only the model fields in the global config,
// preserving the project registry and other fields.
func SaveGlobalModel(configDir string, model ModelConfig) error {
	path := filepath.Join(configDir, "config.yaml")
	cfg, err := readGlobal(configDir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if os.IsNotExist(err) {
		cfg = GlobalConfig{Projects: []string{}}
	}
	cfg.Model = model
	return saveGlobal(path, cfg)
}

// SaveProjectModels atomically updates only the models field in a project config,
// preserving traits, agent settings, and other fields.
func SaveProjectModels(root string, models ProjectModelConfig) error {
	path := filepath.Join(root, paths.ProjectMeta, "config.yaml")
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg ProjectConfig
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return err
	}
	cfg.Models = models
	out, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(string(out), "\n") {
		out = append(out, '\n')
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// FindRoot walks parents until it finds .ctrl84.
func FindRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		info, err := os.Stat(filepath.Join(dir, paths.ProjectMeta))
		if err == nil && info.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no %s directory found from %s", paths.ProjectMeta, start)
		}
		dir = parent
	}
}

// HasMeta reports whether path is a ctrl84 project root.
func HasMeta(path string) bool {
	info, err := os.Stat(filepath.Join(path, paths.ProjectMeta))
	return err == nil && info.IsDir()
}

// ResolveUserPath expands ~ and resolves a relative path from cwd.
func ResolveUserPath(input, cwd string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", fmt.Errorf("path is empty")
	}
	if input == "~" || strings.HasPrefix(input, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if input == "~" {
			input = home
		} else {
			input = filepath.Join(home, input[2:])
		}
	}
	if !filepath.IsAbs(input) {
		if cwd == "" {
			cwd = "."
		}
		input = filepath.Join(cwd, input)
	}
	return filepath.Abs(input)
}

// VisibleProjects returns registered projects whose .ctrl84 directory still exists.
// When launch sits inside one of those projects, that project is moved to the front.
// An unregistered directory is not added.
func VisibleProjects(configDir, launch string) ([]string, error) {
	cfg, err := LoadGlobal(configDir)
	if err != nil {
		if os.IsNotExist(err) {
			cfg = GlobalConfig{}
		} else {
			return nil, err
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range cfg.Projects {
		p = filepath.Clean(p)
		if p == "" || seen[p] || !HasMeta(p) {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	launchAbs, err := filepath.Abs(launch)
	if err != nil || launch == "" {
		return out, nil
	}
	best := ""
	for _, p := range out {
		if launchAbs == p || strings.HasPrefix(launchAbs, p+string(filepath.Separator)) {
			if len(p) > len(best) {
				best = p
			}
		}
	}
	if best == "" {
		return out, nil
	}
	rest := make([]string, 0, len(out)-1)
	for _, p := range out {
		if p != best {
			rest = append(rest, p)
		}
	}
	return append([]string{best}, rest...), nil
}

func saveGlobal(path string, cfg GlobalConfig) error {
	if cfg.Projects == nil {
		cfg.Projects = []string{}
	}
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(string(b), "\n") {
		b = append(b, '\n')
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
