package service

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

// MaxProductImportBytes is the largest spreadsheet the product import reads (T-031).
const MaxProductImportBytes = 5 << 20

// maxProductImportRows is the most product rows one import takes.
const maxProductImportRows = 5000

// importSheet is a spreadsheet read into named cells: the header row's names, normalized, and each
// non-blank row below it with its line number in the sheet (the header is line 1).
type importSheet struct {
	columns []string // normalized header names, in sheet order ("" for a blank header cell)
	rows    []importLine
	format  cellFormat
}

// cellFormat is how the file writes numbers and dates.
type cellFormat struct {
	// decimalComma: a semicolon CSV comes from an Excel set-up that writes 1250,50 for 1250.50.
	decimalComma bool
	// date1904: the workbook counts its date serials from 1904 (older Mac Excel), not 1900.
	date1904 bool
}

type importLine struct {
	line  int
	cells map[string]string // normalized column name -> trimmed cell text
}

// parseImportFile reads a CSV or .xlsx product list. A file it can't read at all is a 400 whose
// message says what to do about it; problems in single rows are left to the row checks.
func parseImportFile(data []byte) (importSheet, error) {
	if len(data) == 0 {
		return importSheet{}, badRequest("The file is empty.")
	}
	if len(data) > MaxProductImportBytes {
		return importSheet{}, badRequest(
			"The file is larger than 5 MB. Split it into smaller files.",
		)
	}
	var records [][]string
	var lines []int // each record's line in the file; nil when it is its index plus one
	var format cellFormat
	var err error
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		records, format.date1904, err = readXLSX(data)
	case bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}):
		return importSheet{}, badRequest(
			"This is an old Excel file (.xls). Open it in Excel and save it as .xlsx or CSV.",
		)
	default:
		records, lines, format.decimalComma, err = readCSV(data)
	}
	if err != nil {
		return importSheet{}, err
	}
	sheet, err := namedRows(records, lines)
	sheet.format = format
	return sheet, err
}

// Unzip limits for an .xlsx: far above what 5,000 products need, far below what a 5 MB zip of
// repeated rows can inflate to. Sheets over the XML limit are read from a temporary file.
const (
	xlsxUnzipLimit    = 64 << 20
	xlsxUnzipXMLLimit = 16 << 20
)

// readXLSX reads the first sheet's rows, stopping once there are more than the import takes (so
// namedRows can say so) rather than reading a huge sheet whole. date1904 is the workbook's date
// system.
func readXLSX(data []byte) (rows [][]string, date1904 bool, err error) {
	unreadable := badRequest("This Excel file could not be read. Save it again as .xlsx or CSV.")
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{
		UnzipSizeLimit: xlsxUnzipLimit, UnzipXMLSizeLimit: xlsxUnzipXMLLimit,
	})
	if err != nil {
		return nil, false, unreadable
	}
	defer f.Close()
	if props, err := f.GetWorkbookProps(); err == nil && props.Date1904 != nil {
		date1904 = *props.Date1904
	}
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, false, badRequest("This Excel file has no sheets.")
	}
	sheetRows, err := f.Rows(sheets[0])
	if err != nil {
		return nil, false, badRequest("The first sheet of this Excel file could not be read.")
	}
	defer sheetRows.Close()
	nonBlank := 0
	for sheetRows.Next() {
		// Raw values: a date is its serial number and a price its plain number, whatever the
		// cell's display format, so "₦1,250.00" shown in Excel reads as 1250.
		row, err := sheetRows.Columns(excelize.Options{RawCellValue: true})
		if err != nil {
			return nil, false, badRequest("The first sheet of this Excel file could not be read.")
		}
		rows = append(rows, row)
		if !blankRecord(row) {
			nonBlank++
			// The header, the most rows the import takes, and one more to refuse on.
			if nonBlank > maxProductImportRows+1 {
				break
			}
		}
	}
	if err := sheetRows.Error(); err != nil {
		return nil, false, badRequest("The first sheet of this Excel file could not be read.")
	}
	return rows, date1904, nil
}

// readCSV reads every record with its line in the file. decimalComma is true for a semicolon
// file, whose numbers use a comma for the decimal point.
func readCSV(data []byte) ([][]string, []int, bool, error) {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")) // Excel's "CSV UTF-8" starts with a BOM
	if !utf8.Valid(data) {
		return nil, nil, false, badRequest(
			"The file isn't a CSV saved as UTF-8. In Excel, choose Save As, then CSV UTF-8, " +
				"or upload the .xlsx file.",
		)
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	reader.Comma = csvDelimiter(data)
	var records [][]string
	var lines []int
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var parseErr *csv.ParseError
			if errors.As(err, &parseErr) {
				return nil, nil, false, badRequest(fmt.Sprintf(
					"Line %d of the file could not be read (a quote mark may be missing).",
					parseErr.Line,
				))
			}
			return nil, nil, false, badRequest("The file could not be read as CSV.")
		}
		// The reader skips empty lines, so a record's index is not its line.
		line, _ := reader.FieldPos(0)
		records = append(records, record)
		lines = append(lines, line)
	}
	return records, lines, reader.Comma == ';', nil
}

// csvDelimiter guesses the separator from the header, the first line that isn't blank: some
// Excel set-ups save CSV with semicolons.
func csvDelimiter(data []byte) rune {
	for len(data) > 0 {
		var line []byte
		line, data, _ = bytes.Cut(data, []byte("\n"))
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if bytes.Count(line, []byte(";")) > bytes.Count(line, []byte(",")) {
			return ';'
		}
		return ','
	}
	return ','
}

// normalizeHeader turns "Cost Price", "cost-price" and " COST_PRICE " into "cost_price".
func normalizeHeader(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return '_'
		}
		return r
	}, name)
	for strings.Contains(name, "__") {
		name = strings.ReplaceAll(name, "__", "_")
	}
	return strings.Trim(name, "_")
}

func namedRows(records [][]string, lines []int) (importSheet, error) {
	lineOf := func(i int) int {
		if lines != nil {
			return lines[i]
		}
		return i + 1
	}
	headerAt := -1
	for i, record := range records {
		if !blankRecord(record) {
			headerAt = i
			break
		}
	}
	if headerAt < 0 {
		return importSheet{}, badRequest("The file has no rows.")
	}
	sheet := importSheet{}
	seen := map[string]bool{}
	for _, cell := range records[headerAt] {
		name := normalizeHeader(cell)
		if name != "" && seen[name] {
			return importSheet{}, badRequest(fmt.Sprintf("The column %q appears twice.", cell))
		}
		seen[name] = true
		sheet.columns = append(sheet.columns, name)
	}
	for i := headerAt + 1; i < len(records); i++ {
		if blankRecord(records[i]) {
			continue
		}
		if len(sheet.rows) == maxProductImportRows {
			return importSheet{}, badRequest(fmt.Sprintf(
				"The file has more than %d products. Split it into smaller files.",
				maxProductImportRows,
			))
		}
		line := importLine{line: lineOf(i), cells: map[string]string{}}
		for j, cell := range records[i] {
			if j < len(sheet.columns) && sheet.columns[j] != "" {
				line.cells[sheet.columns[j]] = strings.TrimSpace(cell)
			}
		}
		sheet.rows = append(sheet.rows, line)
	}
	return sheet, nil
}

func blankRecord(record []string) bool {
	for _, cell := range record {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}
