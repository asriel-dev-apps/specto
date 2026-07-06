package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeysOverridesMergeAndWarnsUnknownAndDuplicate(t *testing.T) {
	t.Setenv("SPECTO_ANNOTATE_MODEL", "")
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`
[keys]
quit = "x"
refresh = "x"
open = "o"
unknown = "u"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cfg := LoadPath(path, &stderr)
	if cfg.Keys.Quit != "x" {
		t.Fatalf("quit=%q, want x", cfg.Keys.Quit)
	}
	if cfg.Keys.Refresh != "r" {
		t.Fatalf("refresh=%q, want default r after duplicate", cfg.Keys.Refresh)
	}
	if cfg.Keys.Open != "o" {
		t.Fatalf("open=%q, want o", cfg.Keys.Open)
	}
	warnings := stderr.String()
	if !strings.Contains(warnings, "unknown keys.unknown") || !strings.Contains(warnings, "duplicate binding") {
		t.Fatalf("warnings missing unknown/duplicate messages: %q", warnings)
	}
}

func TestThemeLightAndInvalidFallsBackDark(t *testing.T) {
	t.Setenv("SPECTO_ANNOTATE_MODEL", "")
	dir := t.TempDir()
	light := filepath.Join(dir, "light.toml")
	if err := os.WriteFile(light, []byte(`theme = "light"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg := LoadPath(light, nil); cfg.Theme != "light" {
		t.Fatalf("theme=%q, want light", cfg.Theme)
	}
	missingTheme := LoadPath(filepath.Join(dir, "missing.toml"), nil).Theme
	if missingTheme != "dark" {
		t.Fatalf("missing theme=%q, want dark", missingTheme)
	}
	invalid := filepath.Join(dir, "invalid.toml")
	if err := os.WriteFile(invalid, []byte(`theme = "solarized"`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if cfg := LoadPath(invalid, &stderr); cfg.Theme != "dark" {
		t.Fatalf("invalid theme=%q, want dark", cfg.Theme)
	}
	if !strings.Contains(stderr.String(), "unknown theme") {
		t.Fatalf("missing theme warning: %q", stderr.String())
	}
}

func TestMissingFileAndParseErrorUseDefaults(t *testing.T) {
	t.Setenv("SPECTO_ANNOTATE_MODEL", "")
	dir := t.TempDir()
	var stderr bytes.Buffer
	cfg := LoadPath(filepath.Join(dir, "none.toml"), &stderr)
	if cfg.Theme != "dark" || cfg.Keys.SideBySide != "v" || cfg.AnnotateModel == "" {
		t.Fatalf("missing file defaults: %+v", cfg)
	}
	if stderr.Len() != 0 {
		t.Fatalf("missing file warned: %q", stderr.String())
	}
	bad := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(bad, []byte(`theme = [`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg = LoadPath(bad, &stderr)
	if cfg.Theme != "dark" {
		t.Fatalf("parse error theme=%q, want dark", cfg.Theme)
	}
	if !strings.Contains(stderr.String(), "config parse warning") {
		t.Fatalf("missing parse warning: %q", stderr.String())
	}
}

func TestAnnotateModelEnvPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`annotate_model = "from-file"`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPECTO_ANNOTATE_MODEL", "from-env")
	cfg := LoadPath(path, nil)
	if cfg.AnnotateModel != "from-env" {
		t.Fatalf("annotate model=%q, want from-env", cfg.AnnotateModel)
	}
}
