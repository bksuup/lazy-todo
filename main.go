package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

func main() {
	dbPath := flag.String("db", os.Getenv("TODO_DB"), "database file (env TODO_DB, default <user config dir>/todo/todo.db)")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "A personal todo list for the terminal (interactive; press ? for keys)\n\nUsage: todo [--db file]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*dbPath); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(path string) error {
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		path = filepath.Join(dir, "todo", "todo.db")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	s, err := Open(path)
	if err != nil {
		return err
	}
	defer s.Close()
	_, err = tea.NewProgram(newModel(s)).Run()
	return err
}
