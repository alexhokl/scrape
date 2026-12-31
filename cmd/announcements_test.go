package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const announcementsPrefixJSONP = `cb({"stockInfo":[{"stockId":5678,"code":"00823"}]})`

const announcementsRowsJSON = `[` +
	`{"DATE_TIME":"01/06/2022 16:45","TITLE":"Final Results Announcement for the Year Ended 31 March 2022","FILE_LINK":"/listedco/a.pdf"},` +
	`{"DATE_TIME":"02/04/2022 12:00","TITLE":"Monthly Return","FILE_LINK":"/listedco/c.pdf"}]`

// newAnnouncementsServer serves a stock lookup for 00823 and a search reply holding
// announcementsRowsJSON, and points the command at it.
func newAnnouncementsServer(t *testing.T) {
	t.Helper()
	result, err := json.Marshal(announcementsRowsJSON)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/prefix.do":
			_, _ = io.WriteString(w, announcementsPrefixJSONP)
		case "/search/titleSearchServlet.do":
			_, _ = io.WriteString(w, `{"result":`+string(result)+`,"hasNextRow":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	original := announcementsBaseURL
	announcementsBaseURL = server.URL
	t.Cleanup(func() { announcementsBaseURL = original })
}

// saveAnnouncementsOpts restores announcementsOpts at the end of the test.
func saveAnnouncementsOpts(t *testing.T) {
	t.Helper()
	original := announcementsOpts
	t.Cleanup(func() { announcementsOpts = original })
}

// captureStderr runs fn with os.Stderr redirected to a pipe and returns what
// was written.
func captureStderr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	original := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = original }()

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

func TestValidateAnnouncementsOptions(t *testing.T) {
	valid := announcementsOptions{source: "hkex", code: "00823", fromDate: "20220401", toDate: "20220731"}

	tests := []struct {
		name        string
		modify      func(o *announcementsOptions)
		errContains string
	}{
		{name: "valid", modify: func(*announcementsOptions) {}},
		{name: "valid with title", modify: func(o *announcementsOptions) { o.title = "results" }},
		{name: "empty source", modify: func(o *announcementsOptions) { o.source = "" }, errContains: "invalid source: "},
		{name: "invalid source", modify: func(o *announcementsOptions) { o.source = "sgx" }, errContains: "invalid source: sgx"},
		{name: "case-sensitive source", modify: func(o *announcementsOptions) { o.source = "HKEX" }, errContains: "invalid source: HKEX"},
		{name: "empty code", modify: func(o *announcementsOptions) { o.code = "" }, errContains: "code is required"},
		{name: "empty from", modify: func(o *announcementsOptions) { o.fromDate = "" }, errContains: "invalid from date"},
		{name: "from with dashes", modify: func(o *announcementsOptions) { o.fromDate = "2022-04-01" }, errContains: "invalid from date"},
		{name: "from too short", modify: func(o *announcementsOptions) { o.fromDate = "2022041" }, errContains: "invalid from date"},
		{name: "to too long", modify: func(o *announcementsOptions) { o.toDate = "202207311" }, errContains: "invalid to date"},
		{name: "to with letters", modify: func(o *announcementsOptions) { o.toDate = "2022073a" }, errContains: "invalid to date"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveAnnouncementsOpts(t)
			announcementsOpts = valid
			tt.modify(&announcementsOpts)

			err := validateAnnouncementsOptions(&cobra.Command{}, nil)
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

func TestExecuteRoot_Announcements(t *testing.T) {
	newAnnouncementsServer(t)
	saveAnnouncementsOpts(t)

	out, err := executeRoot(t, "announcements", "--source", "hkex", "--code", "823", "--from", "20220401", "--to", "20220731", "--title", "ANNOUNCEMENT results")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := "01/06/2022 Final Results Announcement for the Year Ended 31 March 2022 https://www1.hkexnews.hk/listedco/a.pdf\n"
	if out != expected {
		t.Errorf("expected %q, got %q", expected, out)
	}
}

func TestExecuteRoot_AnnouncementsWithoutTitle(t *testing.T) {
	newAnnouncementsServer(t)
	saveAnnouncementsOpts(t)

	out, err := executeRoot(t, "announcements", "--source", "hkex", "--code", "00823", "--from", "20220401", "--to", "20220731")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := "01/06/2022 Final Results Announcement for the Year Ended 31 March 2022 https://www1.hkexnews.hk/listedco/a.pdf\n" +
		"02/04/2022 Monthly Return https://www1.hkexnews.hk/listedco/c.pdf\n"
	if out != expected {
		t.Errorf("expected %q, got %q", expected, out)
	}
}

func TestListAnnouncements_NoMatch(t *testing.T) {
	newAnnouncementsServer(t)
	saveAnnouncementsOpts(t)
	announcementsOpts = announcementsOptions{source: "hkex", code: "00823", fromDate: "20220401", toDate: "20220731", title: "interim"}

	var out string
	stderr, err := captureStderr(t, func() error {
		var runErr error
		out, runErr = captureStdout(t, func() error { return listAnnouncements(&cobra.Command{}, nil) })
		return runErr
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "" {
		t.Errorf("expected no stdout, got %q", out)
	}
	if stderr != "No match among 2 announcements.\n" {
		t.Errorf("unexpected stderr: %q", stderr)
	}
}

func TestExecuteRoot_AnnouncementsErrors(t *testing.T) {
	newAnnouncementsServer(t)

	tests := []struct {
		name        string
		args        []string
		errContains string
	}{
		{
			name:        "missing flags",
			args:        []string{"announcements"},
			errContains: "invalid source: ",
		},
		{
			name:        "invalid source",
			args:        []string{"announcements", "--source", "sgx", "--code", "823", "--from", "20220401", "--to", "20220731"},
			errContains: "invalid source: sgx",
		},
		{
			name:        "missing code",
			args:        []string{"announcements", "--source", "hkex", "--from", "20220401", "--to", "20220731"},
			errContains: "code is required",
		},
		{
			name:        "invalid from",
			args:        []string{"announcements", "--source", "hkex", "--code", "823", "--from", "2022-04-01", "--to", "20220731"},
			errContains: "invalid from date",
		},
		{
			name:        "invalid to",
			args:        []string{"announcements", "--source", "hkex", "--code", "823", "--from", "20220401", "--to", "31/07/2022"},
			errContains: "invalid to date",
		},
		{
			name:        "unknown code",
			args:        []string{"announcements", "--source", "hkex", "--code", "1", "--from", "20220401", "--to", "20220731"},
			errContains: "error listing announcements",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveAnnouncementsOpts(t)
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

func TestListAnnouncements_WriteError(t *testing.T) {
	newAnnouncementsServer(t)
	saveAnnouncementsOpts(t)
	announcementsOpts = announcementsOptions{source: "hkex", code: "00823", fromDate: "20220401", toDate: "20220731"}

	err := withClosedStdout(t, func() error { return listAnnouncements(&cobra.Command{}, nil) })
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "error writing output") {
		t.Errorf("expected error writing output, got: %v", err)
	}
}
