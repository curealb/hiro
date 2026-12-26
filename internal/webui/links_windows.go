package webui

import (
	"os"

	"golang.org/x/sys/windows"
)

func singleLink(path string, _ os.FileInfo) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var stat windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &stat) == nil && stat.NumberOfLinks == 1
}
