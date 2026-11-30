//go:build !windows

package main

import "errors"

func startInstaller(path string, reopen bool) error {
	return errors.New("la instalación automática solo está disponible en Windows")
}
