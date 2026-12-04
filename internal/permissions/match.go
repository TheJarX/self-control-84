package permissions

import (
	"os/exec"
	"path/filepath"
	"strings"
)

type repoState struct {
	branch   string
	upstream bool
	remotes  map[string]bool
	err      error
}

func inspectRepo(dir string) repoState {
	st := repoState{remotes: map[string]bool{}}
	branch, err := gitOutput(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		st.err = err
		return st
	}
	st.branch = branch
	if up, err := gitOutput(dir, "rev-parse", "--abbrev-ref", "@{upstream}"); err == nil && up != "" {
		st.upstream = true
	}
	if remotes, err := gitOutput(dir, "remote"); err == nil {
		for _, name := range strings.Fields(remotes) {
			st.remotes[name] = true
		}
	}
	return st
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func baseName(arg string) string {
	return filepath.Base(arg)
}

func argvHasBase(argv []string, name string) bool {
	for _, a := range argv {
		if a == name || baseName(a) == name {
			return true
		}
	}
	return false
}

func isGitSub(argv []string, sub string) bool {
	return len(argv) >= 2 && baseName(argv[0]) == "git" && argv[1] == sub
}

func pushForce(argv []string) bool {
	if !isGitSub(argv, "push") {
		return false
	}
	flags, _ := splitPush(argv)
	for _, f := range flags {
		if f == "--force" || f == "--force-with-lease" || f == "-f" {
			return true
		}
		if strings.HasPrefix(f, "--force-with-lease=") || strings.HasPrefix(f, "--force=") {
			return true
		}
		if strings.HasPrefix(f, "-") && !strings.HasPrefix(f, "--") {
			if strings.ContainsRune(f, 'f') {
				return true
			}
		}
	}
	return false
}

func pushProtected(argv []string, st repoState) bool {
	if !isGitSub(argv, "push") || pushForce(argv) {
		return false
	}
	_, pos := splitPush(argv)
	specs := refspecs(pos, st.remotes)
	if len(specs) == 0 {
		return false
	}
	for _, spec := range specs {
		if destProtected(spec, st) {
			return true
		}
	}
	return false
}

func pushCurrentProtected(argv []string, st repoState) bool {
	if !isGitSub(argv, "push") || pushForce(argv) {
		return false
	}
	_, pos := splitPush(argv)
	if len(refspecs(pos, st.remotes)) > 0 {
		return false
	}
	if st.err != nil || st.branch == "" {
		return true
	}
	return protectedBranch(st.branch)
}

func destProtected(spec string, st repoState) bool {
	dest := strings.TrimPrefix(spec, "+")
	if i := strings.LastIndex(dest, ":"); i >= 0 {
		dest = dest[i+1:]
	}
	dest = strings.TrimPrefix(dest, "refs/heads/")
	if dest == "HEAD" {
		if st.err != nil || st.branch == "" {
			return true
		}
		dest = st.branch
	}
	return protectedBranch(dest)
}

func protectedBranch(name string) bool {
	switch name {
	case "main", "master", "develop":
		return true
	default:
		return strings.HasPrefix(name, "release/")
	}
}

func refspecs(positionals []string, remotes map[string]bool) []string {
	if len(positionals) == 0 {
		return nil
	}
	first := positionals[0]
	if remotes[first] || looksLikeURL(first) {
		return positionals[1:]
	}
	return positionals
}

func looksLikeURL(s string) bool {
	return strings.Contains(s, "://") || strings.HasPrefix(s, "git@")
}

func splitPush(argv []string) (flags, positionals []string) {
	args := argv[2:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			if flagTakesValue(a) && !strings.Contains(a, "=") && i+1 < len(args) {
				i++
			}
			continue
		}
		positionals = append(positionals, a)
	}
	return flags, positionals
}

func flagTakesValue(flag string) bool {
	switch flag {
	case "-o", "--repo", "--exec", "--receive-pack", "--push-option", "--signed":
		return true
	default:
		return false
	}
}

func resetHardUpstream(argv []string, st repoState) bool {
	if !isGitSub(argv, "reset") {
		return false
	}
	hard := false
	for _, a := range argv[2:] {
		if a == "--hard" {
			hard = true
			break
		}
	}
	if !hard {
		return false
	}
	if st.err != nil {
		return true
	}
	return st.upstream
}

func gitClean(argv []string) bool {
	if !isGitSub(argv, "clean") {
		return false
	}
	force, dirs := false, false
	for _, a := range argv[2:] {
		if a == "--" {
			break
		}
		if a == "--force" {
			force = true
			continue
		}
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") {
			for _, c := range a[1:] {
				switch c {
				case 'f':
					force = true
				case 'd':
					dirs = true
				}
			}
		}
	}
	return force && dirs
}

func rmOutside(project string, argv []string) bool {
	if len(argv) == 0 || baseName(argv[0]) != "rm" {
		return false
	}
	recursive := false
	var paths []string
	end := false
	for _, a := range argv[1:] {
		if end {
			paths = append(paths, a)
			continue
		}
		if a == "--" {
			end = true
			continue
		}
		if a == "--recursive" {
			recursive = true
			continue
		}
		if strings.HasPrefix(a, "--") {
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			for _, c := range a[1:] {
				if c == 'r' || c == 'R' {
					recursive = true
				}
			}
			continue
		}
		paths = append(paths, a)
	}
	if !recursive || len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		_, _, inside, err := resolveInProject(project, p)
		if err != nil || !inside {
			return true
		}
	}
	return false
}

func chmod777(argv []string) bool {
	if len(argv) == 0 || baseName(argv[0]) != "chmod" {
		return false
	}
	for _, a := range argv[1:] {
		if a == "777" {
			return true
		}
	}
	return false
}

func isPublish(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	base := baseName(argv[0])
	switch base {
	case "npm", "pnpm", "yarn", "bun", "cargo":
		for _, a := range argv[1:] {
			if a == "publish" {
				return true
			}
		}
	case "gem":
		return len(argv) > 1 && argv[1] == "push"
	case "twine":
		return len(argv) > 1 && argv[1] == "upload"
	case "dotnet":
		return len(argv) > 2 && argv[1] == "nuget" && argv[2] == "push"
	}
	return false
}

func containerRemove(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	base := baseName(argv[0])
	if base != "docker" && base != "podman" {
		return false
	}
	var pos []string
	for _, a := range argv[1:] {
		if a == "--" {
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		pos = append(pos, a)
	}
	if len(pos) == 0 {
		return false
	}
	if pos[0] == "rmi" {
		return true
	}
	if len(pos) >= 2 {
		switch pos[0] + " " + pos[1] {
		case "volume rm", "volume prune", "image rm", "image prune", "system prune":
			return true
		}
	}
	return false
}
