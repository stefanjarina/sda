// Package dockertest provides a scripted docker.Runner for tests, so code
// built on docker.Api can be exercised without a Docker daemon or binary.
package dockertest

import (
	"errors"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/stefanjarina/sda/internal/docker"
)

// ErrExit is the error a failing stub returns, standing in for the
// *exec.ExitError a real non-zero docker exit produces.
var ErrExit = errors.New("exit status 1")

// Stub is the scripted outcome of docker invocations that match its tokens.
type Stub struct {
	tokens []string
	stdout string
	stderr string
	err    error
	// remaining counts how many more invocations the stub answers; -1 is
	// unlimited.
	remaining int
}

// Times limits the stub to the next n matching invocations; after that it
// no longer matches and other stubs (or the silent default) apply.
func (s *Stub) Times(n int) *Stub {
	s.remaining = n
	return s
}

// Returns makes matching invocations print stdout and succeed.
func (s *Stub) Returns(stdout string) *Stub {
	s.stdout = stdout
	return s
}

// Fails makes matching invocations print stderr and exit non-zero.
func (s *Stub) Fails(stderr string) *Stub {
	s.stderr = stderr
	s.err = ErrExit
	return s
}

// FakeRunner is a docker.Runner that records every invocation and answers it
// from the registered stubs. Invocations no stub matches succeed silently.
type FakeRunner struct {
	mu    sync.Mutex
	stubs []*Stub
	calls [][]string
}

var _ docker.Runner = (*FakeRunner)(nil)

// On registers a stub for invocations whose argv contains every token, in
// any order (e.g. On("ps", "name=sda-postgres")). When several stubs match,
// the one with the most tokens wins; among equals, the latest registered.
func (f *FakeRunner) On(tokens ...string) *Stub {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := &Stub{tokens: tokens, remaining: -1}
	f.stubs = append(f.stubs, s)
	return s
}

func (f *FakeRunner) Run(_ string, inv docker.Invocation) error {
	f.mu.Lock()
	f.calls = append(f.calls, slices.Clone(inv.Args))
	stub := f.match(inv.Args)
	if stub != nil && stub.remaining > 0 {
		stub.remaining--
	}
	f.mu.Unlock()

	if stub == nil {
		return nil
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

// Calls returns every recorded invocation's argv, in order.
func (f *FakeRunner) Calls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = slices.Clone(c)
	}
	return out
}

// CallsWith returns the recorded invocations whose argv contains every token.
func (f *FakeRunner) CallsWith(tokens ...string) [][]string {
	var out [][]string
	for _, c := range f.Calls() {
		if containsAll(c, tokens) {
			out = append(out, c)
		}
	}
	return out
}

// Called reports whether any invocation's argv contained every token.
func (f *FakeRunner) Called(tokens ...string) bool {
	return len(f.CallsWith(tokens...)) > 0
}

// Commands returns each recorded invocation joined into one string, which
// keeps assertions on call order short.
func (f *FakeRunner) Commands() []string {
	calls := f.Calls()
	out := make([]string, len(calls))
	for i, c := range calls {
		out[i] = strings.Join(c, " ")
	}
	return out
}

// PsLine renders one `docker ps --format {{json .}}` line.
func PsLine(name, image, state, status string, labels ...string) string {
	q := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }
	return `{"ID":` + q("id-"+name) + `,"Names":` + q(name) + `,"Image":` + q(image) +
		`,"Ports":"","Status":` + q(status) + `,"State":` + q(state) +
		`,"Labels":` + q(strings.Join(labels, ",")) + "}\n"
}
