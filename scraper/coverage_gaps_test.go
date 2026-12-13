package scraper

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateScrapers_AllSources(t *testing.T) {
	linkSources := []string{
		"guardian", "publickey", "proton", "darkthread", "rakyll", "signal",
		"charm", "filippo", "juliaevans", "kleppmann", "mitchellh", "jessfraz",
		"rickstrahl", "hanselman", "devblogs", "observationdeck", "bellingcat",
		"bbcsport", "medium",
	}
	articleSources := []string{
		"guardian", "microsoft", "go", "tofugu", "newyorktimes", "tailscale",
		"cloudflare", "wikipedia", "ollama", "grafana", "unseenjapan",
		"propublica", "japantimes", "publickey", "proton", "darkthread",
		"rakyll", "signal", "charm", "filippo", "juliaevans", "kleppmann",
		"mitchellh", "jessfraz", "rickstrahl", "hanselman", "devblogs",
		"observationdeck", "bellingcat", "bbcsport", "medium",
	}

	for _, source := range linkSources {
		t.Run("link/"+source, func(t *testing.T) {
			s, err := CreateLinkScraper(source)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if s == nil {
				t.Error("expected scraper, got nil")
			}
		})
	}
	for _, source := range articleSources {
		t.Run("article/"+source, func(t *testing.T) {
			s, err := CreateArticleScraper(source)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if s == nil {
				t.Error("expected scraper, got nil")
			}
		})
	}
}

// newStaticServer serves body with contentType at every path except
// /missing, which is a 404.
func newStaticServer(t *testing.T, contentType, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestMediumScraper_Errors(t *testing.T) {
	notFound := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(notFound.Close)
	notXML := newStaticServer(t, "text/xml", "<rss><channel><item>")

	tests := []struct {
		name        string
		run         func(s *MediumScraper) error
		errContains string
	}{
		{
			name: "links invalid URL",
			run: func(s *MediumScraper) error {
				_, err := s.ScrapeLinks("/relative/only")
				return err
			},
			errContains: "invalid URL",
		},
		{
			name: "links feed not found",
			run: func(s *MediumScraper) error {
				_, err := s.ScrapeLinks(notFound.URL + "/missing")
				return err
			},
			errContains: "error fetching feed",
		},
		{
			name: "links feed not XML",
			run: func(s *MediumScraper) error {
				_, err := s.ScrapeLinks(notXML.URL + "/feed")
				return err
			},
			errContains: "error parsing feed",
		},
		{
			name: "article invalid URL",
			run: func(s *MediumScraper) error {
				_, err := s.ScrapeArticle("%zz")
				return err
			},
			errContains: "error parsing URL",
		},
		{
			name: "article feed not found",
			run: func(s *MediumScraper) error {
				_, err := s.ScrapeArticle(notFound.URL + "/missing/post-abc")
				return err
			},
			errContains: "error fetching feed",
		},
		{
			name: "title invalid URL",
			run: func(s *MediumScraper) error {
				_, err := s.ScrapeTitle("no-host")
				return err
			},
			errContains: "invalid URL",
		},
		{
			name: "filename invalid URL",
			run: func(s *MediumScraper) error {
				_, err := s.ScrapeFilename("no-host")
				return err
			},
			errContains: "invalid URL",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run(&MediumScraper{})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.errContains)
			}
			if !strings.Contains(err.Error(), tt.errContains) {
				t.Errorf("expected error containing %q, got: %v", tt.errContains, err)
			}
		})
	}
}

// mediumEdgeFeedXML holds items without a title, without a link and with an
// unparsable link.
const mediumEdgeFeedXML = `<?xml version="1.0" encoding="UTF-8"?>
<rss xmlns:content="http://purl.org/rss/1.0/modules/content/" version="2.0"><channel>
<item><title></title><link>https://example.com/untitled-111</link><content:encoded><![CDATA[<p>Body.</p>]]></content:encoded></item>
<item><title>No Link</title><link></link></item>
<item><title>Bad Link</title><link>https://example.com/bad%zz-222</link><content:encoded><![CDATA[<p>Body.</p>]]></content:encoded></item>
<item><title>Good</title><link>https://example.com/good-333?source=rss</link></item>
</channel></rss>`

func TestMediumScraper_ScrapeLinks_SkipsIncompleteItems(t *testing.T) {
	server := newStaticServer(t, "text/xml", mediumEdgeFeedXML)

	links, err := (&MediumScraper{}).ScrapeLinks(server.URL + "/feed")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := map[string]string{
		"Bad Link": "https://example.com/bad%zz-222",
		"Good":     "https://example.com/good-333",
	}
	if len(links) != len(expected) {
		t.Errorf("expected %d links, got %d: %v", len(expected), len(links), links)
	}
	for title, link := range expected {
		if links[title] != link {
			t.Errorf("expected %q -> %q, got %q", title, link, links[title])
		}
	}
}

func TestMediumScraper_ScrapeTitle_EmptyTitle(t *testing.T) {
	server := newStaticServer(t, "text/xml", mediumEdgeFeedXML)

	_, err := (&MediumScraper{}).ScrapeTitle(server.URL + "/feed/untitled-111")
	if err == nil || !strings.Contains(err.Error(), "title not found") {
		t.Errorf("expected title not found error, got: %v", err)
	}
}

func TestMediumScraper_ScrapeArticle_UntitledHasNoHeading(t *testing.T) {
	server := newStaticServer(t, "text/xml", mediumEdgeFeedXML)

	result, err := (&MediumScraper{}).ScrapeArticle(server.URL + "/untitled-111")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != "Body.\n" {
		t.Errorf("expected %q, got %q", "Body.\n", result)
	}
}

func TestMediumScraper_ScrapeArticle_UnparsableItemLink(t *testing.T) {
	server := newStaticServer(t, "text/xml", mediumEdgeFeedXML)

	_, err := (&MediumScraper{}).ScrapeArticle(server.URL + "/bad-222")
	if err == nil || !strings.Contains(err.Error(), "error parsing URL") {
		t.Errorf("expected error parsing URL, got: %v", err)
	}
}

func TestStripQuery_Unparsable(t *testing.T) {
	input := "https://example.com/%zz?x=1"
	if result := stripQuery(input); result != input {
		t.Errorf("expected unparsable URL unchanged, got %q", result)
	}
}

func TestBBCSportScraper_ScrapeFilename_TitleNotFound(t *testing.T) {
	server := newStaticServer(t, "text/html", `<html><body><p>No heading</p></body></html>`)

	_, err := (&BBCSportScraper{}).ScrapeFilename(server.URL + "/sport/articles/abc")
	if err == nil || !strings.Contains(err.Error(), "title not found") {
		t.Errorf("expected title not found error, got: %v", err)
	}
}

func TestSiteConfig_Errors(t *testing.T) {
	site := siteConfig{
		title: `h1`,
		body:  `article`,
		links: `li a`,
	}
	server := newStaticServer(t, "text/html", `<html><body><article><p>Text</p></article><ul><li><a href="/a">A</a></li></ul></body></html>`)
	missing := server.URL + "/missing"

	if _, err := site.article(missing); err == nil {
		t.Error("article: expected error for 404, got nil")
	}
	if _, err := site.scrapeTitle(missing); err == nil {
		t.Error("scrapeTitle: expected error for 404, got nil")
	}
	if _, err := site.scrapeLinks(missing); err == nil {
		t.Error("scrapeLinks: expected error for 404, got nil")
	}
}

func TestSiteConfig_Article_WithoutTitle(t *testing.T) {
	site := siteConfig{title: `h1`, body: `article`}
	server := newStaticServer(t, "text/html", `<html><body><article><p>Only body.</p></article></body></html>`)

	result, err := site.article(server.URL + "/post")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != "Only body.\n" {
		t.Errorf("expected %q, got %q", "Only body.\n", result)
	}
}

func TestSiteConfig_ScrapeLinks_SkipsBadLinks(t *testing.T) {
	site := siteConfig{links: `li`}
	server := newStaticServer(t, "text/html", `<html><body><ul>
<li><a href="">Empty href</a></li>
<li><span>No anchor</span></li>
<li><a href="http://[::1">Unparsable</a></li>
<li><a href="/ok#section">OK</a></li>
</ul></body></html>`)

	links, err := site.scrapeLinks(server.URL + "/")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(links) != 1 || links["OK"] != server.URL+"/ok" {
		t.Errorf("expected only OK link, got: %v", links)
	}
}

func TestSiteConfig_Filename_Edges(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "unparsable URL", input: "http://[::1/post.html", expected: "post"},
		{name: "only extension", input: "https://example.com/.html", expected: "article"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := siteConfig{}.filename(tt.input)
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestParseWikipediaHeading_Levels(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "h2", input: `<div class="mw-heading"><h2>Two</h2></div>`, expected: "## Two\n\n"},
		{name: "h3", input: `<div class="mw-heading"><h3>Three</h3></div>`, expected: "### Three\n\n"},
		{name: "h4", input: `<div class="mw-heading"><h4>Four</h4></div>`, expected: "#### Four\n\n"},
		{name: "h5", input: `<div class="mw-heading"><h5>Five</h5></div>`, expected: "##### Five\n\n"},
		{name: "h6", input: `<div class="mw-heading"><h6>Six</h6></div>`, expected: "###### Six\n\n"},
		{name: "edit section stripped", input: `<div class="mw-heading"><h2>Name<span class="mw-editsection">[edit]</span></h2></div>`, expected: "## Name\n\n"},
		{name: "empty heading skipped", input: `<div class="mw-heading"><h2><span class="mw-editsection">[edit]</span></h2><h3>Next</h3></div>`, expected: "### Next\n\n"},
		{name: "first heading wins", input: `<div class="mw-heading"><h2>First</h2><h3>Second</h3></div>`, expected: "## First\n\n"},
		{name: "no heading", input: `<div class="mw-heading"><p>text</p></div>`, expected: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseWikipediaHeading(fragmentElement(t, tt.input, "div.mw-heading"))
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestExtractWikipediaHeadingText(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "first non-empty", input: `<div class="mw-heading"><h2> </h2><h3>Second</h3><h4>Third</h4></div>`, expected: "Second"},
		{name: "none", input: `<div class="mw-heading"></div>`, expected: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractWikipediaHeadingText(fragmentElement(t, tt.input, "div.mw-heading"))
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestHTMLToMarkdown_Edges(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "empty paragraph and heading dropped", input: `<p> </p><h2> </h2><p>x</p>`, expected: "x\n"},
		{name: "summary in bold", input: `<details><summary>Sum</summary><p>Body</p></details>`, expected: "**Sum**\n\nBody\n"},
		{name: "empty list dropped", input: `<ul></ul><ol><li>a</li></ol>`, expected: "1. a\n"},
		{name: "non-item list children ignored", input: `<ul><div>x</div><li>a</li></ul>`, expected: "* a\n"},
		{name: "blank code block dropped", input: "<pre>  \n </pre><p>x</p>", expected: "x\n"},
		{name: "empty blockquote dropped", input: `<blockquote> </blockquote><p>x</p>`, expected: "x\n"},
		{name: "empty table dropped", input: `<table></table><p>x</p>`, expected: "x\n"},
		{name: "blank inline code kept as space", input: `<p>a<code> </code>b</p>`, expected: "a b\n"},
		{name: "inline code containing backtick", input: "<p><code>a`b</code></p>", expected: "``a`b``\n"},
		{name: "inline code starting with backtick", input: "<p><code>`x</code></p>", expected: "`` `x ``\n"},
		{name: "unparsable href kept", input: `<p><a href="http://[::1">bad</a></p>`, expected: "[bad](http://[::1)\n"},
		{name: "code-like and strikethrough elements", input: `<p><kbd>Ctrl</kbd>+<samp>out</samp> <tt>tt</tt> <s>s</s> <strike>k</strike></p>`, expected: "`Ctrl`+`out` `tt` ~~s~~ ~~k~~\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertTestHTML(t, tt.input)
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestHTMLToMarkdown_NestedTableRowsNotDuplicated(t *testing.T) {
	result := convertTestHTML(t, `<table><tr><td>outer<table><tr><td>inner</td></tr></table></td></tr></table>`)
	if strings.Count(result, "\n| ") != 1 || strings.Contains(result, "| inner |") {
		t.Errorf("expected a single row with the nested table inside it, got %q", result)
	}
}
