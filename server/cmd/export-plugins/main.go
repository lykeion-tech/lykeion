// Command export-plugins prints the Teams, Skills and Connectors catalogs as JSON for scripts/sync-plugins-catalog.mjs.
// With -smoke it instead runs the release check against every oauth and key endpoint and exits 1 when one fails.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"lykeion/server/internal/connectors"
	"lykeion/server/internal/plugins"
)

func main() {
	smoke := flag.Bool("smoke", false, "check every oauth and key endpoint instead of exporting")
	flag.Parse()
	if *smoke {
		apps, err := plugins.Managed()
		if err != nil {
			fmt.Fprintln(os.Stderr, "export-plugins:", err)
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if failed := plugins.Smoke(ctx, connectors.Guarded(), os.Stdout, apps, plugins.SmokeTenant()); len(failed) > 0 {
			fmt.Fprintln(os.Stderr, "export-plugins: failed:", failed)
			os.Exit(1)
		}
		return
	}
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
