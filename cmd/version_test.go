package cmd

import (
	"encoding/json"
	"runtime"
	"runtime/debug"
	"testing"
)

func withVersion(t *testing.T, tag, module string) {
	t.Helper()
	oldTag, oldRead := GitTag, readBuildInfo
	t.Cleanup(func() { GitTag, readBuildInfo = oldTag, oldRead })
	GitTag = tag
	readBuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: module}}, true
	}
}

func TestVersionResolution(t *testing.T) {
	cases := []struct{ tag, module, want string }{
		{"v1.2.3", "v9.9.9", "v1.2.3"},
		{"", "v0.0.18", "v0.0.18"},
		{"", "v0.0.19-0.20261206120000-14ae15b1c2d3+dirty", "v0.0.19-0.20261206120000-14ae15b1c2d3+dirty"},
		{"", "(devel)", "dev"},
		{"", "", "dev"},
	}
	for _, c := range cases {
		withVersion(t, c.tag, c.module)
		if got := Version(); got != c.want {
			t.Errorf("Version() with tag %q, module %q = %q, want %q", c.tag, c.module, got, c.want)
		}
	}
}

func TestVersionFlag(t *testing.T) {
	for _, c := range []struct{ tag, want string }{{"v1.2.3", "sda v1.2.3\n"}, {"", "sda dev\n"}} {
		withVersion(t, c.tag, "")
		resetRunState()
		root := newRootCmd()
		var res result
		// Without the harness: it appends --config, which cobra would take
		// for a command after a root-only flag.
		res.stdout, res.stderr = captureOutput(t, func() {
			res.code = execute(root, []string{"--version"})
		})
		res.ok(t)
		if res.stdout != c.want {
			t.Errorf("tag %q: stdout = %q, want %q", c.tag, res.stdout, c.want)
		}
	}
}

func TestVersionCommand(t *testing.T) {
	withVersion(t, "v1.2.3", "")
	h := newHarness(t)
	want := "sda v1.2.3 (" + runtime.Version() + ", " + runtime.GOOS + "/" + runtime.GOARCH + ")\n"
	if res := h.run("version").ok(t); res.stdout != want {
		t.Errorf("stdout = %q, want %q", res.stdout, want)
	}

	res := h.run("version", "--json").ok(t)
	var got versionResult
	if err := json.Unmarshal([]byte(res.stdout), &got); err != nil {
		t.Fatalf("invalid json %q: %v", res.stdout, err)
	}
	if got != (versionResult{Version: "v1.2.3", Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}) {
		t.Errorf("json = %+v", got)
	}
	if h.fake.Called("ps") {
		t.Errorf("version called docker: %v", h.fake.Commands())
	}
}

func TestCompleteVersionOffersNothing(t *testing.T) {
	h := newHarness(t)
	got, directive := h.complete("version", "")
	if len(got) != 0 || directive != noFileComp {
		t.Errorf("version completions = %v %q", got, directive)
	}
}
