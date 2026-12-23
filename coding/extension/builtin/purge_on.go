//go:build !pig_strip_purge

package builtin

import (
	"github.com/Pi-in-Go/PiG/coding/extension/builtin/purge"
	"github.com/Pi-in-Go/PiG/internal/pigstrip"
)

// PurgeSettings supplies the user settings of the built-in purge extension.
type PurgeSettings = purge.Settings

func purgeEntries(options Options) []Extension {
	if options.DisablePurge || pigstrip.Has(pigstrip.ListExtensions, "purge") {
		return nil
	}
	return []Extension{{Name: "purge", Replaceable: true, Factory: purge.Factory(options.Purge)}}
}
