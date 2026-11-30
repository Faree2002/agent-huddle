//go:build windows

package main

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// osVersion is the real Windows version (RtlGetVersion is not affected by compatibility shims).
func osVersion() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("Windows %d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}
