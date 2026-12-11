package service

import (
	"bytes"
	"errors"
	"net/http"
	"pharmacy/httperror"
	"pharmacy/internal/types"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

var importToday = time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)

func mustParse(t *testing.T, data string) importSheet {
	t.Helper()
	sheet, err := parseImportFile([]byte(data))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return sheet
}

func requireBadRequest(t *testing.T, err error, contains string) {
	t.Helper()
	var httpErr *httperror.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %v", err)
	}
	if !strings.Contains(httpErr.Message, contains) {
		t.Fatalf("message %q does not mention %q", httpErr.Message, contains)
	}
}

func TestParseImportCSVNormalizesHeadersAndSkipsBlankLines(t *testing.T) {
	sheet := mustParse(t, "\xEF\xBB\xBF Name ,Cost Price,selling-price,CATEGORY\r\n"+
		"Paracetamol, 250 ,400,Analgesics\r\n,,,\r\n\r\nAmoxil,1000,1500,Antibiotics\r\n")
	want := []string{"name", "cost_price", "selling_price", "category"}
	if strings.Join(sheet.columns, "|") != strings.Join(want, "|") {
		t.Fatalf("columns %v", sheet.columns)
	}
	if len(sheet.rows) != 2 || sheet.rows[1].line != 5 {
		t.Fatalf("rows %+v", sheet.rows)
	}
	if sheet.rows[0].cells["cost_price"] != "250" {
		t.Fatalf("cell not trimmed: %q", sheet.rows[0].cells["cost_price"])
	}
}

func TestParseImportCSVWithSemicolons(t *testing.T) {
	// A blank first line doesn't hide the header's separator.
	sheet := mustParse(t, "\n name;category;cost_price;selling_price\nA;B;1,50;2\n")
	if sheet.rows[0].cells["cost_price"] != "1,50" || !sheet.format.decimalComma {
		t.Fatalf("cells %v, format %+v", sheet.rows[0].cells, sheet.format)
	}
	rows, report, err := checkImportSheet(sheet, emptyCatalog(), importToday)
	if err != nil || report.Summary.Error != 0 || rows[0].product.CostPriceKobo != 150 {
		t.Fatalf("decimal comma: %v %+v", err, report.Rows)
	}
}

func TestImportPriceFormats(t *testing.T) {
	for _, c := range []struct {
		text         string
		decimalComma bool
		kobo         int
	}{
		{"1250", false, 125000}, {"1,250.50", false, 125050}, {"₦14,000", false, 1400000},
		{"NGN 1 250.5", false, 125050}, {"1250,50", true, 125050}, {"1.250,5", true, 125050},
		{"400", true, 40000}, {"12.50", true, 1250}, {"1,250.50", true, 125050},
	} {
		kobo, msg := importPrice(c.text, "Price", c.decimalComma)
		if msg != "" || kobo != c.kobo {
			t.Errorf("%q (comma %v): got %d %q, want %d", c.text, c.decimalComma, kobo, msg, c.kobo)
		}
	}
	// A separator that could mean kobo or thousands is refused, never guessed.
	for _, c := range []struct {
		text         string
		decimalComma bool
	}{
		{"250,5", false}, {"1,25", false}, {"12,50.00", false}, {"1.250,50.1", true},
		{"1,250", true}, {"₦14,000", true}, {"1.250", true},
	} {
		if _, msg := importPrice(c.text, "Price", c.decimalComma); msg != unclearNumber {
			t.Errorf("%q (comma %v): got %q", c.text, c.decimalComma, msg)
		}
	}
}

func TestImportWholeNumberSeparators(t *testing.T) {
	for _, c := range []struct {
		text         string
		decimalComma bool
		want         int
		msg          string
	}{
		{"1,000", false, 1000, ""}, {"1,5", false, 0, unclearNumber},
		{"1.000", true, 0, unclearNumber}, {"2,5", true, 0, "Must be a whole number."},
		{"12", true, 12, ""}, {"1.000,0", true, 1000, ""},
	} {
		got, msg := importWholeNumber(c.text, 0, c.decimalComma)
		if got != c.want || msg != c.msg {
			t.Errorf("%q (comma %v): got %d %q", c.text, c.decimalComma, got, msg)
		}
	}
}

func TestParseImportRefusals(t *testing.T) {
	_, err := parseImportFile(nil)
	requireBadRequest(t, err, "empty")
	_, err = parseImportFile([]byte{0xD0, 0xCF, 0x11, 0xE0, 1, 2})
	requireBadRequest(t, err, ".xls")
	_, err = parseImportFile([]byte("name,category\nCaf\xe9,B\n"))
	requireBadRequest(t, err, "UTF-8")
	_, err = parseImportFile([]byte("name,Name\n"))
	requireBadRequest(t, err, "twice")
	_, err = parseImportFile([]byte("name,category\n\"broken,B\n"))
	requireBadRequest(t, err, "quote")
	_, err = parseImportFile(bytes.Repeat([]byte("a"), MaxProductImportBytes+1))
	requireBadRequest(t, err, "5 MB")

	var big strings.Builder
	big.WriteString("name,category,cost_price,selling_price\n")
	for i := 0; i <= maxProductImportRows; i++ {
		big.WriteString("a,b,1,2\n")
	}
	_, err = parseImportFile([]byte(big.String()))
	requireBadRequest(t, err, "more than 5000")
}

func TestParseImportXLSXReadsRawValues(t *testing.T) {
	f := excelize.NewFile()
	expiry := time.Date(2027, 6, 30, 0, 0, 0, 0, time.UTC)
	rows := [][]any{
		{"Name", "Category", "Cost price", "Selling price", "Opening quantity", "Expiry date"},
		{"Paracetamol", "Analgesics", 1250.5, 2000, 10, expiry},
	}
	for i, row := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		if err := f.SetSheetRow("Sheet1", cell, &row); err != nil {
			t.Fatal(err)
		}
	}
	style, _ := f.NewStyle(&excelize.Style{NumFmt: 4}) // #,##0.00
	_ = f.SetCellStyle("Sheet1", "C2", "C2", style)
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	sheet := mustParse(t, buf.String())
	got := sheet.rows[0].cells
	if got["cost_price"] != "1250.5" || got["opening_quantity"] != "10" {
		t.Fatalf("cells %v", got)
	}
	rowsChecked, report, err := checkImportSheet(sheet, emptyCatalog(), importToday)
	if err != nil || report.Summary.Error > 0 {
		t.Fatalf("check: %v %+v", err, report.Rows)
	}
	if e := rowsChecked[0].expiry; e == nil || !e.Equal(time.Date(2027, 6, 30, 0, 0, 0, 0,
		time.UTC)) {
		t.Fatalf("expiry %v", e)
	}
	if rowsChecked[0].product.CostPriceKobo != 125050 {
		t.Fatalf("cost %d", rowsChecked[0].product.CostPriceKobo)
	}
}

func emptyCatalog() importCatalog {
	return importCatalog{
		categories: map[string]int{}, byName: map[string]bool{}, byBarcode: map[string]bool{},
	}
}

func checkCSV(t *testing.T, catalog importCatalog, body string) ([]checkedRow,
	types.ProductImportReport) {
	t.Helper()
	sheet := mustParse(t, "name,category,cost_price,selling_price,barcode,opening_quantity,"+
		"expiry_date,reorder_level,option_1_name,option_1_quantity,option_1_price,"+
		"option_2_name,option_2_quantity,option_2_price,supplier\n"+body)
	rows, report, err := checkImportSheet(sheet, catalog, importToday)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	return rows, report
}

func problemsOf(row types.ProductImportRow) string {
	var parts []string
	for _, p := range row.Problems {
		parts = append(parts, p.Column+": "+p.Message)
	}
	return strings.Join(parts, "; ")
}

func TestCheckImportGoodRow(t *testing.T) {
	catalog := emptyCatalog()
	catalog.categories["analgesics"] = 4
	rows, report := checkCSV(t, catalog,
		" Paracetamol  500mg ,analgesics ,\"1,250.50\",₦2000,615,30,30/06/2027,5,"+
			"Card of 10,10,NGN 18000,,,,Emzor\n")
	row := rows[0]
	if row.report.Status != types.ProductImportNew {
		t.Fatalf("status %s: %s", row.report.Status, problemsOf(row.report))
	}
	if row.product.Name != "Paracetamol 500mg" || row.report.NewCategory {
		t.Fatalf("row %+v", row.report)
	}
	if row.product.CostPriceKobo != 125050 || row.sellingKobo != 200000 ||
		row.quantity != 30 || row.product.ReorderLevel != 5 {
		t.Fatalf("values %+v sell %d qty %d", row.product, row.sellingKobo, row.quantity)
	}
	if len(row.options) != 1 || row.options[0].QuantityPerUnit != 10 ||
		row.options[0].SellingPriceKobo != 1800000 {
		t.Fatalf("options %+v", row.options)
	}
	if row.expiry == nil || row.expiry.Format("2006-01-02") != "2027-06-30" {
		t.Fatalf("expiry %v", row.expiry)
	}
	if strings.Join(report.IgnoredColumns, ",") != "supplier" {
		t.Fatalf("ignored %v", report.IgnoredColumns)
	}
	if report.Summary.New != 1 || report.Summary.OpeningStock != 1 ||
		report.Summary.NewCategories != 0 {
		t.Fatalf("summary %+v", report.Summary)
	}
}

func TestCheckImportRowProblems(t *testing.T) {
	cases := []struct {
		row, column, message string
	}{
		{",Cat,1,2,,,,,,,,,,,\n", "name", "Required"},
		{"A,,1,2,,,,,,,,,,,\n", "category", "Required"},
		{"A,Cat,,2,,,,,,,,,,,\n", "cost_price", "Required"},
		{"A,Cat,abc,2,,,,,,,,,,,\n", "cost_price", "Not an amount"},
		{"A,Cat,0,2,,,,,,,,,,,\n", "cost_price", "at least ₦0.01"},
		{"A,Cat,-5,2,,,,,,,,,,,\n", "cost_price", "cannot be negative"},
		{"A,Cat,1,99999999,,,,,,,,,,,\n", "selling_price", "too large"},
		{"A,Cat,1,2,,1.5,,,,,,,,,\n", "opening_quantity", "whole number"},
		{"A,Cat,1,2,,-1,,,,,,,,,\n", "opening_quantity", "negative"},
		{"A,Cat,1,2,,5,2026-12-10,,,,,,,,\n", "expiry_date", "passed"},
		{"A,Cat,1,2,,5,31/31/2027,,,,,,,,\n", "expiry_date", "Not a date"},
		{"A,Cat,1,2,,,,x,,,,,,,\n", "reorder_level", "Not a number"},
		{"A,Cat,1,2,,,,,,10,5,,,,\n", "option_1_name", "name"},
		{"A,Cat,1,2,,,,,Pack,,5,,,,\n", "option_1_quantity", "Required"},
		{"A,Cat,1,2,,,,,Pack,0,5,,,,\n", "option_1_quantity", "at least 1"},
		{"A,Cat,1,2,,,,,Pack,2,,,,,\n", "option_1_price", "Required"},
		{"A,Cat,1,2,,,,,base,2,5,,,,\n", "option_1_name", "single-unit"},
		{"A,Cat,1,2,,,,,Pack,2,5,PACK,3,6,\n", "option_2_name", "option 1"},
		{strings.Repeat("x", 256) + ",Cat,1,2,,,,,,,,,,,\n", "name", "255"},
		{"A," + strings.Repeat("c", 41) + ",1,2,,,,,,,,,,,\n", "category", "40"},
	}
	for _, c := range cases {
		rows, report := checkCSV(t, emptyCatalog(), c.row)
		got := rows[0].report
		if got.Status != types.ProductImportError || report.Summary.Error != 1 {
			t.Errorf("%q: status %s", c.row, got.Status)
			continue
		}
		found := false
		for _, p := range got.Problems {
			if p.Column == c.column && strings.Contains(p.Message, c.message) {
				found = true
			}
		}
		if !found {
			t.Errorf("%q: want %s %q, got %s", c.row, c.column, c.message, problemsOf(got))
		}
	}
}

func TestCheckImportExpiryIgnoredWithoutStock(t *testing.T) {
	rows, _ := checkCSV(t, emptyCatalog(), "A,Cat,1,2,,0,2020-01-01,,,,,,,,\n")
	if rows[0].report.Status != types.ProductImportNew || rows[0].expiry != nil {
		t.Fatalf("row %+v", rows[0].report)
	}
}

func TestCheckImportSkipsExistingAndFlagsDuplicates(t *testing.T) {
	catalog := emptyCatalog()
	catalog.byName["paracetamol"] = true
	catalog.byBarcode["111"] = true
	rows, report := checkCSV(t, catalog,
		"PARACETAMOL,Cat,,,,,,,,,,,,,\n"+ // skipped even with blank prices
			"Other,Cat,1,2,111,,,,,,,,,,\n"+
			"Ibuprofen,New Cat,1,2,222,,,,,,,,,,\n"+
			"ibuprofen ,new cat,1,2,,,,,,,,,,,\n"+
			"Aspirin,NEW CAT,1,2,222,,,,,,,,,,\n")
	statuses := []string{}
	for _, r := range rows {
		statuses = append(statuses, r.report.Status)
	}
	want := "skip,skip,new,error,error"
	if strings.Join(statuses, ",") != want {
		t.Fatalf("statuses %v", statuses)
	}
	if !strings.Contains(problemsOf(rows[3].report), "Same name as line 4") ||
		!strings.Contains(problemsOf(rows[4].report), "Same barcode as line 4") {
		t.Fatalf("problems %q / %q", problemsOf(rows[3].report), problemsOf(rows[4].report))
	}
	if strings.Join(report.NewCategories, ",") != "New Cat" || !rows[2].report.NewCategory {
		t.Fatalf("new categories %v", report.NewCategories)
	}
	if report.Summary != (types.ProductImportSummary{New: 1, Skip: 2, Error: 2,
		NewCategories: 1}) {
		t.Fatalf("summary %+v", report.Summary)
	}
}

func TestCheckImportMissingColumns(t *testing.T) {
	sheet := mustParse(t, "name,price\nA,1\n")
	_, _, err := checkImportSheet(sheet, emptyCatalog(), importToday)
	requireBadRequest(t, err, "category, cost_price, selling_price")
	sheet = mustParse(t, "name,category,cost_price,selling_price\n")
	_, _, err = checkImportSheet(sheet, emptyCatalog(), importToday)
	requireBadRequest(t, err, "no products")
}

func TestImportDateFormats(t *testing.T) {
	for text, want := range map[string]string{
		"2027-01-05": "2027-01-05", "05/01/2027": "2027-01-05", "5/1/2027": "2027-01-05",
		"05-01-2027": "2027-01-05", "46387": "2026-12-31", "2026-12-11": "2026-12-11",
	} {
		got, msg := importDate(text, importToday, false)
		if msg != "" || got.Format("2006-01-02") != want {
			t.Errorf("%s: got %v %q, want %s", text, got, msg, want)
		}
	}
	for _, text := range []string{"12", "tomorrow", "2027-13-01", "100000"} {
		if _, msg := importDate(text, importToday, false); msg == "" {
			t.Errorf("%s: accepted", text)
		}
	}
}

func TestImportDate1904(t *testing.T) {
	// 46387 is 2026-12-31 counted from 1900; from 1904 it is four years and a day later.
	got, msg := importDate("46387", importToday, true)
	if msg != "" || got.Format("2006-01-02") != "2031-01-01" {
		t.Fatalf("got %v %q", got, msg)
	}
}

func TestParseImportXLSXStopsAtTheRowLimit(t *testing.T) {
	f := excelize.NewFile()
	w, err := f.NewStreamWriter("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	_ = w.SetRow("A1", []any{"name", "category", "cost_price", "selling_price"})
	for i := 2; i <= maxProductImportRows+50; i++ {
		cell, _ := excelize.CoordinatesToCellName(1, i)
		_ = w.SetRow(cell, []any{"a", "b", 1, 2})
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := f.SetWorkbookProps(&excelize.WorkbookPropsOptions{
		Date1904: func() *bool { v := true; return &v }(),
	}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	rows, date1904, err := readXLSX(buf.Bytes())
	if err != nil || !date1904 || len(rows) != maxProductImportRows+2 {
		t.Fatalf("read %d rows, 1904 %v, %v", len(rows), date1904, err)
	}
	_, err = parseImportFile(buf.Bytes())
	requireBadRequest(t, err, "more than 5000")
}

func TestTemplateHasEveryKnownColumnAndChecksClean(t *testing.T) {
	sheet := mustParse(t, ProductImportTemplate)
	if len(sheet.columns) != len(importKnownColumns) {
		t.Fatalf("columns %v", sheet.columns)
	}
	_, report, err := checkImportSheet(sheet, emptyCatalog(), importToday)
	if err != nil || report.Summary.New != 1 || len(report.IgnoredColumns) != 0 {
		t.Fatalf("template: %v %+v", err, report)
	}
}
