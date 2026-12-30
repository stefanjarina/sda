package utils

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
)

func requireYesInJSONMode() error {
	if JSONMode() {
		return fmt.Errorf("--json requires -y; confirmation prompts are not supported in JSON mode")
	}
	return nil
}

// Confirm prints question and reads a yes/no answer from stdin. In JSON mode
// it refuses to prompt and returns an error, so scripted callers must pass -y.
func Confirm(question string) (bool, error) {
	if err := requireYesInJSONMode(); err != nil {
		return false, err
	}
	return askYesNo(os.Stdin, os.Stdout, question), nil
}

// askYesNo reads one line: Enter, "y" and "yes" mean yes, anything else no.
// Input that ends without an answer (no terminal, interrupted) is also a "no".
func askYesNo(in io.Reader, out io.Writer, question string) bool {
	_, _ = fmt.Fprint(out, question)

	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil {
		_, _ = fmt.Fprintln(out) // no Enter was echoed; end the prompt line
		if line == "" {
			return false
		}
	}

	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return true
	}
	return false
}
