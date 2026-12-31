package scraper

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// HKEXBaseURL is the address of HKEXnews, where both the search endpoints
// and the announcement files live.
const HKEXBaseURL = "https://www1.hkexnews.hk"

const (
	hkexFirstRowRange = 100
	hkexMaxRowRange   = 12800
	hkexUserAgent     = "Mozilla/5.0"
	hkexTimeout       = 30 * time.Second
)

// Announcement is one HKEXnews announcement.
type Announcement struct {
	Date  string
	Title string
	URL   string
}

// HKEXScraper lists announcements of a Hong Kong stock from HKEXnews.
// BaseURL is where the search requests go; empty means HKEXBaseURL.
type HKEXScraper struct {
	BaseURL string
}

type hkexStockInfo struct {
	StockID json.Number `json:"stockId"`
	Code    string      `json:"code"`
}

type hkexPrefixResponse struct {
	StockInfo []hkexStockInfo `json:"stockInfo"`
}

type hkexSearchResponse struct {
	Result     json.RawMessage `json:"result"`
	HasNextRow bool            `json:"hasNextRow"`
}

type hkexRow struct {
	DateTime string `json:"DATE_TIME"`
	Title    string `json:"TITLE"`
	FileLink string `json:"FILE_LINK"`
}

// Announcements returns every announcement of the stock code between the
// dates (yyyymmdd), in the order the server gives them (newest first).
//
// The search has no page number: it returns the newest rowRange rows, so the
// range is doubled until no older row is left out.
func (s *HKEXScraper) Announcements(code, fromDate, toDate string) ([]Announcement, error) {
	stockID, err := s.stockID(code)
	if err != nil {
		return nil, err
	}
	for rowRange := hkexFirstRowRange; rowRange <= hkexMaxRowRange; rowRange *= 2 {
		rows, hasMore, err := s.search(stockID, fromDate, toDate, rowRange)
		if err != nil {
			return nil, err
		}
		if !hasMore {
			return toAnnouncements(rows), nil
		}
	}
	return nil, fmt.Errorf("more than %d announcements; use a shorter date range", hkexMaxRowRange)
}

// FilterAnnouncementsByTitle keeps the announcements whose title contains
// every whitespace-separated word of words, ignoring case and order. No words
// keeps every announcement.
func FilterAnnouncementsByTitle(announcements []Announcement, words string) []Announcement {
	wanted := strings.Fields(strings.ToLower(words))
	var matches []Announcement
	for _, a := range announcements {
		title := strings.ToLower(a.Title)
		matched := true
		for _, w := range wanted {
			if !strings.Contains(title, w) {
				matched = false
				break
			}
		}
		if matched {
			matches = append(matches, a)
		}
	}
	return matches
}

func (s *HKEXScraper) baseURL() string {
	if s.BaseURL == "" {
		return HKEXBaseURL
	}
	return s.BaseURL
}

// stockID resolves the HKEXnews internal id of a stock code, which may have
// leading zeros or not.
func (s *HKEXScraper) stockID(code string) (string, error) {
	query := url.Values{}
	query.Set("callback", "cb")
	query.Set("lang", "EN")
	query.Set("type", "A")
	query.Set("name", code)
	query.Set("market", "SEHK")
	body, err := hkexGet(s.baseURL() + "/search/prefix.do?" + query.Encode())
	if err != nil {
		return "", fmt.Errorf("error looking up stock code %s: %w", code, err)
	}

	text := string(body)
	start := strings.Index(text, "(")
	end := strings.LastIndex(text, ")")
	if start < 0 || end <= start {
		return "", fmt.Errorf("unexpected response looking up stock code %s: %q", code, text)
	}
	var prefix hkexPrefixResponse
	if err := json.Unmarshal([]byte(text[start+1:end]), &prefix); err != nil {
		return "", fmt.Errorf("error decoding stock lookup of %s: %w", code, err)
	}

	wanted := padStockCode(code)
	for _, info := range prefix.StockInfo {
		if info.Code == wanted {
			return info.StockID.String(), nil
		}
	}
	return "", fmt.Errorf("stock code %s not found on HKEXnews", wanted)
}

// padStockCode left-pads code with zeros to 5 digits, as Python's zfill.
func padStockCode(code string) string {
	if len(code) >= 5 {
		return code
	}
	return strings.Repeat("0", 5-len(code)) + code
}

// search returns the newest rowRange rows, and whether older ones were left
// out.
func (s *HKEXScraper) search(stockID, fromDate, toDate string, rowRange int) ([]hkexRow, bool, error) {
	query := url.Values{}
	query.Set("sortDir", "0")
	query.Set("sortByOptions", "DateTime")
	query.Set("category", "0")
	query.Set("market", "SEHK")
	query.Set("stockId", stockID)
	query.Set("documentType", "-1")
	query.Set("fromDate", fromDate)
	query.Set("toDate", toDate)
	query.Set("title", "")
	query.Set("searchType", "0")
	query.Set("t1code", "-2")
	query.Set("t2Gcode", "-2")
	query.Set("t2code", "-2")
	query.Set("rowRange", fmt.Sprint(rowRange))
	query.Set("lang", "en")
	body, err := hkexGet(s.baseURL() + "/search/titleSearchServlet.do?" + query.Encode())
	if err != nil {
		return nil, false, fmt.Errorf("error searching announcements: %w", err)
	}

	var response hkexSearchResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, false, fmt.Errorf("error decoding announcements: %w", err)
	}
	rows, err := decodeHKEXResult(response.Result)
	if err != nil {
		return nil, false, err
	}
	return rows, response.HasNextRow, nil
}

// decodeHKEXResult decodes the result field, which is normally a JSON string
// holding JSON, but may be an array, an empty string or null.
func decodeHKEXResult(raw json.RawMessage) ([]hkexRow, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	data := []byte(trimmed)
	if strings.HasPrefix(trimmed, `"`) {
		var inner string
		if err := json.Unmarshal(data, &inner); err != nil {
			return nil, fmt.Errorf("error decoding announcement result: %w", err)
		}
		if inner == "" {
			return nil, nil
		}
		data = []byte(inner)
	}
	var rows []hkexRow
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("error decoding announcement rows: %w", err)
	}
	return rows, nil
}

func toAnnouncements(rows []hkexRow) []Announcement {
	announcements := make([]Announcement, 0, len(rows))
	for _, row := range rows {
		date := row.DateTime
		if len(date) > 10 {
			date = date[:10]
		}
		announcements = append(announcements, Announcement{
			Date:  date,
			Title: row.Title,
			URL:   HKEXBaseURL + row.FileLink,
		})
	}
	return announcements
}

func hkexGet(address string) ([]byte, error) {
	request, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", hkexUserAgent)
	client := &http.Client{Timeout: hkexTimeout}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d from %s", response.StatusCode, address)
	}
	return io.ReadAll(response.Body)
}
