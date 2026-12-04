// Package permissions decides whether an agent may run a command or touch a path.
package permissions

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed defaults.yaml
var defaultYAML []byte

// Effect is the engine's answer before a person is involved.
type Effect int

const (
	// Allow means the command or path is already granted.
	Allow Effect = iota
	// Ask means the user has to approve it.
	Ask
)

// Decision is the result of an evaluation.
type Decision struct {
	Effect      Effect
	Destructive bool
	RuleKey     string
	RuleID      string
	Display     string
}

// Input is one operation to evaluate.
type Input struct {
	Project string
	Traits  []string
	Grants  []string
	Op      string
	Argv    []string
	Path    string
}

type capability struct {
	ID         string   `yaml:"id"`
	ArgvPrefix []string `yaml:"argv_prefix"`
	ArgvExact  []string `yaml:"argv_exact"`
	DenyArgs   []string `yaml:"deny_args"`
	Ops        []string `yaml:"ops"`
	DenyPaths  []string `yaml:"deny_paths"`
	Confirm    string   `yaml:"confirm"`
}

type traitDef struct {
	Include      []string `yaml:"include"`
	Capabilities []string `yaml:"capabilities"`
}

type destrRule struct {
	ID         string   `yaml:"id"`
	ArgvPrefix []string `yaml:"argv_prefix"`
	ArgvExact  []string `yaml:"argv_exact"`
}

type document struct {
	Capabilities []capability        `yaml:"capabilities"`
	Traits       map[string]traitDef `yaml:"traits"`
	Destructive  []destrRule         `yaml:"destructive"`
}

// Engine is a loaded permissions file.
type Engine struct {
	caps   map[string]capability
	traits map[string]traitDef
	destr  []destrRule
}

// DefaultYAML is the permissions file written by ctrl84 init.
func DefaultYAML() []byte {
	out := make([]byte, len(defaultYAML))
	copy(out, defaultYAML)
	return out
}

// LoadFile reads a permissions.yaml file.
func LoadFile(path string) (*Engine, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Load(b)
}

// Load parses permissions YAML.
func Load(b []byte) (*Engine, error) {
	var doc document
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("permissions: %w", err)
	}
	e := &Engine{
		caps:   make(map[string]capability, len(doc.Capabilities)),
		traits: doc.Traits,
		destr:  doc.Destructive,
	}
	for _, c := range doc.Capabilities {
		if c.ID == "" {
			return nil, fmt.Errorf("permissions: capability is missing an id")
		}
		if _, ok := e.caps[c.ID]; ok {
			return nil, fmt.Errorf("permissions: duplicate capability %s", c.ID)
		}
		if len(c.Ops) > 0 && (len(c.ArgvPrefix) > 0 || len(c.ArgvExact) > 0) {
			return nil, fmt.Errorf("permissions: %s mixes file ops and argv", c.ID)
		}
		if len(c.Ops) == 0 && len(c.ArgvPrefix) == 0 && len(c.ArgvExact) == 0 {
			return nil, fmt.Errorf("permissions: %s has no match rule", c.ID)
		}
		if c.Confirm == "" {
			c.Confirm = "ask"
		}
		if c.Confirm != "never" && c.Confirm != "ask" {
			return nil, fmt.Errorf("permissions: %s has confirm %q", c.ID, c.Confirm)
		}
		e.caps[c.ID] = c
	}
	seenDestr := map[string]bool{}
	for _, d := range doc.Destructive {
		if d.ID == "" {
			return nil, fmt.Errorf("permissions: destructive rule is missing an id")
		}
		if seenDestr[d.ID] {
			return nil, fmt.Errorf("permissions: duplicate destructive rule %s", d.ID)
		}
		seenDestr[d.ID] = true
		if !builtinDestructive(d.ID) && len(d.ArgvPrefix) == 0 && len(d.ArgvExact) == 0 {
			return nil, fmt.Errorf("permissions: unknown destructive rule %s", d.ID)
		}
	}
	for name := range e.traits {
		if _, err := e.expand(name, map[string]bool{}); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// Evaluate applies default-deny, then destructive rules, session grants, and traits.
func (e *Engine) Evaluate(in Input) (Decision, error) {
	if in.Op == "" {
		in.Op = "command"
	}
	switch in.Op {
	case "command":
		return e.evalCommand(in)
	case "read", "list", "search", "write":
		return e.evalFile(in)
	default:
		return Decision{}, fmt.Errorf("unknown operation %q", in.Op)
	}
}

func (e *Engine) evalCommand(in Input) (Decision, error) {
	if len(in.Argv) == 0 {
		return Decision{}, fmt.Errorf("command argv is empty")
	}
	display := quoteArgv(in.Argv)
	if id, ok := e.matchDestructive(in.Project, in.Argv); ok {
		return Decision{Effect: Ask, Destructive: true, RuleID: id, Display: display}, nil
	}
	key := argvRuleKey(in.Argv)
	if granted(in.Grants, key) {
		return Decision{Effect: Allow, RuleKey: key, Display: display}, nil
	}
	caps, err := e.capsFor(in.Traits)
	if err != nil {
		return Decision{}, err
	}
	for _, c := range caps {
		if !commandMatch(c, in.Argv) {
			continue
		}
		ck := "cap:" + c.ID
		if c.Confirm == "never" || granted(in.Grants, ck) {
			return Decision{Effect: Allow, RuleKey: ck, RuleID: c.ID, Display: display}, nil
		}
		return Decision{Effect: Ask, RuleKey: ck, RuleID: c.ID, Display: display}, nil
	}
	return Decision{Effect: Ask, RuleKey: key, Display: display}, nil
}

func (e *Engine) evalFile(in Input) (Decision, error) {
	abs, rel, inside, err := resolveInProject(in.Project, in.Path)
	if err != nil {
		return Decision{}, err
	}
	display := in.Op + " " + abs
	key := in.Op + ":" + abs
	if granted(in.Grants, key) {
		return Decision{Effect: Allow, RuleKey: key, Display: display}, nil
	}
	caps, err := e.capsFor(in.Traits)
	if err != nil {
		return Decision{}, err
	}
	relSlash := filepath.ToSlash(rel)
	for _, c := range caps {
		if !fileMatch(c, in.Op, inside, relSlash) {
			continue
		}
		ck := "cap:" + c.ID
		if c.Confirm == "never" || granted(in.Grants, ck) {
			return Decision{Effect: Allow, RuleKey: ck, RuleID: c.ID, Display: display}, nil
		}
		return Decision{Effect: Ask, RuleKey: ck, RuleID: c.ID, Display: display}, nil
	}
	return Decision{Effect: Ask, RuleKey: key, Display: display}, nil
}

func (e *Engine) capsFor(names []string) ([]capability, error) {
	var out []capability
	seenCap := map[string]bool{}
	seenTrait := map[string]bool{}
	var walk func(string) error
	walk = func(name string) error {
		if seenTrait[name] {
			return nil
		}
		seenTrait[name] = true
		ids, err := e.expand(name, map[string]bool{})
		if err != nil {
			return err
		}
		for _, id := range ids {
			if seenCap[id] {
				continue
			}
			seenCap[id] = true
			out = append(out, e.caps[id])
		}
		return nil
	}
	for _, name := range names {
		if err := walk(name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (e *Engine) expand(name string, stack map[string]bool) ([]string, error) {
	def, ok := e.traits[name]
	if !ok {
		return nil, fmt.Errorf("permissions: unknown trait %s", name)
	}
	if stack[name] {
		return nil, fmt.Errorf("permissions: trait cycle at %s", name)
	}
	stack[name] = true
	var ids []string
	for _, inc := range def.Include {
		more, err := e.expand(inc, stack)
		if err != nil {
			return nil, err
		}
		ids = append(ids, more...)
	}
	for _, id := range def.Capabilities {
		if _, ok := e.caps[id]; !ok {
			return nil, fmt.Errorf("permissions: trait %s references unknown capability %s", name, id)
		}
		ids = append(ids, id)
	}
	delete(stack, name)
	return ids, nil
}

func commandMatch(c capability, argv []string) bool {
	if len(c.Ops) > 0 {
		return false
	}
	for _, deny := range c.DenyArgs {
		for _, arg := range argv {
			if arg == deny {
				return false
			}
		}
	}
	if len(c.ArgvExact) > 0 {
		return equalArgv(argv, c.ArgvExact)
	}
	return hasPrefix(argv, c.ArgvPrefix)
}

func fileMatch(c capability, op string, inside bool, relSlash string) bool {
	if !inside || len(c.Ops) == 0 {
		return false
	}
	found := false
	for _, want := range c.Ops {
		if want == op {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	for _, deny := range c.DenyPaths {
		if filepath.ToSlash(filepath.Clean(deny)) == relSlash {
			return false
		}
	}
	return true
}

func (e *Engine) matchDestructive(project string, argv []string) (string, bool) {
	var repo *repoState
	load := func() repoState {
		if repo == nil {
			st := inspectRepo(project)
			repo = &st
		}
		return *repo
	}
	for _, rule := range e.destr {
		switch rule.ID {
		case "git_push_force":
			if pushForce(argv) {
				return rule.ID, true
			}
		case "git_push_protected":
			if pushProtected(argv, load()) {
				return rule.ID, true
			}
		case "git_push_current_protected":
			if pushCurrentProtected(argv, load()) {
				return rule.ID, true
			}
		case "git_reset_hard_upstream":
			if resetHardUpstream(argv, load()) {
				return rule.ID, true
			}
		case "git_clean":
			if gitClean(argv) {
				return rule.ID, true
			}
		case "rm_recursive_outside":
			if rmOutside(project, argv) {
				return rule.ID, true
			}
		case "sudo":
			if argvHasBase(argv, "sudo") {
				return rule.ID, true
			}
		case "chmod_777":
			if chmod777(argv) {
				return rule.ID, true
			}
		case "chown":
			if argvHasBase(argv, "chown") {
				return rule.ID, true
			}
		case "publish":
			if isPublish(argv) {
				return rule.ID, true
			}
		case "container_remove":
			if containerRemove(argv) {
				return rule.ID, true
			}
		default:
			if len(rule.ArgvExact) > 0 && equalArgv(argv, rule.ArgvExact) {
				return rule.ID, true
			}
			if len(rule.ArgvPrefix) > 0 && hasPrefix(argv, rule.ArgvPrefix) {
				return rule.ID, true
			}
		}
	}
	return "", false
}

// ListCapabilityIDs returns all known capability IDs.
func (e *Engine) ListCapabilityIDs() []string {
	var out []string
	for id := range e.caps {
		out = append(out, id)
	}
	return out
}

// SetConfirm changes the confirm level for an existing capability.
func (e *Engine) SetConfirm(capID, confirm string) error {
	c, ok := e.caps[capID]
	if !ok {
		return fmt.Errorf("capability %q not found", capID)
	}
	c.Confirm = confirm
	e.caps[capID] = c
	return nil
}

// AddCapability adds a new exact-argv capability and includes it in the given traits.
func (e *Engine) AddCapability(id string, argv []string, traits string) error {
	if _, ok := e.caps[id]; ok {
		return fmt.Errorf("capability %q already exists", id)
	}
	e.caps[id] = capability{
		ID:        id,
		ArgvExact: argv,
		Confirm:   "never",
	}
	for _, name := range strings.Split(traits, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		t, ok := e.traits[name]
		if !ok {
			continue
		}
		t.Capabilities = append(t.Capabilities, id)
		e.traits[name] = t
	}
	return nil
}

// WriteFile serializes the engine back to YAML and writes it atomically.
func (e *Engine) WriteFile(path string) error {
	doc := document{
		Traits: e.traits,
	}
	for _, c := range e.caps {
		doc.Capabilities = append(doc.Capabilities, c)
	}
	// Destructive rules from the defaults; we don't modify them.
	var b []byte
	var err error
	if b, err = yaml.Marshal(doc); err != nil {
		return err
	}
	if !strings.HasSuffix(string(b), "\n") {
		b = append(b, '\n')
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".perms-*")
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
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func builtinDestructive(id string) bool {
	switch id {
	case "git_push_force", "git_push_protected", "git_push_current_protected",
		"git_reset_hard_upstream", "git_clean", "rm_recursive_outside",
		"sudo", "chmod_777", "chown", "publish", "container_remove":
		return true
	default:
		return false
	}
}

func granted(grants []string, key string) bool {
	for _, g := range grants {
		if g == key {
			return true
		}
	}
	return false
}

func hasPrefix(argv, prefix []string) bool {
	if len(prefix) == 0 || len(argv) < len(prefix) {
		return false
	}
	for i := range prefix {
		if argv[i] != prefix[i] {
			return false
		}
	}
	return true
}

func equalArgv(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func argvRuleKey(argv []string) string {
	b, _ := json.Marshal(argv)
	return "argv:" + string(b)
}

func quoteArgv(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = strconv.Quote(a)
	}
	return strings.Join(parts, " ")
}

// Resolve cleans path against the project root and reports whether it stays inside.
func Resolve(project, p string) (abs, rel string, inside bool, err error) {
	return resolveInProject(project, p)
}

func resolveInProject(project, p string) (abs, rel string, inside bool, err error) {
	if project == "" {
		return "", "", false, fmt.Errorf("project root is empty")
	}
	root, err := filepath.Abs(project)
	if err != nil {
		return "", "", false, err
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	p = filepath.Clean(p)
	existing := p
	var suffix []string
	for {
		_, statErr := os.Lstat(existing)
		if statErr == nil {
			break
		}
		if !os.IsNotExist(statErr) {
			return "", "", false, statErr
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		suffix = append([]string{filepath.Base(existing)}, suffix...)
		existing = parent
	}
	resolved := existing
	if real, err := filepath.EvalSymlinks(existing); err == nil {
		resolved = real
	}
	abs = filepath.Clean(filepath.Join(append([]string{resolved}, suffix...)...))
	rel, err = filepath.Rel(root, abs)
	if err != nil {
		return abs, "", false, err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return abs, rel, false, nil
	}
	return abs, rel, true, nil
}
