//go:build !unix

package planmode

import "os"

// Non-Unix files inherit the trusted agent directory's access policy. Use
// exclusive temporary files and rename without opening an existing target.
const planReadFlags = 0

func privatePlanPath(os.FileInfo) bool { return true }
