// Command export-plugins prints the Teams, Skills and Connectors catalogs as JSON for scripts/sync-plugins-catalog.mjs.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"lykeion/server/internal/plugins"
)

func main() {
	e, err := plugins.ExportAll()
	if err != nil {
		fmt.Fprintln(os.Stderr, "export-plugins:", err)
		os.Exit(1)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(e); err != nil {
		fmt.Fprintln(os.Stderr, "export-plugins:", err)
		os.Exit(1)
	}
}
