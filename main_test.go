package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestMain_Filename runs the CLI end to end with a command that needs no
// network, and an empty config file so the user's own config is never read.
func TestMain_Filename(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "scrape.yaml")
	if err := os.WriteFile(configPath, nil, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	originalArgs := os.Args
	t.Cleanup(func() { os.Args = originalArgs })
	os.Args = []string{"scrape", "--config", configPath, "filename", "--source", "signal", "-u", "http://127.0.0.1/blog/sample-post/"}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	originalStdout := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()

	main()

	_ = w.Close()
	os.Stdout = originalStdout
	out := <-done
	_ = r.Close()

	if out != "sample-post\n" {
		t.Errorf("expected %q, got %q", "sample-post\n", out)
	}
}
