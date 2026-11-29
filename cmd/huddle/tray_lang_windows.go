//go:build windows

package main

import "golang.org/x/sys/windows"

// systemUILanguage is the user's first Windows display language ("es-AR", "en-US"…).
func systemUILanguage() string {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(langs) == 0 {
		return ""
	}
	return langs[0]
}
