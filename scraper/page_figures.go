package scraper

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// DefaultFigureLabels are the labels of the figures on an iShares fund page,
// used when no label is given.
var DefaultFigureLabels = []string{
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

// figureWidth is how many characters after a label are printed: enough for
// a value, a unit and the "as of" date in either order.
const figureWidth = 90

// pageFetchTimeout limits a page request, including reading its body.
const pageFetchTimeout = 30 * time.Second

// skippedElements are the elements whose content is not text of the page.
var skippedElements = map[string]bool{
	"script":   true,
	"style":    true,
	"noscript": true,
}

// FetchPage returns the body of the page at url, requested with a browser
// User-Agent, as fund sites refuse the default one of Go.
func FetchPage(url string) ([]byte, error) {
	return fetchPage(&http.Client{Timeout: pageFetchTimeout}, url)
}

func fetchPage(client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("error creating request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error fetching %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code %d fetching %s", resp.StatusCode, url)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("error reading %s: %w", url, err)
	}
	return body, nil
}

// PageText returns the text of an HTML page: the content of script, style
// and noscript elements is dropped, entities are unescaped, and the text
// between tags is joined with single spaces, with runs of whitespace
// collapsed. Invalid UTF-8 is replaced with U+FFFD.
func PageText(body []byte) string {
	tokenizer := html.NewTokenizer(bytes.NewReader(body))
	var parts []string
	skipping := ""
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			// The end of the page: a reader of bytes fails with nothing else.
			text := strings.ToValidUTF8(strings.Join(parts, " "), "\uFFFD")
			return strings.Join(strings.Fields(text), " ")
		case html.StartTagToken:
			name, _ := tokenizer.TagName()
			if skipping == "" && skippedElements[string(name)] {
				skipping = string(name)
			}
		case html.EndTagToken:
			name, _ := tokenizer.TagName()
			if string(name) == skipping {
				skipping = ""
			}
		case html.TextToken:
			if skipping == "" {
				parts = append(parts, string(tokenizer.Text()))
			}
		}
	}
}

// FindFigures returns, for each label, the text of the page starting at
// each case-insensitive occurrence of the label, as long as the label plus
// figureWidth characters and trimmed. A snippet is listed once per label,
// in page order. A label with no occurrence yields "<label>: not on the
// page". Without labels, DefaultFigureLabels are used.
func FindFigures(text string, labels []string) []string {
	if len(labels) == 0 {
		labels = DefaultFigureLabels
	}

	var lines []string
	for _, label := range labels {
		pattern := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(label))
		width := utf8.RuneCountInString(label) + figureWidth
		seen := make(map[string]bool)
		for _, match := range pattern.FindAllStringIndex(text, -1) {
			snippet := strings.TrimSpace(takeRunes(text[match[0]:], width))
			if seen[snippet] {
				continue
			}
			seen[snippet] = true
			lines = append(lines, snippet)
		}
		if len(seen) == 0 {
			lines = append(lines, fmt.Sprintf("%s: not on the page", label))
		}
	}
	return lines
}

// takeRunes returns the first n characters of s.
func takeRunes(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}
