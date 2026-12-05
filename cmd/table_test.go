package cmd

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

var ansiRE = regexp.MustCompile("\033\\[[0-9;]*m")

// columnStarts returns the display column at which each cell after the first
// begins, after stripping ANSI codes.
func columnStarts(line string, cells []string) []int {
	plain := ansiRE.ReplaceAllString(line, "")
	var starts []int
	pos := 0
	for i, c := range cells {
		idx := strings.Index(plain[pos:], c)
		if idx < 0 {
			return nil
		}
		if i > 0 {
			starts = append(starts, runewidth.StringWidth(plain[:pos+idx]))
		}
		pos += idx + len(c)
	}
	return starts
}

func TestRenderTableAlignsColoredAndWideCells(t *testing.T) {
	rows := [][]tableCell{
		{{Text: "NAME"}, {Text: "STATUS"}, {Text: "VERSION"}},
		{{Text: "postgres"}, {Text: "● running", Color: "\033[32m"}, {Text: "16"}},
		{{Text: "dagu"}, {Text: "📦 created", Color: "\033[33m"}, {Text: "latest"}},
		{{Text: "redis"}, {Text: "✗ stopped"}, {Text: "7"}},
	}

	var b strings.Builder
	if err := renderTable(&b, rows); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != len(rows) {
		t.Fatalf("got %d lines, want %d:\n%s", len(lines), len(rows), b.String())
	}

	var want []int
	for i, line := range lines {
		cells := make([]string, len(rows[i]))
		for j, c := range rows[i] {
			cells[j] = c.Text
		}
		got := columnStarts(line, cells)
		if got == nil {
			t.Fatalf("line %d %q missing cells", i, line)
		}
		if i == 0 {
			want = got
			continue
		}
		for j := range want {
			if got[j] != want[j] {
				t.Errorf("line %d column %d starts at %d, want %d\n%s", i, j+1, got[j], want[j], b.String())
			}
		}
	}

	// "📦 created" is 10 columns wide, so VERSION starts at 8 ("postgres") + 3, then 10 + 3.
	if want[0] != 11 || want[1] != 24 {
		t.Errorf("column starts = %v, want [11 24]", want)
	}
}

func TestRenderTableColorWrapsTextOnly(t *testing.T) {
	var b strings.Builder
	rows := [][]tableCell{
		{{Text: "A"}, {Text: "B"}},
		{{Text: "x", Color: "\033[31m"}, {Text: "y"}},
	}
	if err := renderTable(&b, rows); err != nil {
		t.Fatal(err)
	}
	want := "A   B\n\033[31mx\033[0m   y\n"
	if b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}

func TestStatusColor(t *testing.T) {
	cases := map[string]string{
		"running":     "\033[32m",
		"stopped":     "\033[31m",
		"created":     "\033[33m",
		"partial":     "\033[33m",
		"not created": "\033[2m",
		"unknown":     "\033[2m",
	}
	for status, want := range cases {
		if got := statusColor(status); got != want {
			t.Errorf("statusColor(%q) = %q, want %q", status, got, want)
		}
	}
}
