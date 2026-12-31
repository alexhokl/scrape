package scraper

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// hkexPrefixJSONP is a stock lookup reply in the JSONP shape of prefix.do.
const hkexPrefixJSONP = `cb({"more":"0","stockInfo":[` +
	`{"stockId":1234,"code":"08230","name":"OTHER CO"},` +
	`{"stockId":5678,"code":"00823","name":"LINK REIT"}]});`

// hkexRowsJSON is the inner JSON of a titleSearchServlet.do result.
const hkexRowsJSON = `[` +
	`{"DATE_TIME":"01/06/2022 16:45","TITLE":"Final Results Announcement for the Year Ended 31 March 2022","FILE_LINK":"/listedco/a.pdf"},` +
	`{"DATE_TIME":"15/05/2022 08:00","TITLE":"Announcement of Final Results Date","FILE_LINK":"/listedco/b.pdf"},` +
	`{"DATE_TIME":"02/04/2022 12:00","TITLE":"Monthly Return","FILE_LINK":"/listedco/c.pdf"}]`

// searchReply builds a titleSearchServlet.do reply whose result is a JSON
// string holding rows, as the real server sends it.
func searchReply(t *testing.T, rows string, hasNextRow bool) string {
	t.Helper()
	result, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	return `{"result":` + string(result) + `,"hasNextRow":` + strconv.FormatBool(hasNextRow) + `}`
}

type hkexFake struct {
	prefix     string
	search     func(rowRange int) string
	status     int
	rowRanges  []int
	queries    map[string][]string
	userAgents []string
}

// newHKEXServer serves prefix.do and titleSearchServlet.do from fake.
func newHKEXServer(t *testing.T, fake *hkexFake) *httptest.Server {
	t.Helper()
	fake.queries = map[string][]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.userAgents = append(fake.userAgents, r.UserAgent())
		fake.queries[r.URL.Path] = append(fake.queries[r.URL.Path], r.URL.RawQuery)
		if fake.status != 0 {
			w.WriteHeader(fake.status)
			return
		}
		switch r.URL.Path {
		case "/search/prefix.do":
			_, _ = io.WriteString(w, fake.prefix)
		case "/search/titleSearchServlet.do":
			rowRange, err := strconv.Atoi(r.URL.Query().Get("rowRange"))
			if err != nil {
				t.Errorf("bad rowRange: %v", err)
			}
			fake.rowRanges = append(fake.rowRanges, rowRange)
			_, _ = io.WriteString(w, fake.search(rowRange))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestHKEXAnnouncements_Success(t *testing.T) {
	fake := &hkexFake{
		prefix: hkexPrefixJSONP,
		search: func(int) string { return searchReply(t, hkexRowsJSON, false) },
	}
	server := newHKEXServer(t, fake)
	s := &HKEXScraper{BaseURL: server.URL}

	got, err := s.Announcements("823", "20220401", "20220731")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := []Announcement{
		{Date: "01/06/2022", Title: "Final Results Announcement for the Year Ended 31 March 2022", URL: "https://www1.hkexnews.hk/listedco/a.pdf"},
		{Date: "15/05/2022", Title: "Announcement of Final Results Date", URL: "https://www1.hkexnews.hk/listedco/b.pdf"},
		{Date: "02/04/2022", Title: "Monthly Return", URL: "https://www1.hkexnews.hk/listedco/c.pdf"},
	}
	if len(got) != len(expected) {
		t.Fatalf("expected %d announcements, got %d: %+v", len(expected), len(got), got)
	}
	for i := range expected {
		if got[i] != expected[i] {
			t.Errorf("announcement %d: expected %+v, got %+v", i, expected[i], got[i])
		}
	}

	// The lookup sends the code as given; the search uses the matching id.
	prefixQuery := fake.queries["/search/prefix.do"][0]
	if !strings.Contains(prefixQuery, "name=823") || !strings.Contains(prefixQuery, "callback=cb") {
		t.Errorf("unexpected prefix query: %s", prefixQuery)
	}
	searchQuery := fake.queries["/search/titleSearchServlet.do"][0]
	for _, part := range []string{"stockId=5678", "fromDate=20220401", "toDate=20220731", "rowRange=100", "sortByOptions=DateTime", "lang=en", "market=SEHK"} {
		if !strings.Contains(searchQuery, part) {
			t.Errorf("expected %q in search query %s", part, searchQuery)
		}
	}
	for _, ua := range fake.userAgents {
		if ua != "Mozilla/5.0" {
			t.Errorf("expected User-Agent Mozilla/5.0, got %q", ua)
		}
	}
}

func TestHKEXAnnouncements_UnknownCode(t *testing.T) {
	fake := &hkexFake{
		prefix: hkexPrefixJSONP,
		search: func(int) string { return searchReply(t, hkexRowsJSON, false) },
	}
	server := newHKEXServer(t, fake)
	s := &HKEXScraper{BaseURL: server.URL}

	_, err := s.Announcements("1", "20220401", "20220731")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "stock code 00001 not found") {
		t.Errorf("expected not found error, got: %v", err)
	}
	if len(fake.rowRanges) != 0 {
		t.Errorf("expected no search request, got %v", fake.rowRanges)
	}
}

func TestHKEXAnnouncements_BadJSONP(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
	}{
		{name: "no parentheses", prefix: `{"stockInfo":[]}`},
		{name: "invalid JSON", prefix: `cb({"stockInfo":[)`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &hkexFake{prefix: tt.prefix}
			server := newHKEXServer(t, fake)
			s := &HKEXScraper{BaseURL: server.URL}
			if _, err := s.Announcements("823", "20220401", "20220731"); err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

func TestHKEXAnnouncements_EmptyResult(t *testing.T) {
	tests := []struct {
		name  string
		reply string
	}{
		{name: "empty string", reply: `{"result":"","hasNextRow":false}`},
		{name: "null", reply: `{"result":null,"hasNextRow":false}`},
		{name: "missing", reply: `{"hasNextRow":false}`},
		{name: "empty array", reply: `{"result":[],"hasNextRow":false}`},
		{name: "string holding null", reply: `{"result":"null","hasNextRow":false}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &hkexFake{
				prefix: hkexPrefixJSONP,
				search: func(int) string { return tt.reply },
			}
			server := newHKEXServer(t, fake)
			s := &HKEXScraper{BaseURL: server.URL}
			got, err := s.Announcements("00823", "20220401", "20220731")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != 0 {
				t.Errorf("expected no announcements, got %+v", got)
			}
		})
	}
}

func TestHKEXAnnouncements_ResultAsArray(t *testing.T) {
	fake := &hkexFake{
		prefix: hkexPrefixJSONP,
		search: func(int) string { return `{"result":` + hkexRowsJSON + `,"hasNextRow":false}` },
	}
	server := newHKEXServer(t, fake)
	s := &HKEXScraper{BaseURL: server.URL}

	got, err := s.Announcements("00823", "20220401", "20220731")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 3 || got[2].Title != "Monthly Return" {
		t.Errorf("unexpected announcements: %+v", got)
	}
}

func TestHKEXAnnouncements_BadResult(t *testing.T) {
	tests := []struct {
		name  string
		reply string
	}{
		{name: "invalid body", reply: `not json`},
		{name: "invalid inner JSON", reply: `{"result":"[{","hasNextRow":false}`},
		{name: "result is an object", reply: `{"result":{},"hasNextRow":false}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &hkexFake{
				prefix: hkexPrefixJSONP,
				search: func(int) string { return tt.reply },
			}
			server := newHKEXServer(t, fake)
			s := &HKEXScraper{BaseURL: server.URL}
			if _, err := s.Announcements("00823", "20220401", "20220731"); err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

func TestHKEXAnnouncements_DoublesRowRange(t *testing.T) {
	fake := &hkexFake{
		prefix: hkexPrefixJSONP,
		search: func(rowRange int) string {
			return searchReply(t, hkexRowsJSON, rowRange < 400)
		},
	}
	server := newHKEXServer(t, fake)
	s := &HKEXScraper{BaseURL: server.URL}

	got, err := s.Announcements("00823", "20220401", "20220731")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 3 {
		t.Errorf("expected 3 announcements, got %d", len(got))
	}
	expected := []int{100, 200, 400}
	if len(fake.rowRanges) != len(expected) {
		t.Fatalf("expected row ranges %v, got %v", expected, fake.rowRanges)
	}
	for i := range expected {
		if fake.rowRanges[i] != expected[i] {
			t.Errorf("expected row ranges %v, got %v", expected, fake.rowRanges)
		}
	}
}

func TestHKEXAnnouncements_TooMany(t *testing.T) {
	fake := &hkexFake{
		prefix: hkexPrefixJSONP,
		search: func(int) string { return searchReply(t, hkexRowsJSON, true) },
	}
	server := newHKEXServer(t, fake)
	s := &HKEXScraper{BaseURL: server.URL}

	_, err := s.Announcements("00823", "20220401", "20220731")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if err.Error() != "more than 12800 announcements; use a shorter date range" {
		t.Errorf("unexpected error: %v", err)
	}
	last := fake.rowRanges[len(fake.rowRanges)-1]
	if len(fake.rowRanges) != 8 || last != 12800 {
		t.Errorf("expected 8 requests ending at 12800, got %v", fake.rowRanges)
	}
}

func TestHKEXAnnouncements_HTTPError(t *testing.T) {
	fake := &hkexFake{status: http.StatusInternalServerError}
	server := newHKEXServer(t, fake)
	s := &HKEXScraper{BaseURL: server.URL}

	_, err := s.Announcements("00823", "20220401", "20220731")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "unexpected status 500") {
		t.Errorf("expected status error, got: %v", err)
	}
}

func TestHKEXAnnouncements_SearchHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search/prefix.do" {
			_, _ = io.WriteString(w, hkexPrefixJSONP)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	s := &HKEXScraper{BaseURL: server.URL}

	_, err := s.Announcements("00823", "20220401", "20220731")
	if err == nil || !strings.Contains(err.Error(), "error searching announcements") || !strings.Contains(err.Error(), "403") {
		t.Errorf("expected search status error, got: %v", err)
	}
}

func TestHKEXAnnouncements_ConnectionError(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	address := server.URL
	server.Close()
	s := &HKEXScraper{BaseURL: address}

	if _, err := s.Announcements("00823", "20220401", "20220731"); err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestHKEXScraper_DefaultBaseURL(t *testing.T) {
	s := &HKEXScraper{}
	if s.baseURL() != "https://www1.hkexnews.hk" {
		t.Errorf("unexpected default base URL: %s", s.baseURL())
	}
}

func TestPadStockCode(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "short", input: "823", expected: "00823"},
		{name: "single digit", input: "1", expected: "00001"},
		{name: "already padded", input: "00823", expected: "00823"},
		{name: "longer", input: "123456", expected: "123456"},
		{name: "empty", input: "", expected: "00000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := padStockCode(tt.input); got != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, got)
			}
		})
	}
}

func TestToAnnouncements_ShortDate(t *testing.T) {
	got := toAnnouncements([]hkexRow{{DateTime: "01/06", Title: "T", FileLink: "/x.pdf"}})
	if got[0].Date != "01/06" {
		t.Errorf("expected short date kept, got %q", got[0].Date)
	}
}

func TestFilterAnnouncementsByTitle(t *testing.T) {
	announcements := []Announcement{
		{Title: "Final Results Announcement for the Year Ended 31 March 2022"},
		{Title: "Announcement of Final Results Date"},
		{Title: "Monthly Return"},
	}
	tests := []struct {
		name     string
		words    string
		expected []string
	}{
		{name: "no words", words: "", expected: []string{announcements[0].Title, announcements[1].Title, announcements[2].Title}},
		{name: "blank words", words: "  \t ", expected: []string{announcements[0].Title, announcements[1].Title, announcements[2].Title}},
		{name: "in order", words: "results announcement", expected: []string{announcements[0].Title, announcements[1].Title}},
		{name: "any order and case", words: "ANNOUNCEMENT Results", expected: []string{announcements[0].Title, announcements[1].Title}},
		{name: "every word required", words: "results march", expected: []string{announcements[0].Title}},
		{name: "substring of a word", words: "month", expected: []string{announcements[2].Title}},
		{name: "no match", words: "interim", expected: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FilterAnnouncementsByTitle(announcements, tt.words)
			var titles []string
			for _, a := range got {
				titles = append(titles, a.Title)
			}
			if strings.Join(titles, "|") != strings.Join(tt.expected, "|") {
				t.Errorf("expected %q, got %q", tt.expected, titles)
			}
		})
	}
}
