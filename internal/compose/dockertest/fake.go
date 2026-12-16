// Package dockertest provides a scripted compose.Runner for tests, so code
// built on compose.Engine runs without a Docker daemon or binary.
package dockertest

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/stefanjarina/sda/internal/compose"
)

// ErrExit stands in for the *exec.ExitError a non-zero docker exit produces.
var ErrExit = errors.New("exit status 1")

// Stub is the scripted outcome of invocations that match its tokens.
type Stub struct {
	tokens    []string
	stdout    string
	stderr    string
	err       error
	remaining int
	do        func(compose.Invocation)
}

// Times limits the stub to the next n matching invocations.
func (s *Stub) Times(n int) *Stub {
	s.remaining = n
	return s
}

// Returns makes matching invocations print stdout and succeed.
func (s *Stub) Returns(stdout string) *Stub {
	s.stdout = stdout
	return s
}

// ReturnsFile is Returns with the content of a fixture file. It panics when
// the file cannot be read.
func (s *Stub) ReturnsFile(path string) *Stub {
	data, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return s.Returns(string(data))
}

// Fails makes matching invocations print stderr and exit non-zero.
func (s *Stub) Fails(stderr string) *Stub {
	s.stderr = stderr
	s.err = ErrExit
	return s
}

// FailsWith makes matching invocations return err (e.g. an *exec.ExitError).
func (s *Stub) FailsWith(err error) *Stub {
	s.err = err
	return s
}

// Do runs fn for every matching invocation, before output is written.
func (s *Stub) Do(fn func(compose.Invocation)) *Stub {
	s.do = fn
	return s
}

// Call is one recorded invocation.
type Call struct {
	Args []string
	// Env is the environment passed to the process (nil = inherited).
	Env []string
}

// Getenv returns the last value of key in the call's environment.
func (c Call) Getenv(key string) (string, bool) {
	for i := len(c.Env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(c.Env[i], "="); ok && k == key {
			return v, true
		}
	}
	return "", false
}

// String is the argv joined with spaces.
func (c Call) String() string {
	return strings.Join(c.Args, " ")
}

// HasInOrder reports whether the call's argv contains every token in order
// (not necessarily contiguous).
func (c Call) HasInOrder(tokens ...string) bool {
	return containsInOrder(c.Args, tokens)
}

// FakeRunner records every invocation and answers it from the registered
// stubs. Invocations no stub matches succeed silently.
type FakeRunner struct {
	mu    sync.Mutex
	stubs []*Stub
	calls []Call
}

var _ compose.Runner = (*FakeRunner)(nil)

// On registers a stub for invocations whose argv contains every token, in
// any order. When several stubs match, the one with the most tokens wins;
// among equals, the latest registered.
func (f *FakeRunner) On(tokens ...string) *Stub {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := &Stub{tokens: tokens, remaining: -1}
	f.stubs = append(f.stubs, s)
	return s
}

func (f *FakeRunner) Run(_ string, inv compose.Invocation) error {
	f.mu.Lock()
	f.calls = append(f.calls, Call{Args: slices.Clone(inv.Args), Env: slices.Clone(inv.Env)})
	stub := f.match(inv.Args)
	if stub != nil && stub.remaining > 0 {
		stub.remaining--
	}
	f.mu.Unlock()

	if stub == nil {
		return nil
	}
	if stub.do != nil {
		stub.do(inv)
	}
	if stub.stdout != "" && inv.Stdout != nil {
		_, _ = io.WriteString(inv.Stdout, stub.stdout)
	}
	if stub.stderr != "" && inv.Stderr != nil {
		_, _ = io.WriteString(inv.Stderr, stub.stderr)
	}
	return stub.err
}

func (f *FakeRunner) match(args []string) *Stub {
	var best *Stub
	for _, s := range f.stubs {
		if s.remaining == 0 || !containsAll(args, s.tokens) {
			continue
		}
		if best == nil || len(s.tokens) >= len(best.tokens) {
			best = s
		}
	}
	return best
}

func containsAll(args, tokens []string) bool {
	for _, t := range tokens {
		if !slices.Contains(args, t) {
			return false
		}
	}
	return true
}

func containsInOrder(args, tokens []string) bool {
	i := 0
	for _, a := range args {
		if i == len(tokens) {
			return true
		}
		if a == tokens[i] {
			i++
		}
	}
	return i == len(tokens)
}

// Calls returns every recorded invocation, in order.
func (f *FakeRunner) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Call, len(f.calls))
	for i, c := range f.calls {
		out[i] = Call{Args: slices.Clone(c.Args), Env: slices.Clone(c.Env)}
	}
	return out
}

// CallsWith returns the recorded invocations whose argv contains every token.
func (f *FakeRunner) CallsWith(tokens ...string) []Call {
	var out []Call
	for _, c := range f.Calls() {
		if containsAll(c.Args, tokens) {
			out = append(out, c)
		}
	}
	return out
}

// Called reports whether any invocation's argv contained every token.
func (f *FakeRunner) Called(tokens ...string) bool {
	return len(f.CallsWith(tokens...)) > 0
}

// CallsInOrder returns the recorded invocations whose argv contains every token
// in order (not necessarily contiguous).
func (f *FakeRunner) CallsInOrder(tokens ...string) []Call {
	var out []Call
	for _, c := range f.Calls() {
		if containsInOrder(c.Args, tokens) {
			out = append(out, c)
		}
	}
	return out
}

// CalledInOrder reports whether any invocation's argv contained every token in
// order (not necessarily contiguous).
func (f *FakeRunner) CalledInOrder(tokens ...string) bool {
	return len(f.CallsInOrder(tokens...)) > 0
}

// Commands returns each recorded argv joined into one string.
func (f *FakeRunner) Commands() []string {
	calls := f.Calls()
	out := make([]string, len(calls))
	for i, c := range calls {
		out[i] = c.String()
	}
	return out
}

// PsLine renders one `docker ps --format json` line. labels are key=value.
func PsLine(id, name, image, state, status, ports string, labels ...string) string {
	q := func(s string) string {
		r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
		return `"` + r.Replace(s) + `"`
	}
	return `{"ID":` + q(id) + `,"Names":` + q(name) + `,"Image":` + q(image) +
		`,"Ports":` + q(ports) + `,"Status":` + q(status) + `,"State":` + q(state) +
		`,"Labels":` + q(strings.Join(labels, ",")) + "}\n"
}

// ComposeContainerLine renders one `docker ps` line of a compose container:
// project <project>, member <member>, container <project>-<member>-1.
// extraLabels (key=value) are added, or replace a default label of that key.
func ComposeContainerLine(project, member, state, ports string, extraLabels ...string) string {
	name := project + "-" + member + "-1"
	labels := []string{
		"com.docker.compose.project=" + project,
		"com.docker.compose.service=" + member,
		"com.docker.compose.oneoff=False",
	}
	// An extra label with a default's key replaces it.
	for _, extra := range extraLabels {
		key, _, _ := strings.Cut(extra, "=")
		replaced := false
		for i, l := range labels {
			if strings.HasPrefix(l, key+"=") {
				labels[i], replaced = extra, true
			}
		}
		if !replaced {
			labels = append(labels, extra)
		}
	}
	status := "Up 1 minute"
	if state != "running" {
		status = "Exited (0) 1 minute ago"
	}
	return PsLine("id-"+name, name, member+":latest", state, status, ports, labels...)
}
