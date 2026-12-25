// SPDX-License-Identifier: Apache-2.0

// Command mira is the mira engine with no embedded course.
package main

import "github.com/mirastacklabs-ai/mira-lab-core/app"

// Build metadata, injected with -ldflags "-X main.version=... -X main.commit=... -X main.date=...".
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	app.Main(app.Options{Build: app.Build{Version: version, Commit: commit, Date: date}})
}
