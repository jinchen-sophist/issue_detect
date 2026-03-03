package prd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

// Fetcher retrieves and converts PRD content to plain text.
type Fetcher struct {
	client        *http.Client
	maxContentLen int
}

// NewFetcher creates a new PRD fetcher.
func NewFetcher(timeoutSecs, maxContentLen int) *Fetcher {
	return &Fetcher{
		client: &http.Client{
			Timeout: time.Duration(timeoutSecs) * time.Second,
		},
		maxContentLen: maxContentLen,
	}
}

// Fetch retrieves the URL and converts HTML to plain text.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("User-Agent", "go-defect-checker/1.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain")

	resp, err := f.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetching %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, rawURL)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(f.maxContentLen*2)))
	if err != nil {
		return "", fmt.Errorf("reading response: %w", err)
	}

	ct := resp.Header.Get("Content-Type")
	var text string
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "xhtml") {
		text = htmlToText(string(body))
	} else {
		text = string(body)
	}

	// Truncate if needed
	if len(text) > f.maxContentLen {
		text = text[:f.maxContentLen]
	}
	return text, nil
}

// htmlToText converts HTML to readable plain text.
func htmlToText(htmlStr string) string {
	doc, err := html.Parse(strings.NewReader(htmlStr))
	if err != nil {
		return htmlStr
	}

	var sb strings.Builder
	var extract func(*html.Node)
	skipTags := map[string]bool{
		"script": true, "style": true, "head": true,
		"nav": true, "footer": true, "header": true,
	}

	extract = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if skipTags[n.Data] {
				return
			}
			// Add newlines around block elements
			switch n.Data {
			case "h1", "h2", "h3", "h4", "h5", "h6":
				sb.WriteString("\n## ")
			case "p", "div", "section", "article", "li":
				sb.WriteString("\n")
			case "br":
				sb.WriteString("\n")
			}
		}
		if n.Type == html.TextNode {
			text := strings.TrimFunc(n.Data, unicode.IsSpace)
			if text != "" {
				sb.WriteString(text)
				sb.WriteString(" ")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			extract(c)
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "h1", "h2", "h3", "h4", "h5", "h6", "p", "div", "tr":
				sb.WriteString("\n")
			}
		}
	}

	extract(doc)

	// Collapse multiple blank lines
	result := sb.String()
	for strings.Contains(result, "\n\n\n") {
		result = strings.ReplaceAll(result, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(result)
}
