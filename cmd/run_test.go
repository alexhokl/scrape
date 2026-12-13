package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// signalArticleHTML is a minimal page in the layout of the Signal blog, whose
// scraper is built on siteConfig and accepts any host.
const signalArticleHTML = `<html><head><title>t</title></head><body>
<div class="blog-post-header"><h1>Sample Post</h1></div>
<div class="blog-post-content"><div class="column">
<p>Hello <strong>world</strong>.</p>
</div></div>
</body></html>`

const signalIndexHTML = `<html><body>
<div class="columns"><h3><a href="/blog/first/">First Post</a></h3></div>
<div class="columns"><h3><a href="/blog/second/">Second Post</a></h3></div>
</body></html>`

// newSignalServer serves the article at /blog/sample-post/ and the index at
// /; every other path is a 404.
func newSignalServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/blog/sample-post/":
			_, _ = io.WriteString(w, signalArticleHTML)
		case "/":
			_, _ = io.WriteString(w, signalIndexHTML)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// captureStdout runs fn with os.Stdout redirected to a pipe and returns what
// was written.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	original := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = original }()

	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()

	runErr := fn()
	_ = w.Close()
	out := <-done
	_ = r.Close()
	return out, runErr
}

// withClosedStdout runs fn with os.Stdout set to a closed file, so every
// write to it fails.
func withClosedStdout(t *testing.T, fn func() error) error {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	_ = f.Close()
	original := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = original }()
	return fn()
}

// resetFlags restores every flag of the command tree to its default value
// and clears its Changed state, as cobra keeps both between executions.
func resetFlags(t *testing.T, c *cobra.Command) {
	t.Helper()
	reset := func(f *pflag.Flag) {
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			if err := sv.Replace(nil); err != nil {
				t.Errorf("reset flag %s: %v", f.Name, err)
			}
		} else if err := f.Value.Set(f.DefValue); err != nil {
			t.Errorf("reset flag %s: %v", f.Name, err)
		}
		f.Changed = false
	}
	c.Flags().VisitAll(reset)
	c.PersistentFlags().VisitAll(reset)
	for _, sub := range c.Commands() {
		resetFlags(t, sub)
	}
}

// executeRoot runs the real command tree with args plus --config pointing at
// an empty file, so the user's own config is never read. It captures stdout
// and restores flags and options afterwards.
func executeRoot(t *testing.T, args ...string) (string, error) {
	t.Helper()
	saveCmdState(t)

	configPath := filepath.Join(t.TempDir(), "scrape.yaml")
	if err := os.WriteFile(configPath, nil, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	rootCmd.SetArgs(append([]string{"--config", configPath}, args...))
	rootCmd.SetOut(io.Discard)
	rootCmd.SetErr(io.Discard)
	t.Cleanup(func() {
		rootCmd.SetArgs(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		resetFlags(t, rootCmd)
	})

	return captureStdout(t, rootCmd.Execute)
}

// saveCmdState restores the package-level option variables at the end of
// the test.
func saveCmdState(t *testing.T) {
	t.Helper()
	origArticle, origLinks, origTitle, origFilename, origCfg := articleOpts, linksOpts, titleOpts, filenameOpts, cfgFile
	t.Cleanup(func() {
		articleOpts, linksOpts, titleOpts, filenameOpts, cfgFile = origArticle, origLinks, origTitle, origFilename, origCfg
	})
}

func TestExecuteRoot_Commands(t *testing.T) {
	server := newSignalServer(t)
	articleURL := server.URL + "/blog/sample-post/"

	tests := []struct {
		name     string
		args     []string
		expected []string
	}{
		{
			name:     "article",
			args:     []string{"article", "--source", "signal", "-u", articleURL},
			expected: []string{"# Sample Post\n\n", "Hello **world**."},
		},
		{
			name:     "title",
			args:     []string{"title", "--source", "signal", "--url", articleURL},
			expected: []string{"Sample Post\n"},
		},
		{
			name:     "filename",
			args:     []string{"filename", "--source", "signal", "-u", articleURL},
			expected: []string{"sample-post\n"},
		},
		{
			name: "links",
			args: []string{"links", "--source", "signal", "-u", server.URL + "/"},
			expected: []string{
				"[First Post](" + server.URL + "/blog/first/)\n",
				"[Second Post](" + server.URL + "/blog/second/)\n",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := executeRoot(t, tt.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, expected := range tt.expected {
				if !strings.Contains(out, expected) {
					t.Errorf("expected %q in output, got: %q", expected, out)
				}
			}
		})
	}
}

func TestExecuteRoot_LinksOutputLines(t *testing.T) {
	server := newSignalServer(t)

	out, err := executeRoot(t, "links", "--source", "signal", "-u", server.URL+"/")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	sort.Strings(lines)
	expected := []string{
		"[First Post](" + server.URL + "/blog/first/)",
		"[Second Post](" + server.URL + "/blog/second/)",
	}
	if strings.Join(lines, "\n") != strings.Join(expected, "\n") {
		t.Errorf("expected lines %q, got %q", expected, lines)
	}
}

func TestExecuteRoot_Errors(t *testing.T) {
	server := newSignalServer(t)
	missingURL := server.URL + "/blog/missing/"

	tests := []struct {
		name        string
		args        []string
		errContains string
	}{
		{
			// PersistentPreRunE runs before cobra checks required flags, so
			// the validation error comes first.
			name:        "article missing flags",
			args:        []string{"article"},
			errContains: "invalid source: ",
		},
		{
			name:        "article invalid source",
			args:        []string{"article", "--source", "unknown", "-u", missingURL},
			errContains: "invalid source: unknown",
		},
		{
			name:        "article invalid format",
			args:        []string{"article", "--format", "html", "--source", "signal", "-u", missingURL},
			errContains: "invalid format: html",
		},
		{
			name:        "article not found",
			args:        []string{"article", "--source", "signal", "-u", missingURL},
			errContains: "error scraping article",
		},
		{
			name:        "title not found",
			args:        []string{"title", "--source", "signal", "-u", missingURL},
			errContains: "error scraping title of article",
		},
		{
			name:        "links not found",
			args:        []string{"links", "--source", "signal", "-u", missingURL},
			errContains: "error scraping links",
		},
		{
			name:        "links source without link scraper",
			args:        []string{"links", "--source", "wikipedia", "-u", missingURL},
			errContains: "invalid source: wikipedia",
		},
		{
			name:        "filename invalid source",
			args:        []string{"filename", "--source", "Signal", "-u", missingURL},
			errContains: "invalid source: Signal",
		},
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

// TestExecuteRoot_FlagsResetBetweenRuns checks that a flag set in one run
// does not leak into the next, which would hide a missing required flag.
func TestExecuteRoot_FlagsResetBetweenRuns(t *testing.T) {
	if _, err := executeRoot(t, "filename", "--source", "signal", "-u", "http://127.0.0.1/blog/a/"); err != nil {
		t.Fatalf("first run: unexpected error: %v", err)
	}
	resetFlags(t, rootCmd)
	_, err := executeRoot(t, "filename")
	if err == nil || !strings.Contains(err.Error(), "invalid source: ") {
		t.Errorf("expected missing source error on second run, got: %v", err)
	}
}

func TestExecute_Success(t *testing.T) {
	saveCmdState(t)
	configPath := filepath.Join(t.TempDir(), "scrape.yaml")
	if err := os.WriteFile(configPath, nil, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	rootCmd.SetArgs([]string{"--config", configPath, "filename", "--source", "signal", "-u", "http://127.0.0.1/blog/post.html"})
	t.Cleanup(func() {
		rootCmd.SetArgs(nil)
		resetFlags(t, rootCmd)
	})

	out, err := captureStdout(t, func() error {
		Execute()
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "post\n" {
		t.Errorf("expected %q, got %q", "post\n", out)
	}
}

func TestRunFunctions_UnsupportedSource(t *testing.T) {
	saveCmdState(t)
	articleOpts = articleOptions{format: "markdown", source: "unknown", url: "http://127.0.0.1/"}
	linksOpts = linksOptions{source: "unknown", url: "http://127.0.0.1/"}
	titleOpts = titleOptions{source: "unknown", url: "http://127.0.0.1/"}
	filenameOpts = filenameOptions{source: "unknown", url: "http://127.0.0.1/"}

	tests := []struct {
		name string
		run  func(*cobra.Command, []string) error
	}{
		{name: "article", run: scrapeArticle},
		{name: "links", run: scrapeLinks},
		{name: "title", run: scrapeArticleTitle},
		{name: "filename", run: scrapeArticleFilename},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run(&cobra.Command{}, nil)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), "error creating scraper") {
				t.Errorf("expected error creating scraper, got: %v", err)
			}
		})
	}
}

func TestScrapeArticleFilename_ScraperError(t *testing.T) {
	saveCmdState(t)
	// The Medium scraper derives the filename from the feed item title, so
	// a feed URL it cannot map fails before any request is made.
	filenameOpts = filenameOptions{source: "medium", url: "://bad"}

	err := scrapeArticleFilename(&cobra.Command{}, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "error scraping filename of article") {
		t.Errorf("expected error scraping filename of article, got: %v", err)
	}
}

func TestRunFunctions_WriteError(t *testing.T) {
	server := newSignalServer(t)
	articleURL := server.URL + "/blog/sample-post/"

	saveCmdState(t)
	articleOpts = articleOptions{format: "markdown", source: "signal", url: articleURL}
	linksOpts = linksOptions{source: "signal", url: server.URL + "/"}
	titleOpts = titleOptions{source: "signal", url: articleURL}
	filenameOpts = filenameOptions{source: "signal", url: articleURL}

	tests := []struct {
		name string
		run  func(*cobra.Command, []string) error
	}{
		{name: "article", run: scrapeArticle},
		{name: "links", run: scrapeLinks},
		{name: "title", run: scrapeArticleTitle},
		{name: "filename", run: scrapeArticleFilename},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := withClosedStdout(t, func() error { return tt.run(&cobra.Command{}, nil) })
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), "error writing output") {
				t.Errorf("expected error writing output, got: %v", err)
			}
		})
	}
}
