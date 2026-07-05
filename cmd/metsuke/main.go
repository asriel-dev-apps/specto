package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/asriel-dev-apps/metsuke/internal/ghx"
	"github.com/asriel-dev-apps/metsuke/internal/gitx"
	"github.com/asriel-dev-apps/metsuke/internal/inventory"
	"github.com/asriel-dev-apps/metsuke/internal/store"
	"github.com/asriel-dev-apps/metsuke/internal/ui"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	db, err := store.OpenDefault()
	if err != nil {
		return err
	}
	defer db.Close()

	if len(args) > 0 && args[0] == "repo" {
		return runRepo(context.Background(), db, args[1:])
	}
	if len(args) > 0 {
		return fmt.Errorf("unknown command %q", args[0])
	}

	app := ui.New(db, inventory.New(db, gitx.Client{}, ghx.New()), gitx.Client{}, ghx.New())
	_, err = tea.NewProgram(app).Run()
	return err
}

func runRepo(ctx context.Context, db *store.DB, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: metsuke repo add <path> | list | remove <path>")
	}

	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("repo add", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: metsuke repo add <path>")
		}
		p, err := filepath.Abs(fs.Arg(0))
		if err != nil {
			return err
		}
		owner, name := gitx.RemoteGitHub(p)
		_, err = db.UpsertRepo(ctx, p, owner, name)
		return err
	case "list":
		fs := flag.NewFlagSet("repo list", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New("usage: metsuke repo list")
		}
		repos, err := db.ListRepos(ctx)
		if err != nil {
			return err
		}
		for _, repo := range repos {
			fmt.Println(repo.Path)
		}
		return nil
	case "remove":
		fs := flag.NewFlagSet("repo remove", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: metsuke repo remove <path>")
		}
		p, err := filepath.Abs(fs.Arg(0))
		if err != nil {
			return err
		}
		return db.RemoveRepo(ctx, p)
	default:
		return fmt.Errorf("unknown repo command %q", args[0])
	}
}
