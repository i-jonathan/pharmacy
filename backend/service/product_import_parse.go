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
	var err error
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		records, err = readXLSX(data)
	case bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}):
		return importSheet{}, badRequest(
			"This is an old Excel file (.xls). Open it in Excel and save it as .xlsx or CSV.",
		)
	default:
		records, lines, err = readCSV(data)
	}
	if err != nil {
		return importSheet{}, err
	}
	return namedRows(records, lines)
}

func readXLSX(data []byte) ([][]string, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, badRequest("This Excel file could not be read. Save it again as .xlsx or CSV.")
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, badRequest("This Excel file has no sheets.")
	}
	// Raw values: a date is its serial number and a price its plain number, whatever the cell's
	// display format, so "₦1,250.00" shown in Excel reads as 1250.
	rows, err := f.GetRows(sheets[0], excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, badRequest("The first sheet of this Excel file could not be read.")
	}
	return rows, nil
}

func readCSV(data []byte) ([][]string, []int, error) {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")) // Excel's "CSV UTF-8" starts with a BOM
	if !utf8.Valid(data) {
		return nil, nil, badRequest(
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
				return nil, nil, badRequest(fmt.Sprintf(
					"Line %d of the file could not be read (a quote mark may be missing).",
					parseErr.Line,
				))
			}
			return nil, nil, badRequest("The file could not be read as CSV.")
		}
		// The reader skips empty lines, so a record's index is not its line.
		line, _ := reader.FieldPos(0)
		records = append(records, record)
		lines = append(lines, line)
	}
	return records, lines, nil
}

// csvDelimiter guesses the separator from the header line: some Excel set-ups save CSV with
// semicolons.
func csvDelimiter(data []byte) rune {
	header, _, _ := bytes.Cut(data, []byte("\n"))
	if bytes.Count(header, []byte(";")) > bytes.Count(header, []byte(",")) {
		return ';'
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
