// Command pvmss-checklist generates the parity checklist report.
package main

import (
	"flag"
	"fmt"
	"os"
	"pvmss/server/internal/checklist"
)

func main() {
	repoRoot := flag.String("repo-root", ".", "path to the pvmss repository root")

	flag.Parse()

	if err := checklist.Generate(os.Stdout, *repoRoot); err != nil {
		fmt.Fprintf(os.Stderr, "pvmss-checklist: %v\n", err)
		os.Exit(1)
	}
}
