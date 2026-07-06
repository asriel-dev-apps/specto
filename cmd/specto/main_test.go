package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestVersionFlagPrintsBuildVersion(t *testing.T) {
	oldVersion := version
	version = "v9.9.9-test"
	t.Cleanup(func() { version = oldVersion })

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = oldStdout }()
	err = run([]string{"--version"})
	if closeErr := w.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	os.Stdout = oldStdout
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "v9.9.9-test" {
		t.Fatalf("version output=%q", string(out))
	}
}
