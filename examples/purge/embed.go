// Package prompts bundles the editable DeepSeek templates shipped with hiro.
package prompts

import "embed"

//go:embed *.md
var Templates embed.FS
