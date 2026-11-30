//go:build !windows

package main

// webview2Check is nil outside Windows: the interface there is the browser, not WebView2.
var webview2Check func() error
