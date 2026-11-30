//go:build windows

package main

import (
	"errors"

	"github.com/jchv/go-webview2/webviewloader"
)

// webview2Check reports whether the Microsoft Edge WebView2 Runtime the app window needs is
// installed (the same call the app makes before opening its window).
var webview2Check = func() error {
	v, err := webviewloader.GetInstalledVersion()
	if err == nil && v == "" {
		err = errors.New("WebView2 Runtime no encontrado")
	}
	return err
}
