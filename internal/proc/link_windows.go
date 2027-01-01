//go:build windows

package proc

import "golang.org/x/sys/windows"

// OpenLink opens a link with the program registered for it. It fails when there is none.
func OpenLink(link string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}
