package main

import (
	"errors"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/install"
)

// hooksFromUI registers or removes the hooks of one provider, which the user picked in Ajustes →
// Proveedores. Without apply it changes nothing and returns what would change.
func hooksFromUI(env doctorEnv, provider string, remove, apply bool) (string, error) {
	t, ok := install.TargetFor(provider)
	if !ok {
		return "", errors.New("proveedor desconocido")
	}
	path, err := t.Path()
	if err != nil {
		return "", err
	}
	var res *install.Result
	if remove {
		res, err = t.Uninstall(path, !apply)
	} else {
		if env.hookExe == "" || !fileExists(env.hookExe) {
			return "", errors.New("no se encontró el programa instalado: reinstalá Agent Huddle")
		}
		res, err = t.Install(path, env.hookExe, nil, !apply)
	}
	if err != nil {
		return "", err
	}
	out := "Archivo: " + path + "\n" + strings.TrimSpace(res.DescribeChanges())
	if res.BackupPath != "" {
		out += "\nCopia de seguridad: " + res.BackupPath
	}
	return out, nil
}
