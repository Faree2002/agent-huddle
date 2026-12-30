//go:build windows

package main

import (
	"errors"
	"flag"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/server"
	"github.com/Faree2002/agent-huddle/internal/store"
)

// appRestore is a restore asked for in Ajustes. The database can only be replaced once the server
// closed it, so the app quits, restores the copy while quitting and starts itself again.
type appRestore struct {
	mu   sync.Mutex
	path string
}

// request keeps the copy to restore and quits the app shortly after, so the UI gets its answer.
func (a *appRestore) request(path string, quit func()) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.path != "" {
		return errors.New("ya se está restaurando una copia")
	}
	a.path = path
	time.AfterFunc(300*time.Millisecond, quit)
	return nil
}

func (a *appRestore) pending() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.path
}

// restoreOnExit replaces the database, only if the server really stopped (it had it open).
func restoreOnExit(cfg *config.Config, src string, stopped bool) error {
	if !stopped {
		return errors.New("la base seguía en uso")
	}
	if err := checkUpdateState(cfg); err != nil {
		return err
	}
	_, err := store.Restore(src, cfg.DBPath(), cfg.BackupDir())
	return err
}

// appFlags are the options of "huddle app". The last three are only used by the app to start
// itself again after a restore.
type appFlags struct {
	port          int
	lan           bool
	waitPID       int
	restored      string
	restoreFailed string
}

func parseAppFlags(args []string) (appFlags, error) {
	var f appFlags
	fsg := flag.NewFlagSet("app", flag.ContinueOnError)
	fsg.IntVar(&f.port, "port", 0, "puerto (por defecto 7357 o config.json)")
	fsg.BoolVar(&f.lan, "lan", false, "permitir acceso desde el celular en la red local (pide código)")
	fsg.IntVar(&f.waitPID, "wait-pid", 0, "interno: esperar a que termine ese proceso")
	fsg.StringVar(&f.restored, "restored", "", "interno: copia que se restauró")
	fsg.StringVar(&f.restoreFailed, "restore-failed", "", "interno: por qué no se pudo restaurar")
	err := fsg.Parse(args)
	return f, err
}

// relaunchArgs starts the app again the way the user had it, once this process ends.
func (f appFlags) relaunchArgs(pid int, name string, failed error) []string {
	args := []string{"app"}
	if f.port != 0 {
		args = append(args, "--port", strconv.Itoa(f.port))
	}
	if f.lan {
		args = append(args, "--lan")
	}
	args = append(args, "--wait-pid", strconv.Itoa(pid), "--restored", name)
	if failed != nil {
		args = append(args, "--restore-failed", failed.Error())
	}
	return args
}

func (f appFlags) restoreNote() *server.RestoreNote {
	if f.restored == "" {
		return nil
	}
	return &server.RestoreNote{Name: f.restored, Error: f.restoreFailed}
}

// waitForExit waits until the process ended, so its single-instance names are free.
func waitForExit(pid int, timeout time.Duration) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // already gone
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
}

// relaunchApp starts this same program again.
func relaunchApp(args []string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return launchFn(self, args...)
}
