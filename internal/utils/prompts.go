package utils

import (
	"fmt"

	"github.com/erikgeiser/promptkit/confirmation"
)

func requireYesInJSONMode() error {
	if JSONMode() {
		return fmt.Errorf("--json requires -y; confirmation prompts are not supported in JSON mode")
	}
	return nil
}

// Confirm asks question interactively. In JSON mode it refuses to prompt and
// returns an error, so scripted callers must pass -y. A prompt that cannot be
// shown (no terminal, interrupted) counts as "no".
func Confirm(question string) (bool, error) {
	if err := requireYesInJSONMode(); err != nil {
		return false, err
	}

	input := confirmation.New(question, confirmation.Yes)

	answer, err := input.RunPrompt()
	if err != nil {
		return false, nil
	}

	return answer, nil
}
