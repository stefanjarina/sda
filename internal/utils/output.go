package utils

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/viper"
)

func JSONMode() bool {
	return viper.GetBool("json")
}

func Result(msg string) {
	if JSONMode() {
		outputJSON(map[string]any{"ok": true, "message": msg})
		return
	}
	fmt.Println(msg)
}

// ResultWithConnection is Result plus the service's connection string: on its
// own line in text mode, a "connectionString" key in JSON mode. An empty
// connection string is left out.
func ResultWithConnection(msg, connectionString string) {
	if JSONMode() {
		doc := map[string]any{"ok": true, "message": msg}
		if connectionString != "" {
			doc["connectionString"] = connectionString
		}
		outputJSON(doc)
		return
	}
	fmt.Println(msg)
	if connectionString != "" {
		fmt.Printf("Connection string: %s\n", connectionString)
	}
}

func Progress(format string, args ...any) {
	if JSONMode() {
		return
	}
	fmt.Printf(format, args...)
}

func JSON(obj any) {
	outputJSON(obj)
}

func Error(msg string) {
	if JSONMode() {
		outputJSON(map[string]string{"error": msg})
	} else {
		_, _ = fmt.Fprintln(os.Stderr, msg)
	}
}

func outputJSON(obj any) {
	jsonString, err := json.MarshalIndent(obj, "", "\t")
	if err != nil {
		fmt.Println("{ \"error\": \"Error marshalling JSON\" }")
		return
	}
	fmt.Println(string(jsonString))
}

