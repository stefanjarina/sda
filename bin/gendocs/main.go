package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra/doc"
	"github.com/stefanjarina/sda/cmd"
)

func main() {
	// Parse command-line flags
	outputDir := flag.String("output", "docs", "Output directory for generated documentation")
	flag.Parse()

	// Get root command from main application
	rootCmd := cmd.GetRootCommand()
	// docs/ is committed: no "Auto generated ... on <date>" footer, so
	// regenerating unchanged commands changes no file. (Man page headers keep
	// the month; set SOURCE_DATE_EPOCH to pin it.)
	rootCmd.DisableAutoGenTag = true
	// cobra adds the `completion` command on Execute; add it now so its
	// pages (bash, zsh, fish, powershell setup) are generated too.
	rootCmd.InitDefaultCompletionCmd()

	// Create docs directory
	if err := os.MkdirAll(*outputDir, 0755); err != nil {
		fmt.Printf("Error creating docs directory: %v\n", err)
		os.Exit(1)
	}

	// Generate markdown docs
	markdownDir := filepath.Join(*outputDir, "cli")
	if err := os.MkdirAll(markdownDir, 0755); err != nil {
		fmt.Printf("Error creating markdown directory: %v\n", err)
		os.Exit(1)
	}
	removeStale(markdownDir, "*.md")
	if err := doc.GenMarkdownTree(rootCmd, markdownDir); err != nil {
		fmt.Printf("Error generating markdown: %v\n", err)
		os.Exit(1)
	}

	// Generate man pages
	manDir := filepath.Join(*outputDir, "man")
	if err := os.MkdirAll(manDir, 0755); err != nil {
		fmt.Printf("Error creating man directory: %v\n", err)
		os.Exit(1)
	}
	header := &doc.GenManHeader{
		Title:   "SDA",
		Section: "1",
	}
	removeStale(manDir, "*.1")
	if err := doc.GenManTree(rootCmd, header, manDir); err != nil {
		fmt.Printf("Error generating man pages: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("✓ Documentation generated successfully")
	fmt.Printf("  - CLI reference: %s\n", markdownDir)
	fmt.Printf("  - Man pages: %s\n", manDir)
}

// removeStale deletes previously generated pages, so a removed command does
// not leave its page behind.
func removeStale(dir, pattern string) {
	matches, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, m := range matches {
		_ = os.Remove(m)
	}
}
