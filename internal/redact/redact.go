// Package redact scrubs secrets from text that a person or a model will see.
package redact

import (
	"os"
	"regexp"
	"sort"
	"strings"
)

// Redactor replaces environment secrets and known token shapes with [REDACTED].
type Redactor struct {
	secrets []string
	pats    []*regexp.Regexp
}

const marker = "[REDACTED]"

var secretEnvName = regexp.MustCompile(`(?i)(key|token|secret|password|credential|auth)`)

// SecretEnvName reports whether a variable name is treated as holding a secret.
func SecretEnvName(key string) bool {
	return secretEnvName.MatchString(key)
}

// New builds a redactor from an environment list of KEY=VALUE entries.
func New(environ []string) *Redactor {
	var secrets []string
	for _, entry := range environ {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || len(val) < 8 || strings.TrimSpace(val) == "" {
			continue
		}
		if SecretEnvName(key) {
			secrets = append(secrets, val)
		}
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	return &Redactor{
		secrets: secrets,
		pats: []*regexp.Regexp{
			regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
			regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
			regexp.MustCompile(`(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`),
			regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
			regexp.MustCompile(`xox[baprs]-[A-Za-z0-9-]{10,}`),
			regexp.MustCompile(`sk-[A-Za-z0-9_\-]{20,}`),
			regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._\-+/=]{8,}`),
		},
	}
}

// FromProcess uses the current process environment.
func FromProcess() *Redactor {
	return New(os.Environ())
}

// Scrub returns text with secrets replaced.
func (r *Redactor) Scrub(s string) string {
	if r == nil || s == "" {
		return s
	}
	for _, secret := range r.secrets {
		s = strings.ReplaceAll(s, secret, marker)
	}
	for _, pat := range r.pats {
		s = pat.ReplaceAllString(s, marker)
	}
	return s
}
