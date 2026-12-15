// Command flexibuckets is the v2 FlexiBuckets server: API, share pages and the
// embedded web UI in one binary. Work in progress; see docs/v2-plan.md.
package main

import (
	"fmt"
	"os"
)

var version = "2.0.0-dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	fmt.Fprintln(os.Stderr, "flexibuckets v2 server is not implemented yet (Phase 1).")
	os.Exit(1)
}
