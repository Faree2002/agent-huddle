//go:build !windows

package nanobanana

import "github.com/Faree2002/agent-huddle/internal/tasks"

// Tasks exist only in the Windows app: elsewhere a key is never kept unencrypted.
func seal([]byte) ([]byte, error) {
	return nil, tasks.UserError("la clave de Google solo se puede guardar en Windows")
}

func unseal([]byte) ([]byte, error) { return seal(nil) }
