package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const figuresPageHTML = `<html><head><script>var d = "Expense Ratio 9.99%";</script></head><body>
<div><span>Expense Ratio</span> <span>0.03%</span></div>
<div><span>Effective Duration, Option-Adjusted</span> <span>5.80 yrs</span></div>
</body></html>`

// saveFiguresOpts restores figuresOpts at the end of the test.
func saveFiguresOpts(t *testing.T) {
	t.Helper()
	original := figuresOpts
	t.Cleanup(func() { figuresOpts = original })
}

// writeFiguresPage writes figuresPageHTML to a file and returns its path.
func writeFiguresPage(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "page.html")
	if err := os.WriteFile(path, []byte(figuresPageHTML), 0o600); err != nil {
		t.Fatalf("write page: %v", err)
	}
	return path
}

func TestValidateFiguresOptions(t *testing.T) {
	tests := []struct {
		name        string
		opts        figuresOptions
		errContains string
	}{
		{name: "url only", opts: figuresOptions{url: "https://example.com/"}},
		{name: "file only", opts: figuresOptions{file: "page.html"}},
		{name: "file with labels", opts: figuresOptions{file: "page.html", labels: []string{"a, b"}}},
		{name: "neither", opts: figuresOptions{}, errContains: "one of url or file is required"},
		{name: "labels only", opts: figuresOptions{labels: []string{"Expense Ratio"}}, errContains: "one of url or file is required"},
		{name: "both", opts: figuresOptions{url: "https://example.com/", file: "page.html"}, errContains: "only one of url or file is allowed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFiguresOpts(t)
			figuresOpts = tt.opts

			err := validateFiguresOptions(&cobra.Command{}, []string{})

			if tt.errContains == "" {
				if err != nil {
					t.Errorf("expected no error, got: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.errContains)
			}
			if !strings.Contains(err.Error(), tt.errContains) {
				t.Errorf("expected error containing %q, got: %v", tt.errContains, err)
			}
		})
	}
}

func TestExecuteRoot_Figures(t *testing.T) {
	saveFiguresOpts(t)
	path := writeFiguresPage(t)

	var userAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userAgent = r.Header.Get("User-Agent")
		_, _ = io.WriteString(w, figuresPageHTML)
	}))
	t.Cleanup(server.Close)

	tests := []struct {
		name     string
		args     []string
		expected string
	}{
		{
			name: "file with labels",
			args: []string{"figures", "-f", path, "-l", "expense ratio", "--label", "Effective Duration, Option-Adjusted"},
			expected: "Expense Ratio 0.03% Effective Duration, Option-Adjusted 5.80 yrs\n" +
				"Effective Duration, Option-Adjusted 5.80 yrs\n",
		},
		{
			name:     "url with label",
			args:     []string{"figures", "--url", server.URL, "-l", "Weighted Avg Maturity"},
			expected: "Weighted Avg Maturity: not on the page\n",
		},
		{
			name: "default labels",
			args: []string{"figures", "--file", path},
			expected: "NAV as of: not on the page\n" +
				"30 Day SEC Yield: not on the page\n" +
				"Average Yield to Maturity: not on the page\n" +
				"Expense Ratio 0.03% Effective Duration, Option-Adjusted 5.80 yrs\n" +
				"Effective Duration, Option-Adjusted 5.80 yrs\n" +
				"Weighted Avg Maturity: not on the page\n" +
				"Number of Holdings: not on the page\n" +
				"12m Trailing Yield: not on the page\n" +
				"Total Net Assets: not on the page\n" +
				"Inception Date: not on the page\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := executeRoot(t, tt.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, out)
			}
		})
	}

	if userAgent != "Mozilla/5.0" {
		t.Errorf("expected User-Agent %q, got %q", "Mozilla/5.0", userAgent)
	}
}

// TestExecuteRoot_FiguresLabelsResetBetweenRuns checks that labels of one
// run do not leak into the next, which would hide the default labels.
func TestExecuteRoot_FiguresLabelsResetBetweenRuns(t *testing.T) {
	saveFiguresOpts(t)
	path := writeFiguresPage(t)

	if _, err := executeRoot(t, "figures", "-f", path, "-l", "Expense Ratio"); err != nil {
		t.Fatalf("first run: unexpected error: %v", err)
	}
	resetFlags(t, rootCmd)
	out, err := executeRoot(t, "figures", "-f", path)
	if err != nil {
		t.Fatalf("second run: unexpected error: %v", err)
	}
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 10 {
		t.Errorf("expected 10 lines for default labels, got %d: %q", len(lines), out)
	}
}

func TestExecuteRoot_FiguresErrors(t *testing.T) {
	saveFiguresOpts(t)
	path := writeFiguresPage(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	t.Cleanup(server.Close)

	tests := []struct {
		name        string
		args        []string
		errContains string
	}{
		{name: "no source", args: []string{"figures"}, errContains: "one of url or file is required"},
		{name: "both sources", args: []string{"figures", "-u", server.URL, "-f", path}, errContains: "only one of url or file is allowed"},
		{name: "missing file", args: []string{"figures", "-f", filepath.Join(t.TempDir(), "missing.html")}, errContains: "error reading page"},
		{name: "non-OK status", args: []string{"figures", "-u", server.URL}, errContains: "error fetching page"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := executeRoot(t, tt.args...)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil (output %q)", tt.errContains, out)
			}
			if !strings.Contains(err.Error(), tt.errContains) {
				t.Errorf("expected error containing %q, got: %v", tt.errContains, err)
			}
			if out != "" {
				t.Errorf("expected no output, got: %q", out)
			}
		})
	}
}

func TestPrintFigures_WriteError(t *testing.T) {
	saveFiguresOpts(t)
	figuresOpts = figuresOptions{file: writeFiguresPage(t)}

	err := withClosedStdout(t, func() error { return printFigures(&cobra.Command{}, nil) })
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "error writing output") {
		t.Errorf("expected error writing output, got: %v", err)
	}
}
