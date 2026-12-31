package scraper

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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

var (
	// rawTextOpenPattern finds the opening tag of an element whose content
	// is dropped. The word boundary after the name is checked separately,
	// as Go's \b only knows ASCII word characters.
	rawTextOpenPattern = regexp.MustCompile(`(?i)<(script|style|noscript)`)
	// rawTextClosePatterns find the closing tag of each such element; Go's
	// regexp has no backreference to match it in the opening pattern.
	rawTextClosePatterns = map[string]*regexp.Regexp{
		"script":   regexp.MustCompile(`(?i)</script>`),
		"style":    regexp.MustCompile(`(?i)</style>`),
		"noscript": regexp.MustCompile(`(?i)</noscript>`),
	}
	tagPattern = regexp.MustCompile(`<[^>]+>`)
	// charrefPattern is the pattern Python's html.unescape replaces.
	charrefPattern = regexp.MustCompile(`&(#[0-9]+;?|#[xX][0-9a-fA-F]+;?|[^\t\n\f <&#;]{1,32};?)`)
)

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

// ReadPageText returns the text of the page read from r; see PageText.
func ReadPageText(r io.Reader) (string, error) {
	body, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("error reading page: %w", err)
	}
	return PageText(body), nil
}

// PageText returns the text of an HTML page: the content of script, style
// and noscript elements is dropped, every tag is replaced with a space,
// entities are unescaped and runs of whitespace are collapsed to one space.
// Invalid UTF-8 is replaced with U+FFFD.
func PageText(body []byte) string {
	text := decodeUTF8Replace(body)
	text = removeRawTextElements(text)
	text = tagPattern.ReplaceAllString(text, " ")
	text = unescapeHTML(text)
	return collapsePythonWhitespace(text)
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
			snippet := strings.TrimFunc(takeRunes(text[match[0]:], width), isPythonSpace)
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

// removeRawTextElements replaces each script, style and noscript element,
// with its content, by a space. It does what the Python pattern
// (?is)<(script|style|noscript)\b.*?</\1> does with re.sub.
func removeRawTextElements(s string) string {
	var b strings.Builder
	copied := 0
	pos := 0
	// noClose records the names whose closing tag is missing after an
	// opening tag; it is missing after every later one too.
	noClose := make(map[string]bool)
	for pos < len(s) {
		loc := rawTextOpenPattern.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		start, openEnd := pos+loc[0], pos+loc[1]
		name := strings.ToLower(s[pos+loc[2] : pos+loc[3]])
		next := start + 1

		if r, _ := utf8.DecodeRuneInString(s[openEnd:]); openEnd < len(s) && isPythonWordRune(r) {
			pos = next
			continue
		}
		if noClose[name] {
			pos = next
			continue
		}
		closeLoc := rawTextClosePatterns[name].FindStringIndex(s[openEnd:])
		if closeLoc == nil {
			noClose[name] = true
			pos = next
			continue
		}
		end := openEnd + closeLoc[1]
		b.WriteString(s[copied:start])
		b.WriteString(" ")
		copied = end
		pos = end
	}
	if copied == 0 {
		return s
	}
	b.WriteString(s[copied:])
	return b.String()
}

// isPythonWordRune reports whether r is a word character of Python's re
// module for str patterns.
func isPythonWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

// isPythonSpace reports whether r is whitespace for Python's str.isspace
// and re's \s.
func isPythonSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

// collapsePythonWhitespace replaces each run of whitespace, as Python's \s
// matches it, with one space.
func collapsePythonWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for _, r := range s {
		if isPythonSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
			}
			inSpace = true
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// unescapeHTML replaces character references as Python's html.unescape
// does. Named references are resolved by Go's html package, which shares
// the HTML5 table and the longest-prefix rule for names without a
// semicolon; numeric ones follow Python, which drops control characters
// and noncharacters that Go keeps.
func unescapeHTML(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	return charrefPattern.ReplaceAllStringFunc(s, func(ref string) string {
		if ref[1] != '#' {
			return html.UnescapeString(ref)
		}
		digits := strings.TrimSuffix(ref[2:], ";")
		base := 10
		if digits[0] == 'x' || digits[0] == 'X' {
			digits = digits[1:]
			base = 16
		}
		num, err := strconv.ParseUint(digits, base, 32)
		if err != nil || num > unicode.MaxRune {
			// Too large for a code point, as Python's int would be.
			return "\uFFFD"
		}
		return numericCharref(rune(num))
	})
}

// numericCharref returns the text of the numeric character reference of
// code point r, as Python's html.unescape does.
func numericCharref(r rune) string {
	switch {
	case r == 0:
		return "\uFFFD"
	case r == 0x0d:
		return "\r"
	case r >= 0x80 && r <= 0x9f:
		// Windows-1252 replacements; Go's table is the same as Python's.
		return html.UnescapeString(fmt.Sprintf("&#%d;", r))
	case r >= 0xd800 && r <= 0xdfff:
		return "\uFFFD"
	case r >= 0x01 && r <= 0x08, r == 0x0b, r >= 0x0e && r <= 0x1f, r == 0x7f,
		r >= 0xfdd0 && r <= 0xfdef, r&0xfffe == 0xfffe:
		return ""
	}
	return string(r)
}

// decodeUTF8Replace decodes b as UTF-8, replacing each maximal invalid
// subpart with one U+FFFD, as Python's decode with errors="replace" does.
// Go's strings.ToValidUTF8 replaces a whole run instead.
func decodeUTF8Replace(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) + 16)
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r != utf8.RuneError || size > 1 {
			sb.Write(b[i : i+size])
			i += size
			continue
		}
		sb.WriteRune(utf8.RuneError)
		i += invalidSubpartLength(b[i:])
	}
	return sb.String()
}

// invalidSubpartLength returns the length of the maximal subpart of an
// ill-formed UTF-8 sequence at the start of b: its lead byte plus the
// continuation bytes that could still begin a valid sequence.
func invalidSubpartLength(b []byte) int {
	lead := b[0]
	var need int
	lo, hi := byte(0x80), byte(0xbf)
	switch {
	case lead >= 0xc2 && lead <= 0xdf:
		need = 1
	case lead == 0xe0:
		need, lo = 2, 0xa0
	case lead == 0xed:
		need, hi = 2, 0x9f
	case lead >= 0xe1 && lead <= 0xef:
		need = 2
	case lead == 0xf0:
		need, lo = 3, 0x90
	case lead == 0xf4:
		need, hi = 3, 0x8f
	case lead >= 0xf1 && lead <= 0xf3:
		need = 3
	default:
		return 1
	}
	n := 1
	for ; n <= need && n < len(b); n++ {
		c := b[n]
		if n == 1 {
			if c < lo || c > hi {
				break
			}
		} else if c < 0x80 || c > 0xbf {
			break
		}
	}
	return n
}
