package main

import (
	"encoding/json"
	"strings"
	"testing"

	"pharmacy/internal/types"
)

// The three server pages show the store's name (T-030), escaped for HTML and for the script
// that hands the details to the app.
func TestPagesShowTheStoreName(t *testing.T) {
	parseTemplates()
	store := types.StoreSettings{
		Name: "Ada & Sons <Pharmacy>", Address: "12 Allen Avenue", Phone: "0803 123 4567",
		ReceiptFooter: "Thank you",
	}
	escaped := "Ada &amp; Sons &lt;Pharmacy&gt;"
	// json.Marshal writes <, > and & as \u escapes, so the name can't close the script.
	jsonName, _ := json.Marshal(store.Name)
	if strings.ContainsAny(string(jsonName), "<>&") {
		t.Fatalf("name not escaped for a script: %s", jsonName)
	}

	cases := []struct {
		page string
		data map[string]any
		want []string
	}{
		{"next-dashboard.html", map[string]any{"Title": "", "Store": store},
			[]string{"<title>" + escaped + "</title>", `"name":` + string(jsonName),
				`"receipt_footer":"Thank you"`}},
		{"next-dashboard.html", map[string]any{"Title": "Sales", "Store": store},
			[]string{"<title>Sales | " + escaped + "</title>"}},
		{
			"login-v2.html",
			map[string]any{"StoreName": store.Name},
			[]string{
				"<title>Sign in | " + escaped + "</title>",
				`data-store-name="` + escaped + `"`,
			},
		},
		{"error.html", map[string]any{"Code": 404, "Message": "Gone", "StoreName": store.Name},
			[]string{"| " + escaped, "<span>" + escaped + "</span>"}},
	}
	for _, c := range cases {
		var out strings.Builder
		if err := tmpl.ExecuteTemplate(&out, c.page, c.data); err != nil {
			t.Fatalf("%s: %v", c.page, err)
		}
		html := out.String()
		for _, want := range c.want {
			if !strings.Contains(html, want) {
				t.Errorf("%s: missing %q", c.page, want)
			}
		}
		if strings.Contains(html, "Primocrest") {
			t.Errorf("%s: still names Primocrest", c.page)
		}
	}
}
