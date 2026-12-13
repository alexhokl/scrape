package scraper

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/gocolly/colly"
	"golang.org/x/net/html"
)

// parseFragment parses body inside <div id="root"> and returns the root
// selection.
func parseFragment(t *testing.T, body string) *goquery.Selection {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(`<html><body><div id="root">` + body + `</div></body></html>`))
	if err != nil {
		t.Fatalf("failed to parse HTML: %v", err)
	}
	return doc.Find("#root")
}

// fragmentNodes returns the child nodes of the root of the parsed fragment.
func fragmentNodes(t *testing.T, body string) []*html.Node {
	t.Helper()
	return parseFragment(t, body).Contents().Nodes
}

// fragmentElement returns the first element matching selector in the parsed
// fragment as a colly element.
func fragmentElement(t *testing.T, body, selector string) *colly.HTMLElement {
	t.Helper()
	sel := parseFragment(t, body).Find(selector).First()
	if sel.Length() == 0 {
		t.Fatalf("selector %q matched nothing in %q", selector, body)
	}
	resp := &colly.Response{Request: &colly.Request{}}
	return colly.NewHTMLElementFromSelectionNode(resp, sel, sel.Nodes[0], 0)
}

// commonInlineNodeCases hold the behaviour shared by the inline-node
// renderers of the hand-rolled scrapers: text is kept, <code> is wrapped in
// backticks and other elements contribute their direct text.
var commonInlineNodeCases = []struct {
	name     string
	input    string
	expected string
}{
	{name: "empty", input: ``, expected: ``},
	{name: "text", input: `plain text`, expected: `plain text`},
	{name: "code", input: `run <code>go test</code> now`, expected: "run `go test` now"},
	{name: "code ignores nested elements", input: `<code>a<b>b</b>c</code>`, expected: "`ac`"},
	{name: "other element keeps direct text", input: `<span>one</span> <small>two</small>`, expected: `one two`},
	{name: "comment ignored", input: `a<!-- note -->b`, expected: `ab`},
}

func TestInlineNodeRenderers(t *testing.T) {
	renderers := []struct {
		name string
		fn   func([]*html.Node) string
	}{
		{name: "cloudflare", fn: parseCloudflareInlineNodes},
		{name: "grafana", fn: parseGrafanaInlineNodes},
		{name: "ollama", fn: parseOllamaInlineNodes},
		{name: "tailscale", fn: parseTailscaleInlineNodes},
		{name: "wikipedia", fn: parseWikipediaInlineNodes},
	}

	for _, r := range renderers {
		for _, tt := range commonInlineNodeCases {
			t.Run(r.name+"/"+tt.name, func(t *testing.T) {
				result := r.fn(fragmentNodes(t, tt.input))
				if result != tt.expected {
					t.Errorf("expected %q, got %q", tt.expected, result)
				}
			})
		}
	}
}

func TestParseCloudflareInlineNodes_Underline(t *testing.T) {
	result := parseCloudflareInlineNodes(fragmentNodes(t, `see <u>the docs</u>`))
	if result != "see the docs" {
		t.Errorf("expected %q, got %q", "see the docs", result)
	}
}

func TestParseWikipediaInlineNodes(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "bold", input: `<b> Bold </b>`, expected: `**Bold**`},
		{name: "strong", input: `<strong>Strong</strong>`, expected: `**Strong**`},
		{name: "empty bold dropped", input: `a<b> </b>b`, expected: `ab`},
		{name: "italic", input: `<i>Italic</i>`, expected: `*Italic*`},
		{name: "em", input: `<em> Em </em>`, expected: `*Em*`},
		{name: "empty italic dropped", input: `a<i></i>b`, expected: `ab`},
		{name: "reference superscript dropped", input: `Text<sup class="reference">[1]</sup>`, expected: `Text`},
		{name: "noprint superscript dropped", input: `Text<sup class="noprint Inline-Template">[citation needed]</sup>`, expected: `Text`},
		{name: "plain superscript kept", input: `x<sup>2</sup>`, expected: `x2`},
		{name: "superscript with other class kept", input: `x<sup class="exp">3</sup>`, expected: `x3`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseWikipediaInlineNodes(fragmentNodes(t, tt.input))
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestShouldSkipWikipediaNode(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{name: "reference sup", input: `<sup class="reference">[1]</sup>`, expected: true},
		{name: "noprint sup", input: `<sup class="noprint">x</sup>`, expected: true},
		{name: "plain sup", input: `<sup>2</sup>`, expected: false},
		{name: "style", input: `<style>.a{}</style>`, expected: true},
		{name: "edit section span", input: `<span class="mw-editsection">edit</span>`, expected: true},
		{name: "short description span", input: `<span class="shortdescription">desc</span>`, expected: true},
		{name: "coins span", input: `<span class="Z3988"></span>`, expected: true},
		{name: "plain span", input: `<span>text</span>`, expected: false},
		{name: "reflist div", input: `<div class="reflist">refs</div>`, expected: true},
		{name: "references wrap div", input: `<div class="mw-references-wrap">refs</div>`, expected: true},
		{name: "navbox div", input: `<div class="navbox">nav</div>`, expected: true},
		{name: "navbox styles div", input: `<div class="navbox-styles">nav</div>`, expected: true},
		{name: "short description div", input: `<div class="shortdescription">desc</div>`, expected: true},
		{name: "spoken wikipedia div", input: `<div class="spoken-wikipedia">audio</div>`, expected: true},
		{name: "plain div", input: `<div>text</div>`, expected: false},
		{name: "other element", input: `<b class="reference">bold</b>`, expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sel := parseFragment(t, tt.input).Children().First()
			if sel.Length() == 0 {
				t.Fatalf("no element in %q", tt.input)
			}
			result := shouldSkipWikipediaNode(sel.Nodes[0], sel)
			if result != tt.expected {
				t.Errorf("expected %v, got %v", tt.expected, result)
			}
		})
	}
}

func TestParseWikipediaInline(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "code", input: `<p>Use <code>git</code>.</p>`, expected: "Use `git`."},
		{name: "wiki link made absolute", input: `<p><a href="/wiki/Go">Go</a></p>`, expected: "[Go](https://en.wikipedia.org/wiki/Go)"},
		{name: "link without href keeps text", input: `<p><a>Anchor</a></p>`, expected: "Anchor"},
		{name: "link without text dropped", input: `<p>a<a href="/wiki/X"> </a>b</p>`, expected: "ab"},
		{name: "link with code", input: `<p><a href="https://go.dev/"><code>go</code> site</a></p>`, expected: "[`go` site](https://go.dev/)"},
		{name: "bold", input: `<p><b>Bold</b> and <strong>strong</strong></p>`, expected: "**Bold** and **strong**"},
		{name: "empty bold dropped", input: `<p>a<b> </b>b</p>`, expected: "ab"},
		{name: "italic", input: `<p><i>It</i> and <em>em</em></p>`, expected: "*It* and *em*"},
		{name: "empty italic dropped", input: `<p>a<em></em>b</p>`, expected: "ab"},
		{name: "plain span", input: `<p><span>in <b>span</b></span></p>`, expected: "in **span**"},
		{name: "skipped elements", input: `<p>Text<sup class="reference">[1]</sup><style>.x{}</style><span class="mw-editsection">[edit]</span></p>`, expected: "Text"},
		{name: "other element uses text", input: `<p>H<sub>2</sub>O</p>`, expected: "H2O"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseWikipediaInline(fragmentElement(t, tt.input, "p"))
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestParseExampleList(t *testing.T) {
	input := `<ul class="example-sentence">
<li>
  日本語です。
</li>
<li>It is Japanese.</li>
<li>Extra line</li>
</ul>`

	result := parseExampleList(fragmentElement(t, input, "ul"))

	expected := "Example\n\n" +
		"- Japanese:\n  * 日本語です。\n\n" +
		"- English:\n  * It is Japanese.\n\n" +
		"  * Extra line\n\n" +
		"\n"
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}
}

func TestTofuguScraper_ScrapeArticle_ExampleSentenceList(t *testing.T) {
	page := `<!DOCTYPE html><html><body>
<h1 class="article-title">Grammar</h1>
<article><div class="main">
<p>Intro.</p>
<ul class="example-sentence"><li>猫です。</li><li>It is a cat.</li></ul>
</div></article>
</body></html>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(page))
	}))
	defer server.Close()

	result, err := (&TofuguScraper{}).ScrapeArticle(server.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, expected := range []string{"# Grammar\n\n", "Intro.\n\n", "- Japanese:\n  * 猫です。\n", "- English:\n  * It is a cat.\n"} {
		if !strings.Contains(result, expected) {
			t.Errorf("expected %q in result, got: %q", expected, result)
		}
	}
}

func TestGetBasenameFromURL_Edges(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "empty", input: "", expected: "article"},
		{name: "only slashes", input: "//", expected: "article"},
		{name: "trailing slash", input: "a/b/", expected: "b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getBasenameFromURL(tt.input)
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestSelectionInlineRenderers(t *testing.T) {
	renderers := []struct {
		name string
		fn   func(*goquery.Selection) string
	}{
		{name: "propublica", fn: parseProPublicaInlineNodes},
		{name: "japantimes", fn: parseJapanTimesInlineNodes},
		{name: "unseenjapan", fn: parseUnseenJapanInlineNodes},
	}
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "text", input: `plain`, expected: `plain`},
		{name: "link", input: `<a href="https://example.com/"><b>Bold</b> link</a>`, expected: `[**Bold** link](https://example.com/)`},
		{name: "link without href", input: `<a>anchor</a>`, expected: `anchor`},
		{name: "bold keeps spaces outside", input: `a<strong> b </strong>c`, expected: `a **b** c`},
		{name: "blank bold kept as is", input: `a<b> </b>c`, expected: `a c`},
		{name: "italic", input: `<i>i</i> <em>e</em>`, expected: `*i* *e*`},
		{name: "code", input: `<code>x := 1</code>`, expected: "`x := 1`"},
		{name: "line break", input: `a<br>b`, expected: "a\nb"},
		{name: "scripts dropped", input: `a<script>x()</script><style>.a{}</style><noscript>n</noscript>b`, expected: `ab`},
		{name: "other element recursed", input: `<span>s<em>e</em></span>`, expected: `s*e*`},
		{name: "comment ignored", input: `a<!-- c -->b`, expected: `ab`},
	}

	for _, r := range renderers {
		for _, tt := range tests {
			t.Run(r.name+"/"+tt.name, func(t *testing.T) {
				result := r.fn(parseFragment(t, tt.input).Contents())
				if result != tt.expected {
					t.Errorf("expected %q, got %q", tt.expected, result)
				}
			})
		}
	}
}

func TestSelectionInlineRenderers_Div(t *testing.T) {
	// The Japan Times renderer drops nested <div>s (ads and embeds); the
	// others render their content.
	tests := []struct {
		name     string
		fn       func(*goquery.Selection) string
		expected string
	}{
		{name: "propublica", fn: parseProPublicaInlineNodes, expected: "ainnerb"},
		{name: "unseenjapan", fn: parseUnseenJapanInlineNodes, expected: "ainnerb"},
		{name: "japantimes", fn: parseJapanTimesInlineNodes, expected: "ab"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.fn(parseFragment(t, `a<div>inner</div>b`).Contents())
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}
