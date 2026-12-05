package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// EnvFileHeader starts every override.env sda creates.
const EnvFileHeader = "# Written by sda. Edit freely; sda only updates the SDA_* keys it manages."

// EnvFile is a dotenv file (override.env, .env) that can be updated without
// losing comments, blank lines, order or keys sda does not know.
//
// Syntax, as Compose reads it: KEY=VALUE lines, optional "export " prefix,
// "#" comment lines, blank lines. Values may be unquoted (a " #" starts an
// inline comment, also right after "=" as in "KEY= # note", which is empty;
// surrounding blanks are trimmed), single-quoted (literal) or
// double-quoted (\n, \r, \t, \\, \" and \$ escapes). Quoted values may span
// lines. Values are not interpolated: sda injects them as process
// environment, so Compose does not parse the file again.
type EnvFile struct {
	entries []envEntry
	newline string
}

type envEntry struct {
	// raw is the entry's text, possibly several lines joined with "\n".
	raw string
	// key is "" for comments and blank lines.
	key   string
	value string
	// lead is raw up to the value ("export KEY="), tail what follows it
	// (" # comment"). Only set for single-line entries, so Set can rewrite
	// the value alone.
	lead, tail string
}

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

// ParseEnv parses dotenv content. It fails on a line that is neither a
// comment, blank, nor KEY=VALUE, and on an unterminated quoted value.
func ParseEnv(data []byte) (*EnvFile, error) {
	text := string(data)
	f := &EnvFile{newline: "\n"}
	if strings.Contains(text, "\r\n") {
		f.newline = "\r\n"
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return f, nil
	}

	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			f.entries = append(f.entries, envEntry{raw: line})
			continue
		}

		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE, got %q", i+1, line)
		}
		key := strings.TrimSpace(line[:eq])
		key = strings.TrimSpace(strings.TrimPrefix(key, "export "))
		if !envKeyRe.MatchString(key) {
			return nil, fmt.Errorf("line %d: invalid variable name %q", i+1, key)
		}

		start := eq + 1
		for start < len(line) && (line[start] == ' ' || line[start] == '\t') {
			start++
		}
		rest := line[start:]

		if rest == "" || (rest[0] != '\'' && rest[0] != '"') {
			// Split before trimming: the blank after "=" can start a
			// comment ("KEY= # note" is an empty value).
			value, tail := splitInlineComment(line[eq+1:])
			trimmed := strings.TrimLeft(value, " \t")
			lead := line[:eq+1+len(value)-len(trimmed)]
			f.entries = append(f.entries, envEntry{raw: line, key: key, value: trimmed, lead: lead, tail: tail})
			continue
		}

		// Quoted value, possibly continuing on the following lines.
		first := i
		quoted := rest
		for {
			value, after, ok := unquote(quoted)
			if ok {
				if t := strings.TrimSpace(after); t != "" && !strings.HasPrefix(t, "#") {
					return nil, fmt.Errorf("line %d: unexpected text after the closing quote: %q", i+1, after)
				}
				e := envEntry{raw: strings.Join(lines[first:i+1], "\n"), key: key, value: value}
				if first == i {
					e.lead, e.tail = line[:start], after
				}
				f.entries = append(f.entries, e)
				break
			}
			if i+1 >= len(lines) {
				return nil, fmt.Errorf("line %d: unterminated quoted value for %s", first+1, key)
			}
			i++
			quoted += "\n" + lines[i]
		}
	}
	return f, nil
}

// splitInlineComment splits an unquoted value from a " #" comment.
func splitInlineComment(s string) (value, tail string) {
	for i := 1; i < len(s); i++ {
		if s[i] == '#' && (s[i-1] == ' ' || s[i-1] == '\t') {
			v := strings.TrimRight(s[:i], " \t")
			return v, s[len(v):]
		}
	}
	v := strings.TrimRight(s, " \t")
	return v, s[len(v):]
}

// unquote reads a quoted value at the start of s. ok is false when the
// closing quote is missing.
func unquote(s string) (value, after string, ok bool) {
	q := s[0]
	if q == '\'' {
		end := strings.IndexByte(s[1:], '\'')
		if end < 0 {
			return "", "", false
		}
		return s[1 : end+1], s[end+2:], true
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s):
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '\\', '"', '$':
				b.WriteByte(s[i])
			default:
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
		case c == '"':
			return b.String(), s[i+1:], true
		default:
			b.WriteByte(c)
		}
	}
	return "", "", false
}

// ReadEnvFile reads and parses path. A missing file is an empty EnvFile.
func ReadEnvFile(path string) (*EnvFile, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &EnvFile{newline: "\n"}, nil
	}
	if err != nil {
		return nil, err
	}
	f, err := ParseEnv(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return f, nil
}

// Get returns the value of key. When a key appears more than once the last
// one wins, as in Compose.
func (f *EnvFile) Get(key string) (string, bool) {
	for i := len(f.entries) - 1; i >= 0; i-- {
		if f.entries[i].key == key {
			return f.entries[i].value, true
		}
	}
	return "", false
}

// Keys returns every key once, in order of first appearance.
func (f *EnvFile) Keys() []string {
	seen := map[string]bool{}
	var keys []string
	for _, e := range f.entries {
		if e.key != "" && !seen[e.key] {
			seen[e.key] = true
			keys = append(keys, e.key)
		}
	}
	return keys
}

// Values returns every key with its effective value.
func (f *EnvFile) Values() map[string]string {
	values := map[string]string{}
	for _, e := range f.entries {
		if e.key != "" {
			values[e.key] = e.value
		}
	}
	return values
}

// Set updates key in place (its effective, i.e. last, line; an inline
// comment is kept) or appends it at the end. A file that was empty gets the
// sda header first.
func (f *EnvFile) Set(key, value string) error {
	if !envKeyRe.MatchString(key) {
		return fmt.Errorf("invalid variable name %q", key)
	}
	formatted := FormatEnvValue(value)
	for i := len(f.entries) - 1; i >= 0; i-- {
		e := &f.entries[i]
		if e.key != key {
			continue
		}
		if e.lead == "" {
			e.lead = key + "="
		}
		// A comment glued to a closing quote ('x'#c) needs a blank once the
		// value may be unquoted, or it would read back as part of the value.
		if t := e.tail; t != "" && t[0] != ' ' && t[0] != '\t' {
			e.tail = " " + t
		}
		e.value = value
		e.raw = e.lead + formatted + e.tail
		return nil
	}
	if len(f.entries) == 0 {
		f.entries = append(f.entries, envEntry{raw: EnvFileHeader})
	}
	f.entries = append(f.entries, envEntry{raw: key + "=" + formatted, key: key, value: value, lead: key + "="})
	return nil
}

// Unset removes every line of key and reports whether there was one.
func (f *EnvFile) Unset(key string) bool {
	kept := f.entries[:0]
	removed := false
	for _, e := range f.entries {
		if e.key == key {
			removed = true
			continue
		}
		kept = append(kept, e)
	}
	f.entries = kept
	return removed
}

// Bytes renders the file, with the line endings it was read with.
func (f *EnvFile) Bytes() []byte {
	if len(f.entries) == 0 {
		return nil
	}
	nl := f.newline
	if nl == "" {
		nl = "\n"
	}
	var b strings.Builder
	for _, e := range f.entries {
		b.WriteString(strings.ReplaceAll(e.raw, "\n", nl))
		b.WriteString(nl)
	}
	return []byte(b.String())
}

// WriteFile writes the file atomically.
func (f *EnvFile) WriteFile(path string) error {
	return writeFileAtomic(path, f.Bytes(), 0600)
}

// UpdateEnvFile sets keys in the dotenv file at path, creating it (with the
// sda header) when missing. Keys are applied in sorted order so new keys are
// appended deterministically.
func UpdateEnvFile(path string, values map[string]string) error {
	f, err := ReadEnvFile(path)
	if err != nil {
		return err
	}
	for _, k := range slices.Sorted(maps.Keys(values)) {
		if err := f.Set(k, values[k]); err != nil {
			return err
		}
	}
	return f.WriteFile(path)
}

var plainEnvValueRe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=-]+$`)

// FormatEnvValue quotes value so ParseEnv reads it back unchanged: bare when
// it is plain, single-quoted when that is enough, double-quoted otherwise.
// Values with "$" are quoted too, so the file stays safe to hand to Compose.
func FormatEnvValue(value string) string {
	if value == "" || plainEnvValueRe.MatchString(value) {
		return value
	}
	if !strings.ContainsAny(value, "'\n\r") {
		return "'" + value + "'"
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "$", `\$`)
	return `"` + r.Replace(value) + `"`
}

// writeFileAtomic writes data to a temp file next to path and renames it
// over path, creating the parent directory.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
