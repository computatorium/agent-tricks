package login

import (
	"strings"
)

// environment is a process environment in the NAME=value form of os.Environ.
// Windows names its variables without regard to case; elsewhere case counts.
type environment struct {
	list []string
	goos string
}

func (e environment) same(a, b string) bool {
	if e.goos == windowsGOOS {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// get is the value of a variable, or "" when it is unset.
func (e environment) get(name string) string {
	for _, entry := range e.list {
		if key, value, ok := strings.Cut(entry, "="); ok && e.same(key, name) {
			return value
		}
	}
	return ""
}

// change returns the environment with the variables in set given their
// values and those in unset removed. The original is not modified.
func (e environment) change(set map[string]string, unset []string) []string {
	out := make([]string, 0, len(e.list)+len(set))
	for _, entry := range e.list {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := e.find(set, key); replaced {
			continue
		}
		if e.listed(unset, key) {
			continue
		}
		out = append(out, entry)
	}
	for name, value := range set {
		out = append(out, name+"="+value)
	}
	return out
}

func (e environment) find(set map[string]string, key string) (string, bool) {
	for name, value := range set {
		if e.same(name, key) {
			return value, true
		}
	}
	return "", false
}

func (e environment) listed(names []string, key string) bool {
	for _, name := range names {
		if e.same(name, key) {
			return true
		}
	}
	return false
}
