//go:build pig_strip_purge

package builtin

import "github.com/Pi-in-Go/PiG/internal/pigstrip"

func init() { pigstrip.Strip(pigstrip.ListExtensions, "purge") }

// PurgeSettings is unused when purge is compiled out.
type PurgeSettings = any

func purgeEntries(Options) []Extension { return nil }
