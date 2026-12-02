// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"sync"
)

var templateInlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// dashboardCSP is the Content-Security-Policy of the dashboard pages. Scripts
// load from the Hub itself; the inline scripts of the embedded templates are
// allowed by hash, across every template, because htmx swaps one page's
// content into another page's document. Style attributes stay allowed for
// the server-rendered fallback templates.
var dashboardCSP = sync.OnceValue(func() string {
	return buildDashboardCSP(templateFS)
})

func buildDashboardCSP(files fs.FS) string {
	var hashes []string
	pages, _ := fs.Glob(files, "templates/*.html")
	for _, page := range pages {
		data, err := fs.ReadFile(files, page)
		if err != nil {
			continue // its scripts stay blocked
		}
		for _, match := range templateInlineScript.FindAllSubmatch(data, -1) {
			sum := sha256.Sum256(browserNewlines(match[1]))
			hashes = append(hashes, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
		}
	}
	slices.Sort(hashes)
	scripts := strings.Join(append([]string{"'self'"}, slices.Compact(hashes)...), " ")
	return "default-src 'self'; script-src " + scripts + "; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
		"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
}

// browserNewlines returns script as the browser hashes it. The HTML parser
// turns CRLF and lone CR into LF before a CSP hash is taken, so a template
// checked out with CRLF endings (git autocrlf on Windows) would otherwise
// get a hash no browser ever matches.
func browserNewlines(script []byte) []byte {
	script = bytes.ReplaceAll(script, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(script, []byte("\r"), []byte("\n"))
}
