package main

import (
	"regexp"
	"strings"
	"testing"

	"pharmacy/internal/types"
)

// inlineScript matches a <script> tag with no src: code the page itself carries.
var inlineScript = regexp.MustCompile(`<script(?:\s[^>]*)?>`)

// TestInlineScriptsCarryTheNonce renders each server page and checks every inline script has the
// request's nonce, so the Content-Security-Policy lets it run (T-151).
func TestInlineScriptsCarryTheNonce(t *testing.T) {
	parseTemplates()
	const nonce = "dGVzdC1ub25jZS0xMjM0NQ=="
	pages := map[string]map[string]any{
		"next-dashboard.html": {"Store": types.StandInStoreSettings(), "Nonce": nonce},
		"login-v2.html":       {"StoreName": "Shop", "Nonce": nonce},
		"error.html": {
			"Code":      404,
			"Message":   "Gone",
			"StoreName": "Shop",
			"Nonce":     nonce,
		},
	}
	for page, data := range pages {
		var out strings.Builder
		if err := tmpl.ExecuteTemplate(&out, page, data); err != nil {
			t.Fatalf("%s: %v", page, err)
		}
		for _, tag := range inlineScript.FindAllString(out.String(), -1) {
			if strings.Contains(tag, " src=") {
				continue
			}
			if !strings.Contains(tag, `nonce="`+nonce+`"`) {
				t.Errorf("%s: inline script without the nonce: %s", page, tag)
			}
		}
	}
}

// inlineHandler matches an event handler attribute such as onclick=, which a nonce cannot allow.
var inlineHandler = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)

func TestServerPagesHaveNoInlineEventHandlers(t *testing.T) {
	parseTemplates()
	for _, page := range []string{"next-dashboard.html", "login-v2.html", "error.html"} {
		var out strings.Builder
		if err := tmpl.ExecuteTemplate(&out, page, map[string]any{
			"Store": types.StandInStoreSettings(), "StoreName": "Shop", "Code": 404,
		}); err != nil {
			t.Fatalf("%s: %v", page, err)
		}
		if m := inlineHandler.FindString(out.String()); m != "" {
			t.Errorf("%s has an inline event handler (%q), which the policy blocks", page, m)
		}
	}
}
