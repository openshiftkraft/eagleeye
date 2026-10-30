// Package fixtures embeds the stub data so binaries and tests share one copy.
package fixtures

import "embed"

//go:embed *.yaml
var FS embed.FS

// Workflow is the file holding the lw-sdlc-opencode workflow definition.
const Workflow = "workflow-lw-sdlc-opencode.yaml"

// Variants lists the stub variants, one file each.
var Variants = []string{
	"full-manual", "full-auto", "waiting-approval", "already-current",
	"renovate-owned", "policy-failure", "no-impact",
}
