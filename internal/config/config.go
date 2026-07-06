package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/asriel-dev-apps/specto/internal/annotate"
)

const defaultTheme = "dark"

type Config struct {
	Theme         string
	AnnotateModel string
	Keys          Keymap
}

type Keymap struct {
	Quit       string
	Refresh    string
	Open       string
	Snooze     string
	Annotate   string
	Comment    string
	Review     string
	Merge      string
	Feedback   string
	SideBySide string
}

type fileConfig struct {
	Theme         string            `toml:"theme"`
	AnnotateModel string            `toml:"annotate_model"`
	Keys          map[string]string `toml:"keys"`
}

var allowedKeys = map[string]func(*Keymap, string){
	"quit":         func(k *Keymap, v string) { k.Quit = v },
	"refresh":      func(k *Keymap, v string) { k.Refresh = v },
	"open":         func(k *Keymap, v string) { k.Open = v },
	"snooze":       func(k *Keymap, v string) { k.Snooze = v },
	"annotate":     func(k *Keymap, v string) { k.Annotate = v },
	"comment":      func(k *Keymap, v string) { k.Comment = v },
	"review":       func(k *Keymap, v string) { k.Review = v },
	"merge":        func(k *Keymap, v string) { k.Merge = v },
	"feedback":     func(k *Keymap, v string) { k.Feedback = v },
	"side_by_side": func(k *Keymap, v string) { k.SideBySide = v },
}

var keyOrder = []string{
	"quit",
	"refresh",
	"open",
	"snooze",
	"annotate",
	"comment",
	"review",
	"merge",
	"feedback",
	"side_by_side",
}

func Defaults() Config {
	return Config{
		Theme:         defaultTheme,
		AnnotateModel: annotate.DefaultModel,
		Keys: Keymap{
			Quit:       "q",
			Refresh:    "r",
			Open:       "enter",
			Snooze:     "s",
			Annotate:   "a",
			Comment:    "c",
			Review:     "R",
			Merge:      "M",
			Feedback:   "F",
			SideBySide: "v",
		},
	}
}

func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".config", "specto", "config.toml")
	}
	return filepath.Join(home, ".config", "specto", "config.toml")
}

func Load(w io.Writer) Config {
	return LoadPath(DefaultPath(), w)
}

func LoadPath(path string, w io.Writer) Config {
	cfg := Defaults()
	var raw fileConfig
	md, err := toml.DecodeFile(path, &raw)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			warnf(w, "specto: config parse warning: %v", err)
		}
		return applyEnv(cfg)
	}
	for _, key := range md.Undecoded() {
		warnf(w, "specto: config warning: unknown key %q ignored", key.String())
	}
	if raw.Theme != "" {
		switch raw.Theme {
		case "dark", "light":
			cfg.Theme = raw.Theme
		default:
			warnf(w, "specto: config warning: unknown theme %q ignored", raw.Theme)
		}
	}
	if raw.AnnotateModel != "" {
		cfg.AnnotateModel = raw.AnnotateModel
	}
	seen := keyValues(cfg.Keys)
	for name := range raw.Keys {
		if _, ok := allowedKeys[name]; !ok {
			warnf(w, "specto: config warning: unknown keys.%s ignored", name)
		}
	}
	for _, name := range keyOrder {
		value, exists := raw.Keys[name]
		if !exists {
			continue
		}
		set, ok := allowedKeys[name]
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if value == "" {
			warnf(w, "specto: config warning: empty keys.%s ignored", name)
			continue
		}
		if owner, exists := seen[value]; exists && owner != name {
			warnf(w, "specto: config warning: duplicate binding %q for keys.%s ignored", value, name)
			continue
		}
		delete(seen, keyValueByName(cfg.Keys, name))
		set(&cfg.Keys, value)
		seen[value] = name
	}
	return applyEnv(cfg)
}

func applyEnv(cfg Config) Config {
	if model := os.Getenv("SPECTO_ANNOTATE_MODEL"); model != "" {
		cfg.AnnotateModel = model
	}
	return cfg
}

func keyValues(k Keymap) map[string]string {
	return map[string]string{
		k.Quit:       "quit",
		k.Refresh:    "refresh",
		k.Open:       "open",
		k.Snooze:     "snooze",
		k.Annotate:   "annotate",
		k.Comment:    "comment",
		k.Review:     "review",
		k.Merge:      "merge",
		k.Feedback:   "feedback",
		k.SideBySide: "side_by_side",
	}
}

func keyValueByName(k Keymap, name string) string {
	switch name {
	case "quit":
		return k.Quit
	case "refresh":
		return k.Refresh
	case "open":
		return k.Open
	case "snooze":
		return k.Snooze
	case "annotate":
		return k.Annotate
	case "comment":
		return k.Comment
	case "review":
		return k.Review
	case "merge":
		return k.Merge
	case "feedback":
		return k.Feedback
	case "side_by_side":
		return k.SideBySide
	default:
		return ""
	}
}

func warnf(w io.Writer, format string, args ...any) {
	if w == nil {
		return
	}
	fmt.Fprintf(w, format+"\n", args...)
}
