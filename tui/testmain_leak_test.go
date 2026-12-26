// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os"
	"testing"

	"github.com/Pi-in-Go/PiG/internal/testenv"
)

// TestMain fails the package's test run when any test leaks a goroutine.
func TestMain(m *testing.M) {
	if err := testenv.PreferLocalTools(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(testenv.RunWithoutGoroutineLeaks(m))
}
