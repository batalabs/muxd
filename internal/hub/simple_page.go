// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

// simplePageHead opens a focused single-task Hub page. Templates that use it
// must define a "title" template. There is no inline theme script because
// simplePageCSP forbids scripts; the stylesheet follows the system theme.
const simplePageHead = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{template "title" .}} · muxd Hub</title>
<link rel="stylesheet" href="/static/style.css"><link rel="icon" type="image/png" sizes="32x32" href="/static/favicon-32x32.png">
</head><body><div class="simple-page">
<header class="simple-header"><a class="brand" href="/"><img src="/static/favicon-32x32.png" width="24" height="24" alt=""><span>muxd</span></a></header>
<main class="simple-body">
`

// simplePageFoot closes a page opened with simplePageHead.
const simplePageFoot = `
</main></div></body></html>`

// simplePageCSP allows only same-origin styles, fonts and images (plus the
// data: SVG icons embedded in style.css). Scripts stay blocked.
const simplePageCSP = "default-src 'none'; style-src 'self'; font-src 'self'; img-src 'self' data:; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
