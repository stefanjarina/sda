package compose

import (
	"reflect"
	"testing"
)

func TestSplitArgs(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []string
	}{
		{
			name:     "sqlcmd with single-quoted password placeholder",
			input:    `/opt/mssql-tools/bin/sqlcmd -S localhost -U sa -P '{{.PASSWORD}}'`,
			expected: []string{"/opt/mssql-tools/bin/sqlcmd", "-S", "localhost", "-U", "sa", "-P", "{{.PASSWORD}}"},
		},
		{
			name:     "psql connection string with embedded password",
			input:    `psql 'postgresql://postgres:{{.PASSWORD}}@localhost:5432'`,
			expected: []string{"psql", "postgresql://postgres:{{.PASSWORD}}@localhost:5432"},
		},
		{
			name:     "mysql adjacent quoted flag",
			input:    `mysql -uroot -p'{{.PASSWORD}}'`,
			expected: []string{"mysql", "-uroot", "-p{{.PASSWORD}}"},
		},
		{
			name:     "single word command",
			input:    `redis-cli`,
			expected: []string{"redis-cli"},
		},
		{
			name:     "command with plain argument",
			input:    `./rvn admin-channel`,
			expected: []string{"./rvn", "admin-channel"},
		},
		{
			name:     "no password",
			input:    `cqlsh`,
			expected: []string{"cqlsh"},
		},
		{
			name:     "double quotes",
			input:    `mongo -u admin -p "{{.PASSWORD}}"`,
			expected: []string{"mongo", "-u", "admin", "-p", "{{.PASSWORD}}"},
		},
		{
			name:     "empty string",
			input:    ``,
			expected: nil,
		},
		{
			name:     "extra whitespace",
			input:    `  redis-cli   -a  {{.PASSWORD}}  `,
			expected: []string{"redis-cli", "-a", "{{.PASSWORD}}"},
		},
		{
			name:     "tabs as delimiters",
			input:    "cmd\t--flag\tval",
			expected: []string{"cmd", "--flag", "val"},
		},
		{
			name:     "nested quotes",
			input:    `echo "it's ok" 'say "hi"'`,
			expected: []string{"echo", "it's ok", `say "hi"`},
		},
		{
			name:     "backslashes preserved literally",
			input:    `"C:\Program Files\tool.exe" --path C:\a\b --quoted 'x\y'`,
			expected: []string{`C:\Program Files\tool.exe`, "--path", `C:\a\b`, "--quoted", `x\y`},
		},
		{
			name:     "empty quoted tokens",
			input:    `cmd "" ''`,
			expected: []string{"cmd", "", ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SplitArgs(tt.input)
			if !reflect.DeepEqual(result, tt.expected) {
				t.Errorf("SplitArgs(%q) = %#v, want %#v", tt.input, result, tt.expected)
			}
		})
	}
}
