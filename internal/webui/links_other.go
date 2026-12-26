//go:build !unix && !windows

package webui

import "os"

func singleLink(string, os.FileInfo) bool { return false }
