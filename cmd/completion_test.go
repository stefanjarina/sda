package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/stefanjarina/sda/internal/compose/dockertest"
)

// complete runs `sda __complete <args...>` (the last arg is the word being
// completed) and returns the candidates without descriptions, plus the
// directive line.
func (h *harness) complete(args ...string) ([]string, string) {
	h.t.Helper()
	// --config goes first, so it cannot split a flag from its value.
	full := slices.Concat([]string{"__complete", "--config", h.cfgPath}, args)
	resetRunState()
	root := newRootCmd()
	var res result
	res.stdout, res.stderr = captureOutput(h.t, func() {
		res.code = execute(root, full)
	})
	res.expect(h.t, 0)
	var names []string
	directive := ""
	for _, line := range strings.Split(strings.TrimSpace(res.stdout), "\n") {
		if strings.HasPrefix(line, ":") {
			directive = line
			continue
		}
		if line == "" {
			continue
		}
		name, _, _ := strings.Cut(line, "\t")
		names = append(names, name)
	}
	if strings.Contains(res.stderr, "warning") {
		h.t.Errorf("completion printed a warning: %q", res.stderr)
	}
	return names, directive
}

func resetRunState() {
	viper.Reset()
	cfgFile = ""
	app = nil
}

func expectNames(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(want) == 0 {
		want = nil
	}
	if !slices.Equal(got, want) {
		t.Errorf("completions = %v, want %v", got, want)
	}
}

// noFileComp is cobra's ShellCompDirectiveNoFileComp line.
const noFileComp = ":4"

func completionStatus(h *harness) {
	h.status(
		container("postgres", "postgres", "running", ""),
		container("redis", "redis", "exited", ""),
		container("stack", "web", "running", ""),
		container("stack", "api", "exited", ""),
		container("gone", "app", "exited", ""),
	)
}

func TestCompleteServicesByState(t *testing.T) {
	cases := []struct {
		cmd  []string
		want []string
	}{
		// running + partial
		{[]string{"stop"}, []string{"postgres", "stack"}},
		{[]string{"connect"}, []string{"postgres", "stack"}},
		{[]string{"open"}, []string{"postgres", "stack"}},
		{[]string{"exec"}, []string{"postgres", "stack"}},
		// cobra lists the subcommands (ls, rm) too.
		{[]string{"forward"}, []string{"ls", "rm", "postgres", "stack"}},
		// created, not fully running
		{[]string{"start"}, []string{"redis", "stack"}},
		// any created stack
		{[]string{"restart"}, []string{"postgres", "redis", "stack"}},
		{[]string{"logs"}, []string{"postgres", "redis", "stack"}},
		{[]string{"update"}, []string{"postgres", "redis", "stack"}},
		// created + orphaned projects
		{[]string{"rm"}, []string{"gone", "postgres", "redis", "stack"}},
		// installed, state does not matter
		{[]string{"show"}, []string{"postgres", "redis", "stack"}},
		{[]string{"url"}, []string{"postgres", "redis", "stack"}},
		{[]string{"eject"}, []string{"postgres", "redis", "stack"}},
		{[]string{"config", "path"}, []string{"postgres", "redis", "stack"}},
		{[]string{"config", "validate"}, []string{"postgres", "redis", "stack"}},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.cmd, "_"), func(t *testing.T) {
			h := newHarness(t)
			completionStatus(h)
			got, directive := h.complete(append(c.cmd, "")...)
			expectNames(t, got, c.want...)
			if directive != noFileComp {
				t.Errorf("directive = %q, want %q", directive, noFileComp)
			}
		})
	}
}

func TestCompleteUpOffersCatalog(t *testing.T) {
	h := newHarness(t)
	got, _ := h.complete("up", "")
	// Installed (postgres, redis, stack) and the not installed test catalog.
	for _, want := range []string{"cassandra", "mariadb", "postgres", "redis", "stack", "valkey"} {
		if !slices.Contains(got, want) {
			t.Errorf("up completions lack %q: %v", want, got)
		}
	}
	if slices.Contains(got, "gone") {
		t.Errorf("up completions include an orphan: %v", got)
	}
	if h.fake.Called("ps") {
		t.Errorf("up completion called docker: %v", h.fake.Commands())
	}

	got, _ = h.complete("up", "ma")
	expectNames(t, got, "mariadb")
}

func TestCompleteDescriptions(t *testing.T) {
	h := newHarness(t)
	completionStatus(h)
	root := newRootCmd()
	resetRunState()
	stdout, _ := captureOutput(t, func() {
		execute(root, []string{"__complete", "stop", "--config", h.cfgPath, "p"})
	})
	if !strings.Contains(stdout, "postgres\tRelational database [running]") {
		t.Errorf("stdout lacks the described entry:\n%s", stdout)
	}

	// Primary member of a multi-member stack carries the \tprimary description.
	resetRunState()
	stdout, _ = captureOutput(t, func() {
		execute(newRootCmd(), []string{"__complete", "connect", "--config", h.cfgPath, "stack", ""})
	})
	if !strings.Contains(stdout, "web\tprimary\n") {
		t.Errorf("stdout lacks primary description:\n%s", stdout)
	}
	if strings.Contains(stdout, "api\tprimary") || strings.Contains(stdout, "db\tprimary") {
		t.Errorf("non-primary member marked primary:\n%s", stdout)
	}
}

func TestCompleteDockerDownOffersInstalled(t *testing.T) {
	h := newHarness(t)
	h.status().Fails("Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?")
	got, _ := h.complete("stop", "")
	expectNames(t, got, "postgres", "redis", "stack")
}

func TestCompleteMembersAndEndpoints(t *testing.T) {
	h := newHarness(t)
	completionStatus(h)

	got, _ := h.complete("connect", "stack", "")
	expectNames(t, got, "api", "db", "web")
	got, _ = h.complete("logs", "stack", "a")
	expectNames(t, got, "api")
	got, _ = h.complete("exec", "stack", "")
	expectNames(t, got, "api", "db", "web")
	got, _ = h.complete("forward", "stack", "")
	expectNames(t, got, "api", "db", "web")
	// Nothing after the last argument.
	got, _ = h.complete("connect", "stack", "db", "")
	expectNames(t, got)

	got, _ = h.complete("url", "stack", "")
	expectNames(t, got, "web", "api", "db")
	// open: web endpoints only.
	got, _ = h.complete("open", "stack", "")
	expectNames(t, got, "web", "api")

	// After "--" exec leaves the command to the shell.
	_, directive := h.complete("exec", "stack", "--", "")
	if directive != ":0" {
		t.Errorf("directive after -- = %q, want :0", directive)
	}
}

func TestCompleteSingleServiceArg(t *testing.T) {
	h := newHarness(t)
	completionStatus(h)
	for _, args := range [][]string{{"stop", "postgres", ""}, {"show", "postgres", ""}, {"stop", "--all", ""}} {
		got, directive := h.complete(args...)
		expectNames(t, got)
		if directive != noFileComp {
			t.Errorf("%v: directive = %q", args, directive)
		}
	}
}

func TestCompleteConfigCatalogNames(t *testing.T) {
	h := newHarness(t)
	got, _ := h.complete("config", "diff", "postgres", "")
	if slices.Contains(got, "postgres") || !slices.Contains(got, "redis") || slices.Contains(got, "stack") {
		t.Errorf("config diff completions = %v", got)
	}
	got, _ = h.complete("config", "reset", "postgres", "")
	if slices.Contains(got, "postgres") || !slices.Contains(got, "redis") || slices.Contains(got, "stack") {
		t.Errorf("config reset completions = %v", got)
	}
	got, _ = h.complete("config", "edit", "q")
	expectNames(t, got, "qdrant")
}

func TestCompleteForwardRm(t *testing.T) {
	h := newHarness(t)
	fwd := func(service, member string, port, host int) string {
		return dockertest.PsLine("f1", "sda-forward-"+service+"-"+member+"-"+itoa(port), "alpine/socat", "running", "Up 1 minute",
			"127.0.0.1:"+itoa(host)+"->"+itoa(port)+"/tcp",
			"sda.forward=true", "sda.forward.service="+service, "sda.forward.member="+member, "sda.forward.port="+itoa(port))
	}
	h.fake.On("ps", "label=sda.forward=true").Returns(fwd("stack", "db", 5432, 15432) + fwd("stack", "api", 3000, 3001))
	got, _ := h.complete("forward", "rm", "")
	expectNames(t, got, "stack")
	got, _ = h.complete("forward", "rm", "stack", "")
	expectNames(t, got, "api", "db")
	// 3rd-arg port completion with description.
	got, directive := h.complete("forward", "rm", "stack", "db", "")
	expectNames(t, got, "5432")
	if directive != noFileComp {
		t.Errorf("directive = %q, want %q", directive, noFileComp)
	}
	resetRunState()
	stdout, _ := captureOutput(t, func() {
		execute(newRootCmd(), []string{"__complete", "--config", h.cfgPath, "forward", "rm", "stack", "db", ""})
	})
	if !strings.Contains(stdout, "5432\t127.0.0.1:15432 -> db:5432") {
		t.Errorf("port completion lacks description:\n%s", stdout)
	}
	// --all suppresses completions, and no 4th arg is completed.
	for _, args := range [][]string{{"forward", "rm", "--all", ""}, {"forward", "rm", "stack", "db", "5432", ""}} {
		got, directive = h.complete(args...)
		expectNames(t, got)
		if directive != noFileComp {
			t.Errorf("%v: directive = %q, want %q", args, directive, noFileComp)
		}
	}
}

func TestCompleteBrokenConfigIsNoOp(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.cfgPath, "prefix: [broken\n")
	got, directive := h.complete("stop", "")
	expectNames(t, got)
	if directive != noFileComp {
		t.Errorf("directive = %q, want %q", directive, noFileComp)
	}
}

func TestCompleteFormatFlag(t *testing.T) {
	h := newHarness(t)
	got, _ := h.complete("ls", "--format", "")
	expectNames(t, got, "table", "json")
}

// Completion must not set up a config directory on TAB, and the completion
// scripts are generated without one.
func TestCompletionCreatesNothing(t *testing.T) {
	h := newHarness(t)
	missing := filepath.Join(h.dir, "fresh", "sda.yaml")
	resetRunState()
	stdout, stderr := captureOutput(t, func() {
		execute(newRootCmd(), []string{"__complete", "stop", "--config", missing, ""})
	})
	if strings.TrimSpace(stdout) != noFileComp || strings.Contains(stderr, "warning") {
		t.Errorf("stdout %q stderr %q", stdout, stderr)
	}
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		resetRunState()
		var code int
		stdout, _ := captureOutput(t, func() {
			code = execute(newRootCmd(), []string{"completion", shell, "--config", missing})
		})
		if code != 0 || !strings.Contains(stdout, "sda") {
			t.Errorf("completion %s: code %d, stdout %.80q", shell, code, stdout)
		}
	}
	if _, err := os.Stat(filepath.Dir(missing)); !os.IsNotExist(err) {
		t.Errorf("completion created %s", filepath.Dir(missing))
	}
}

// Every command declares how its arguments complete, so a new command
// cannot silently fall back to file names.
func TestEveryCommandCompletesArgs(t *testing.T) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			if !sub.IsAvailableCommand() || sub.Name() == "help" {
				continue
			}
			if sub.Runnable() && sub.ValidArgsFunction == nil {
				t.Errorf("%s has no ValidArgsFunction", sub.CommandPath())
			}
			walk(sub)
		}
	}
	walk(newRootCmd())
}
