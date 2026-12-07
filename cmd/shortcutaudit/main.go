package main

import (
	"os"

	"godesktop/internal/accessibility"
)

func main() {
	os.Exit(accessibility.RunShortcutCLI(os.Args[1:], os.Stdout))
}
