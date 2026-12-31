package scraper

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPageText(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "drops script content",
			input:    `<p>a</p><script type="text/javascript">var x = "<b>Yield</b>";</script><p>b</p>`,
			expected: " a b ",
		},
		{
			name:     "drops style content",
			input:    `a<style>p { color: red; }</style>b`,
			expected: "a b",
		},
		{
			name:     "drops noscript content",
			input:    `a<noscript><img src="x.gif"> Enable JavaScript</noscript>b`,
			expected: "a b",
		},
		{
			name:     "closing tag in other case",
			input:    "a<SCRIPT>x</Script>b",
			expected: "a b",
		},
		{
			name:     "content across lines",
			input:    "a<script>\nline 1\nline 2\n</script>b",
			expected: "a b",
		},
		{
			name:     "name followed by word character is not dropped",
			input:    "a<scripts>x</scripts>b",
			expected: "a x b",
		},
		{
			name:     "name followed by non-ASCII letter is not dropped",
			input:    "a<scripté>x</script>b",
			expected: "a x b",
		},
		{
			name:     "unclosed script is kept as text",
			input:    "a<script>x",
			expected: "a x",
		},
		{
			name:     "first element wins over a nested one",
			input:    "a<style><script></style>b</script>c",
			expected: "a b c",
		},
		{
			name:     "replaces tags with spaces",
			input:    "<div>Effective<br/>Duration</div>",
			expected: " Effective Duration ",
		},
		{
			name:     "unescapes named entities",
			input:    "Fees &amp; expenses &lt;1%&gt; &eacute;",
			expected: "Fees & expenses <1%> é",
		},
		{
			name:     "unescapes entity without semicolon",
			input:    "a &ampb &notit",
			expected: "a &b ¬it",
		},
		{
			name:     "unescapes numeric entities",
			input:    "&#8217;&#x2019;&#X41;",
			expected: "\u2019\u2019A",
		},
		{
			name:     "numeric Windows-1252 entity",
			input:    "&#128;&#150;",
			expected: "€–",
		},
		{
			name:     "numeric control characters are dropped",
			input:    "a&#1;b&#127;c&#xFFFE;d",
			expected: "abcd",
		},
		{
			name:     "invalid numeric entities become replacement characters",
			input:    "&#0;&#xD800;&#x110000;&#99999999999999999999;",
			expected: "\uFFFD\uFFFD\uFFFD\uFFFD",
		},
		{
			name:     "unknown entity is kept",
			input:    "&bogus; & x",
			expected: "&bogus; & x",
		},
		{
			name:     "escaped tag stays as text",
			input:    "&lt;b&gt;bold&lt;/b&gt;",
			expected: "<b>bold</b>",
		},
		{
			name:     "collapses whitespace",
			input:    "a \t\n\r\n  b\u00a0\u00a0c&nbsp;d\u3000e\x1cf",
			expected: "a b c d e f",
		},
		{
			name:     "keeps multi-byte text",
			input:    "<p>利回り 5.42%</p>",
			expected: " 利回り 5.42% ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := PageText([]byte(tt.input))
			if actual != tt.expected {
				t.Errorf("PageText(%q) = %q, expected %q", tt.input, actual, tt.expected)
			}
		})
	}
}

func TestPageText_InvalidUTF8(t *testing.T) {
	tests := []struct {
		name     string
		input    []byte
		expected string
	}{
		{name: "lone continuation byte", input: []byte("a\x80b"), expected: "a\uFFFDb"},
		{name: "each invalid byte", input: []byte("a\xff\xfeb"), expected: "a\uFFFD\uFFFDb"},
		{name: "truncated sequence is one subpart", input: []byte("a\xe3\x81b"), expected: "a\uFFFDb"},
		{name: "truncated at end", input: []byte("a\xf0\x9f\x98"), expected: "a\uFFFD"},
		{name: "surrogate encoding", input: []byte("a\xed\xa0\x80b"), expected: "a\uFFFD\uFFFD\uFFFDb"},
		{name: "overlong encoding", input: []byte("a\xc0\xafb"), expected: "a\uFFFD\uFFFDb"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := PageText(tt.input)
			if actual != tt.expected {
				t.Errorf("PageText(%q) = %q, expected %q", tt.input, actual, tt.expected)
			}
		})
	}
}

func TestReadPageText(t *testing.T) {
	text, err := ReadPageText(strings.NewReader("<p>Total Net Assets</p>"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if text != " Total Net Assets " {
		t.Errorf("expected %q, got %q", " Total Net Assets ", text)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, http.ErrBodyReadAfterClose }

func TestReadPageText_ReadError(t *testing.T) {
	if _, err := ReadPageText(failingReader{}); err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestFindFigures(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		labels   []string
		expected []string
	}{
		{
			name:     "takes label plus 90 characters",
			text:     " Effective Duration " + strings.Repeat("x", 200),
			labels:   []string{"Effective Duration"},
			expected: []string{"Effective Duration " + strings.Repeat("x", 89)},
		},
		{
			name:     "trims the snippet",
			text:     "Expense Ratio 0.03% ",
			labels:   []string{"Expense Ratio"},
			expected: []string{"Expense Ratio 0.03%"},
		},
		{
			name:     "case-insensitive match keeps page case",
			text:     "a INCEPTION DATE Jun 22, 2003 b inception date Jun 22, 2003",
			labels:   []string{"Inception Date"},
			expected: []string{"INCEPTION DATE Jun 22, 2003 b inception date Jun 22, 2003", "inception date Jun 22, 2003"},
		},
		{
			name:     "identical snippets are printed once",
			text:     strings.Repeat("Expense Ratio 0.03% "+strings.Repeat("-", 100)+" ", 2),
			labels:   []string{"Expense Ratio"},
			expected: []string{"Expense Ratio 0.03% " + strings.Repeat("-", 83)},
		},
		{
			name:     "missing label",
			text:     "Expense Ratio 0.03%",
			labels:   []string{"Effective Duration", "Expense Ratio"},
			expected: []string{"Effective Duration: not on the page", "Expense Ratio 0.03%"},
		},
		{
			name:     "labels in given order",
			text:     "A 1 B 2",
			labels:   []string{"B", "A"},
			expected: []string{"B 2", "A 1 B 2"},
		},
		{
			name:     "label with regex metacharacters",
			text:     "Yield (%) 5.42 Yield x%) 1.00",
			labels:   []string{"Yield (%)", "a.b"},
			expected: []string{"Yield (%) 5.42 Yield x%) 1.00", "a.b: not on the page"},
		},
		{
			name:     "cut counts characters not bytes",
			text:     "利回り " + strings.Repeat("é", 100),
			labels:   []string{"利回り"},
			expected: []string{"利回り " + strings.Repeat("é", 89)},
		},
		{
			name:     "cut at a multi-byte character",
			text:     "Yield " + strings.Repeat("a", 89) + "日本",
			labels:   []string{"yield"},
			expected: []string{"Yield " + strings.Repeat("a", 89)},
		},
		{
			name:     "label at end of text",
			text:     "x Total Net Assets",
			labels:   []string{"total net assets"},
			expected: []string{"Total Net Assets"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := FindFigures(tt.text, tt.labels)
			if strings.Join(actual, "\n") != strings.Join(tt.expected, "\n") {
				t.Errorf("FindFigures() = %q, expected %q", actual, tt.expected)
			}
		})
	}
}

func TestFindFigures_DefaultLabels(t *testing.T) {
	text := "Number of Holdings 12,000 Expense Ratio 0.03%"
	actual := FindFigures(text, nil)

	if len(actual) != len(DefaultFigureLabels) {
		t.Fatalf("expected %d lines, got %d: %q", len(DefaultFigureLabels), len(actual), actual)
	}
	expected := map[int]string{
		0: "NAV as of: not on the page",
		3: "Expense Ratio 0.03%",
		6: "Number of Holdings 12,000 Expense Ratio 0.03%",
		9: "Inception Date: not on the page",
	}
	for i, line := range expected {
		if actual[i] != line {
			t.Errorf("line %d: expected %q, got %q", i, line, actual[i])
		}
	}
}

func TestDefaultFigureLabels(t *testing.T) {
	expected := []string{
		"NAV as of",
		"30 Day SEC Yield",
		"Average Yield to Maturity",
		"Expense Ratio",
		"Effective Duration",
		"Weighted Avg Maturity",
		"Number of Holdings",
		"12m Trailing Yield",
		"Total Net Assets",
		"Inception Date",
	}
	if strings.Join(DefaultFigureLabels, "|") != strings.Join(expected, "|") {
		t.Errorf("expected %q, got %q", expected, DefaultFigureLabels)
	}
}

func TestFindFigures_FromPage(t *testing.T) {
	page := `<html><head><style>.x{}</style><script>var label = "Effective Duration 99 yrs";</script></head>
<body><noscript>Effective Duration unavailable</noscript>
<div class="col"><span>Effective Duration</span>
  <span class="data">5.80 yrs</span> <span class="as-of">as of Dec 24, 2026</span></div>
</body></html>`

	actual := FindFigures(PageText([]byte(page)), []string{"Effective Duration"})
	expected := []string{"Effective Duration 5.80 yrs as of Dec 24, 2026"}
	if strings.Join(actual, "\n") != strings.Join(expected, "\n") {
		t.Errorf("expected %q, got %q", expected, actual)
	}
}

func TestFetchPage(t *testing.T) {
	var userAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userAgent = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte("<p>Expense Ratio 0.03%</p>"))
	}))
	defer server.Close()

	body, err := FetchPage(server.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(body) != "<p>Expense Ratio 0.03%</p>" {
		t.Errorf("unexpected body: %q", body)
	}
	if userAgent != "Mozilla/5.0" {
		t.Errorf("expected User-Agent %q, got %q", "Mozilla/5.0", userAgent)
	}
}

func TestFetchPage_NonOKStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer server.Close()

	_, err := FetchPage(server.URL)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "unexpected status code 403") {
		t.Errorf("expected status code in error, got: %v", err)
	}
}

func TestFetchPage_InvalidURL(t *testing.T) {
	_, err := FetchPage("://bad")
	if err == nil || !strings.Contains(err.Error(), "error creating request") {
		t.Errorf("expected error creating request, got: %v", err)
	}
}

func TestFetchPage_ConnectionError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := server.URL
	server.Close()

	_, err := FetchPage(url)
	if err == nil || !strings.Contains(err.Error(), "error fetching") {
		t.Errorf("expected error fetching, got: %v", err)
	}
}

func TestFetchPage_Timeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)

	_, err := fetchPage(&http.Client{Timeout: 50 * time.Millisecond}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "error fetching") {
		t.Errorf("expected timeout error, got: %v", err)
	}
}
