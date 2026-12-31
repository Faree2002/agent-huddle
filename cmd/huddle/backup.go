package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/store"
)

// runBackup is `huddle backup`: a consistent copy of the database in backups\ (or --dir). It
// reads through a read-only connection, so it works while Agent Huddle is open.
func runBackup(args []string) error {
	fsg := flag.NewFlagSet("backup", flag.ContinueOnError)
	dir := fsg.String("dir", "", "carpeta donde dejar la copia (por defecto, backups en la carpeta de datos)")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfg.DBPath()); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no hay base de datos todavía en %s", cfg.DBPath())
	}
	d := *dir
	if d == "" {
		d = cfg.BackupDir()
	}
	p, err := store.BackupFile(cfg.DBPath(), d)
	if err != nil {
		return err
	}
	fmt.Println("Copia de seguridad guardada en:", p)
	fmt.Println("Para volver a ella: cerrá Agent Huddle y ejecutá:", cmdName, "restore", quoteArg(p))
	return nil
}

func quoteArg(s string) string { return `"` + s + `"` }

// serverRunning reports whether something listens on Agent Huddle's port: our server (it has the
// database open) or another program; in both cases restoring is not safe to do now.
func serverRunning(port int) bool {
	if healthy(port) {
		return true
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return true
	}
	ln.Close()
	return false
}

// runRestore is `huddle restore <archivo> [--yes]`.
func runRestore(args []string) error {
	fsg := flag.NewFlagSet("restore", flag.ContinueOnError)
	yes := fsg.Bool("yes", false, "no preguntar")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	rest := fsg.Args()
	if len(rest) > 0 { // flags after the file name: huddle restore copia.db --yes
		file := rest[0]
		if err := fsg.Parse(rest[1:]); err != nil {
			return err
		}
		rest = append([]string{file}, fsg.Args()...)
	}
	if len(rest) != 1 {
		return errors.New("uso: huddle restore [--yes] <archivo.db> (por ejemplo, una copia de la carpeta backups)")
	}
	src := rest[0]
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if serverRunning(cfg.Port) {
		//lint:ignore ST1005 the message starts with the product name and is shown to the user as is
		return fmt.Errorf("Agent Huddle está abierto (o algo usa el puerto %d): cerrá Agent Huddle con «Salir» en la bandeja y volvé a intentarlo", cfg.Port)
	}
	if err := checkUpdateState(cfg); err != nil {
		return err
	}
	fmt.Println("Base actual:", cfg.DBPath())
	fmt.Println("Se reemplaza por:", src)
	fmt.Println("Antes se guarda una copia de la base actual en", cfg.BackupDir())
	if !*yes && !ask("¿Restaurar?", false) {
		fmt.Println("No se modificó nada.")
		return nil
	}
	res, err := store.Restore(src, cfg.DBPath(), cfg.BackupDir())
	if err != nil {
		return err
	}
	if res.Backup != "" {
		fmt.Println("Copia de la base anterior:", res.Backup)
	}
	if res.SchemaVersion < store.SchemaVersion {
		fmt.Printf("La copia usa el esquema %d; se actualiza (con copia previa) al abrir Agent Huddle.\n", res.SchemaVersion)
	}
	fmt.Println("Listo. Abrí Agent Huddle para ver el historial restaurado.")
	return nil
}
