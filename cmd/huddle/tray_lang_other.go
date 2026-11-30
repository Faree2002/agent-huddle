//go:build !windows

//lint:file-ignore U1000 only the Windows tray calls systemUILanguage; this is the stub for other systems

package main

import "os"

// systemUILanguage reads the POSIX locale ("en_US.UTF-8"). There is no tray outside Windows; this
// keeps the shared tray texts buildable and testable everywhere.
func systemUILanguage() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}
