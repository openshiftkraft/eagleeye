// Package fixtures embeds the stub data so binaries and tests share one copy.
package fixtures

import "embed"

//go:embed *.yaml
var FS embed.FS

// Workflows maps each workflow definition to its file.
var Workflows = map[string]string{
	"lw-sdlc-opencode": "workflow-lw-sdlc-opencode.yaml",
	"lw-sdlc-mixed":    "workflow-lw-sdlc-mixed.yaml",
}

// Variants lists the stub variants, one file each.
var Variants = []string{
	"full-manual", "full-auto", "waiting-approval", "already-current",
	"renovate-owned", "policy-failure", "no-impact", "mixed-engines", "promotion",
}
