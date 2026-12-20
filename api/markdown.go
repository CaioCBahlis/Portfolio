package main

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
)

var (
	md = goldmark.New(
		goldmark.WithExtensions(extension.GFM, extension.Typographer),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	)
	// The same policy for the live preview and for what is stored, so what
	// Caio previews is what visitors get. Raw HTML in Markdown is not rendered.
	sanitizer = func() *bluemonday.Policy {
		p := bluemonday.UGCPolicy()
		p.AllowAttrs("id").OnElements("h1", "h2", "h3", "h4", "h5", "h6")
		p.AllowAttrs("loading").Matching(regexp.MustCompile(`^lazy$`)).OnElements("img")
		p.RequireNoFollowOnLinks(false)
		p.RequireNoReferrerOnLinks(true)
		return p
	}()
	nonSlug = regexp.MustCompile(`[^a-z0-9]+`)
)

// renderMarkdown converts Markdown to sanitized HTML.
func renderMarkdown(src string) (string, error) {
	var buf bytes.Buffer
	if err := md.Convert([]byte(src), &buf); err != nil {
		return "", err
	}
	return sanitizer.Sanitize(buf.String()), nil
}

// slugify makes a URL-safe slug, or "" when nothing usable is left.
func slugify(s string) string {
	s = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 80 {
		s = strings.Trim(s[:80], "-")
	}
	return s
}

// readMinutes estimates reading time at about 230 words a minute.
func readMinutes(markdown string) int {
	return max(1, (len(strings.Fields(markdown))+114)/230)
}
