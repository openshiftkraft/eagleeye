// Package templates embeds the workflow and promotion flow templates apps start from
// (.eagleeye/app.yaml), applied to eagleeye-system with label eagleeye.io/template=true.
package templates

import "embed"

//go:embed *.yaml
var FS embed.FS

const Label = "eagleeye.io/template"
