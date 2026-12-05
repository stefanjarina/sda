package cmd

import (
	"io"
	"strings"

	"github.com/mattn/go-runewidth"
)

// tableCell is one cell of a rendered table. Text is the visible content;
// Color is an optional ANSI SGR sequence (e.g. "\033[32m") applied to Text only.
type tableCell struct {
	Text  string
	Color string
}

const (
	ansiReset      = "\033[0m"
	tableColumnGap = 3
)

// renderTable writes rows as space-aligned columns. Column widths are computed
// from the visible display width of each cell's Text (wide runes such as emoji
// count as two columns), and color codes are added after padding, so they never
// affect alignment. This replaces text/tabwriter, which counts raw bytes/runes
// and misaligns columns containing ANSI escapes or double-width characters.
func renderTable(w io.Writer, rows [][]tableCell) error {
	var widths []int
	for _, row := range rows {
		for i, c := range row {
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			if cw := runewidth.StringWidth(c.Text); cw > widths[i] {
				widths[i] = cw
			}
		}
	}

	var b strings.Builder
	for _, row := range rows {
		// Trailing empty cells would leave trailing spaces.
		for len(row) > 1 && row[len(row)-1].Text == "" {
			row = row[:len(row)-1]
		}
		for i, c := range row {
			if c.Color != "" {
				b.WriteString(c.Color)
				b.WriteString(c.Text)
				b.WriteString(ansiReset)
			} else {
				b.WriteString(c.Text)
			}
			if i < len(row)-1 {
				pad := widths[i] - runewidth.StringWidth(c.Text) + tableColumnGap
				b.WriteString(strings.Repeat(" ", pad))
			}
		}
		b.WriteByte('\n')
	}
	_, err := io.WriteString(w, b.String())
	return err
}
