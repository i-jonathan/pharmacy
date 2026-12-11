package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/model"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jmoiron/sqlx"
	"github.com/xuri/excelize/v2"
)

// Bulk product import (T-031). A sheet is checked row by row against the products and
// categories already in the shop; the preview only reports, and the import saves every new
// product, its prices and its opening stock in one transaction, or nothing.

// OpeningStockSupplier is the supplier the opening stock of imported products is received from.
const OpeningStockSupplier = "Opening stock (import)"

// ProductImportTemplate is the CSV a shop downloads to fill in.
const ProductImportTemplate = "name,category,cost_price,selling_price,barcode,manufacturer," +
	"reorder_level,opening_quantity,expiry_date,option_1_name,option_1_quantity," +
	"option_1_price,option_2_name,option_2_quantity,option_2_price,option_3_name," +
	"option_3_quantity,option_3_price\r\n" +
	"Paracetamol 500mg tablets,Analgesics,250,400,6151100001234,Emzor,20,100,2027-06-30," +
	"Card of 10,10,350,,,,,,\r\n"

const maxImportPriceOptions = 3

var importRequiredColumns = []string{"name", "category", "cost_price", "selling_price"}

var importKnownColumns = func() map[string]bool {
	known := map[string]bool{}
	for _, name := range strings.Split(strings.TrimSpace(strings.SplitN(
		ProductImportTemplate, "\r\n", 2)[0]), ",") {
		known[name] = true
	}
	return known
}()

// importCatalog is what a sheet is checked against: the shop's categories and products, keyed
// by importKey.
type importCatalog struct {
	categories map[string]int // name key -> id
	byName     map[string]bool
	byBarcode  map[string]bool
}

// checkedRow is a sheet row with its values parsed, ready to save when it has no problems.
type checkedRow struct {
	report      types.ProductImportRow
	product     model.Product
	categoryKey string
	sellingKobo int
	options     []model.ProductPrice
	quantity    int
	expiry      *time.Time
}

// importKey compares names the way a person would: case and extra spaces don't matter.
func importKey(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

// checkImportSheet checks every row. A sheet missing a required column is a 400; everything
// else is reported per row.
func checkImportSheet(
	sheet importSheet, catalog importCatalog, today time.Time,
) ([]checkedRow, types.ProductImportReport, error) {
	present := map[string]bool{}
	report := types.ProductImportReport{
		Rows: []types.ProductImportRow{}, IgnoredColumns: []string{}, NewCategories: []string{},
	}
	for _, column := range sheet.columns {
		present[column] = true
		if column != "" && !importKnownColumns[column] {
			report.IgnoredColumns = append(report.IgnoredColumns, column)
		}
	}
	var missing []string
	for _, column := range importRequiredColumns {
		if !present[column] {
			missing = append(missing, column)
		}
	}
	if len(missing) > 0 {
		return nil, report, badRequest(fmt.Sprintf(
			"The file has no %s column. Download the template to see the columns it needs.",
			strings.Join(missing, ", "),
		))
	}
	if len(sheet.rows) == 0 {
		return nil, report, badRequest("The file has a header row but no products.")
	}

	rows := make([]checkedRow, len(sheet.rows))
	firstByName := map[string]int{}
	firstByBarcode := map[string]int{}
	newCategories := map[string]bool{}
	for i, line := range sheet.rows {
		row := checkImportRow(line, catalog, today, sheet.format)
		if row.report.Status != types.ProductImportSkip {
			// The same product twice in one sheet is a mistake to fix, not a skip: which row
			// is right can't be told.
			if key := importKey(row.product.Name); key != "" {
				if first, ok := firstByName[key]; ok {
					row.problem("name", fmt.Sprintf("Same name as line %d.", first))
				} else {
					firstByName[key] = line.line
				}
			}
			if barcode := *row.product.Barcode; barcode != "" {
				if first, ok := firstByBarcode[barcode]; ok {
					row.problem("barcode", fmt.Sprintf("Same barcode as line %d.", first))
				} else {
					firstByBarcode[barcode] = line.line
				}
			}
		}
		if row.report.Status == types.ProductImportNew && row.report.NewCategory &&
			!newCategories[row.categoryKey] {
			newCategories[row.categoryKey] = true
			report.NewCategories = append(report.NewCategories, row.report.Category)
		}
		rows[i] = row
	}
	for _, row := range rows {
		report.Rows = append(report.Rows, row.report)
		switch row.report.Status {
		case types.ProductImportNew:
			report.Summary.New++
			if row.quantity > 0 {
				report.Summary.OpeningStock++
			}
		case types.ProductImportSkip:
			report.Summary.Skip++
		default:
			report.Summary.Error++
		}
	}
	report.Summary.NewCategories = len(report.NewCategories)
	return rows, report, nil
}

func (r *checkedRow) problem(column, message string) {
	r.report.Status = types.ProductImportError
	r.report.Problems = append(r.report.Problems, types.ProductImportProblem{
		Column: column, Message: message,
	})
}

func checkImportRow(
	line importLine, catalog importCatalog, today time.Time, format cellFormat,
) checkedRow {
	cell := func(name string) string { return line.cells[name] }
	name := strings.Join(strings.Fields(cell("name")), " ")
	category := strings.Join(strings.Fields(cell("category")), " ")
	barcode := cell("barcode")
	manufacturer := cell("manufacturer")
	row := checkedRow{
		report: types.ProductImportRow{
			Line: line.line, Name: name, Category: category,
			Status: types.ProductImportNew, Problems: []types.ProductImportProblem{},
		},
		product: model.Product{Name: name, Barcode: &barcode, Manufacturer: &manufacturer},
	}

	checkText := func(column, value string, required bool, limit int) {
		switch {
		case value == "" && required:
			row.problem(column, "Required.")
		case utf8.RuneCountInString(value) > limit:
			row.problem(column, fmt.Sprintf("Longer than %d characters.", limit))
		}
	}
	checkText("name", name, true, 255)
	checkText("category", category, true, 40)
	checkText("barcode", barcode, false, 255)
	checkText("manufacturer", manufacturer, false, 255)

	// A product already in the shop is left alone, whatever else the row says.
	if barcode != "" && catalog.byBarcode[barcode] {
		row.report.Status = types.ProductImportSkip
		row.report.SkipReason = "A product with this barcode is already in the shop."
		row.report.Problems = []types.ProductImportProblem{}
		return row
	}
	if name != "" && catalog.byName[importKey(name)] {
		row.report.Status = types.ProductImportSkip
		row.report.SkipReason = "A product with this name is already in the shop."
		row.report.Problems = []types.ProductImportProblem{}
		return row
	}

	if category != "" {
		row.categoryKey = importKey(category)
		_, known := catalog.categories[row.categoryKey]
		row.report.NewCategory = !known
	}

	comma := format.decimalComma
	if kobo, msg := importPrice(cell("cost_price"), "Cost price", comma); msg != "" {
		row.problem("cost_price", msg)
	} else {
		row.product.CostPriceKobo = kobo
	}
	if kobo, msg := importPrice(cell("selling_price"), "Selling price", comma); msg != "" {
		row.problem("selling_price", msg)
	} else {
		row.sellingKobo = kobo
	}

	if n, msg := importWholeNumber(cell("reorder_level"), 0, comma); msg != "" {
		row.problem("reorder_level", msg)
	} else {
		row.product.ReorderLevel = n
	}
	if n, msg := importWholeNumber(cell("opening_quantity"), 0, comma); msg != "" {
		row.problem("opening_quantity", msg)
	} else {
		row.quantity = n
		row.report.OpeningQuantity = n
	}
	// An expiry only matters with stock to put it on; without one it is ignored, so a sheet
	// that lists the expiry of items out of stock today still imports.
	if text := cell("expiry_date"); text != "" && row.quantity > 0 {
		expiry, msg := importDate(text, today, format.date1904)
		if msg != "" {
			row.problem("expiry_date", msg)
		} else {
			row.expiry = &expiry
		}
	}

	optionNames := map[string]int{importKey(constant.DefaultPriceName): 0}
	for n := 1; n <= maxImportPriceOptions; n++ {
		prefix := fmt.Sprintf("option_%d_", n)
		optName := strings.Join(strings.Fields(cell(prefix+"name")), " ")
		qtyText, priceText := cell(prefix+"quantity"), cell(prefix+"price")
		if optName == "" && qtyText == "" && priceText == "" {
			continue
		}
		option := model.ProductPrice{Name: optName}
		ok := true
		switch {
		case optName == "":
			row.problem(prefix+"name", "Give the price option a name, e.g. Card of 10.")
			ok = false
		case utf8.RuneCountInString(optName) > 40:
			row.problem(prefix+"name", "Longer than 40 characters.")
			ok = false
		default:
			if other, taken := optionNames[importKey(optName)]; taken {
				if other == 0 {
					row.problem(prefix+"name", fmt.Sprintf(
						"%q is the name of the single-unit price; choose another.",
						constant.DefaultPriceName,
					))
				} else {
					row.problem(prefix+"name", fmt.Sprintf("Same name as option %d.", other))
				}
				ok = false
			}
			optionNames[importKey(optName)] = n
		}
		qty, msg := importWholeNumber(qtyText, -1, comma)
		switch {
		case msg != "":
			row.problem(prefix+"quantity", msg)
			ok = false
		case qty < 1:
			row.problem(prefix+"quantity", "How many units the option holds, at least 1.")
			ok = false
		default:
			option.QuantityPerUnit = qty
		}
		kobo, msg := importPrice(priceText, "Price", format.decimalComma)
		if msg != "" {
			row.problem(prefix+"price", msg)
			ok = false
		} else {
			option.SellingPriceKobo = kobo
		}
		if ok {
			row.options = append(row.options, option)
		}
	}
	row.report.PriceOptions = len(row.options)
	return row
}

// Numbers as people type them. pointNumber: 1250, 1250.50, 1,250.50 (commas only between
// thousands). In a semicolon CSV, whose Excel writes a decimal comma, commaNumber: 1250,50 and
// 1.250,50, plus plain point decimals (12.50) and 1,250.50, which can't be misread either.
var (
	pointNumber = regexp.MustCompile(`^(\d+|\d{1,3}(,\d{3})+)(\.\d+)?$`)
	commaNumber = regexp.MustCompile(`^(\d+(,(\d{1,2}|\d{4,}))?|\d{1,3}(\.\d{3})+,\d+)$`)
	plainPoint  = regexp.MustCompile(`^(\d+\.(\d{1,2}|\d{4,})|\d{1,3}(,\d{3})+\.\d+)$`)
)

// unclearNumber is the problem for a separator that could mean either thing, such as 250,5 in a
// comma-separated file or 1,250 in a semicolon one: guessing wrong would change it a thousandfold.
const unclearNumber = "Unclear number: write it without thousands separators, " +
	"with a point before any decimals, e.g. 1250.50."

// numberText turns a typed number into one strconv can read, or answers ok false when its commas
// or points could mean thousands or decimals. Text that isn't a number at all passes through for
// the caller to refuse.
func numberText(text string, decimalComma bool) (string, bool) {
	switch {
	case !decimalComma && pointNumber.MatchString(text):
		return strings.ReplaceAll(text, ",", ""), true
	case decimalComma && commaNumber.MatchString(text):
		return strings.ReplaceAll(strings.ReplaceAll(text, ".", ""), ",", "."), true
	case decimalComma && plainPoint.MatchString(text):
		return strings.ReplaceAll(text, ",", ""), true
	case strings.ContainsAny(text, ",") ||
		decimalComma && strings.Contains(text, ".") && !strings.ContainsAny(text, "eE"):
		return "", false
	}
	return text, true
}

// importPrice reads a naira amount as typed in a sheet ("1,250.50", "₦1250", "NGN 400") into
// kobo with the till's own rounding. It answers a problem message, "" when fine.
func importPrice(text, what string, decimalComma bool) (int, string) {
	if text == "" {
		return 0, "Required."
	}
	cleaned := strings.TrimSpace(text)
	cleaned = strings.TrimPrefix(cleaned, "₦")
	if len(cleaned) >= 3 && strings.EqualFold(cleaned[:3], "NGN") {
		cleaned = cleaned[3:]
	}
	cleaned, ok := numberText(strings.ReplaceAll(cleaned, " ", ""), decimalComma)
	if !ok {
		return 0, unclearNumber
	}
	naira, err := strconv.ParseFloat(cleaned, 64)
	if err != nil || math.IsNaN(naira) || math.IsInf(naira, 0) {
		return 0, "Not an amount in naira."
	}
	kobo, err := positivePriceKobo(what, naira)
	if err != nil {
		var httpErr *httperror.HTTPError
		if errors.As(err, &httpErr) {
			return 0, httpErr.Message + "."
		}
		return 0, "Not an amount in naira."
	}
	return kobo, ""
}

// importWholeNumber reads a count. An empty cell is fallback; -1 as fallback makes it required.
func importWholeNumber(text string, fallback int, decimalComma bool) (int, string) {
	if text == "" {
		if fallback < 0 {
			return 0, "Required."
		}
		return fallback, ""
	}
	cleaned, ok := numberText(strings.ReplaceAll(text, " ", ""), decimalComma)
	if !ok {
		return 0, unclearNumber
	}
	value, err := strconv.ParseFloat(cleaned, 64)
	switch {
	case err != nil || math.IsNaN(value) || math.IsInf(value, 0):
		return 0, "Not a number."
	case value != math.Trunc(value):
		return 0, "Must be a whole number."
	case value < 0:
		return 0, "Cannot be negative."
	case value > 1_000_000:
		return 0, "Too large (the most is 1,000,000)."
	}
	return int(value), ""
}

// importDate reads an expiry as YYYY-MM-DD, DD/MM/YYYY (the order used in Nigeria) or an Excel
// date number. A date before today is refused, as in receiving.
func importDate(text string, today time.Time, date1904 bool) (time.Time, string) {
	var date time.Time
	var err error
	if serial, numErr := strconv.ParseFloat(text, 64); numErr == nil {
		// Excel counts days from 1900 (or 1904); 20000 is 1954 and 80000 is 2119.
		if serial < 20000 || serial > 80000 {
			return time.Time{}, "Not a date. Use YYYY-MM-DD, e.g. 2027-06-30."
		}
		date, err = excelize.ExcelDateToTime(serial, date1904)
	} else {
		date, err = time.Parse("2006-01-02", text)
		if err != nil {
			date, err = time.Parse("2/1/2006", strings.ReplaceAll(text, "-", "/"))
		}
	}
	if err != nil {
		return time.Time{}, "Not a date. Use YYYY-MM-DD, e.g. 2027-06-30."
	}
	date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	todayDate := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if date.Before(todayDate) {
		return time.Time{}, "This date has passed."
	}
	return date, ""
}

// PreviewProductImport checks a sheet without saving anything.
func (s *inventoryService) PreviewProductImport(
	ctx context.Context, data []byte,
) (types.ProductImportReport, error) {
	if !HasPermission(ctx, constant.EditInventoryPermissionKey) {
		return types.ProductImportReport{}, httperror.Forbidden("You can't import products.", nil)
	}
	sheet, err := parseImportFile(data)
	if err != nil {
		return types.ProductImportReport{}, err
	}
	var report types.ProductImportReport
	err = s.inTx(ctx, "failed to read the shop's products", func(tx *sqlx.Tx) error {
		catalog, err := s.importCatalog(ctx, tx)
		if err != nil {
			return err
		}
		_, report, err = checkImportSheet(sheet, catalog, time.Now())
		return err
	})
	return report, err
}

// ImportProducts saves every new product of a sheet with no problems. A sheet with problems is
// refused (saved false) with the same report as the preview. key is the retry key: the same user
// resending the same file under it gets the first result; another file or another user is 409
// already_saved.
func (s *inventoryService) ImportProducts(
	ctx context.Context, data []byte, fileName, key string, userID int,
) (types.ProductImportResult, *types.ProductImportReport, error) {
	if !HasPermission(ctx, constant.EditInventoryPermissionKey) {
		return types.ProductImportResult{}, nil, httperror.Forbidden(
			"You can't import products.", nil,
		)
	}
	key = strings.Join(strings.Fields(key), " ")
	if key == "" {
		return types.ProductImportResult{}, nil, badRequest("A retry key is required.")
	}
	if len(key) > 100 {
		return types.ProductImportResult{}, nil, badRequest(
			"The retry key is too long (the most is 100 characters).",
		)
	}
	sheet, err := parseImportFile(data)
	if err != nil {
		return types.ProductImportResult{}, nil, err
	}
	sum := sha256.Sum256(data)
	fileHash := hex.EncodeToString(sum[:])

	var result types.ProductImportResult
	var refused *types.ProductImportReport
	var expiries map[int]time.Time
	err = s.inTx(ctx, "failed to save the import", func(tx *sqlx.Tx) error {
		// One import at a time, so two saves of the same sheet can't both create its products.
		if err := s.repo.LockProductImportTx(ctx, tx); err != nil {
			return httperror.ServerError("failed to start the import", err)
		}
		earlier, found, err := s.repo.FindProductImportTx(ctx, tx, key)
		if err != nil {
			return httperror.ServerError("failed to check the retry key", err)
		}
		if found {
			// Only the same user resending the same file is a retry.
			if earlier.FileHash != fileHash || earlier.UserID != userID {
				msg := "This import was already saved with another file."
				if earlier.UserID != userID {
					msg = "This import was already saved by someone else."
				}
				e := httperror.Conflict(msg, nil)
				e.Reason = "already_saved"
				return e
			}
			result = earlier.Result
			return nil
		}
		catalog, err := s.importCatalog(ctx, tx)
		if err != nil {
			return err
		}
		rows, report, err := checkImportSheet(sheet, catalog, time.Now())
		if err != nil {
			return err
		}
		if report.Summary.Error > 0 {
			refused = &report
			return nil
		}
		if report.Summary.New == 0 {
			return badRequest(
				"Every product in the file is already in the shop. Nothing to import.",
			)
		}
		result, expiries, err = s.saveImport(ctx, tx, rows, catalog, report, userID)
		if err != nil {
			return err
		}
		return s.audit(ctx, tx, userID, "inventory", result.ReceivingBatchID,
			"products_imported", "", map[string]any{
				"key": key, "file_hash": fileHash, "file_name": importFileName(fileName),
				"result": result,
			})
	})
	if err != nil || refused != nil {
		return types.ProductImportResult{}, refused, err
	}
	// As receiving does: the product's nearest expiry is kept outside the transaction.
	for productID, expiry := range expiries {
		if err := s.repo.UpdateProductCurrentExpiryAfterReceiving(
			ctx, productID, expiry,
		); err != nil {
			log.Printf("import: current expiry of product %d: %v", productID, err)
		}
	}
	return result, nil, nil
}

// importFileName keeps the file's name for the audit entry, short and on one line.
func importFileName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if utf8.RuneCountInString(name) > 120 {
		name = string([]rune(name)[:120])
	}
	return name
}

func (s *inventoryService) importCatalog(ctx context.Context, tx *sqlx.Tx) (importCatalog, error) {
	catalog := importCatalog{
		categories: map[string]int{}, byName: map[string]bool{}, byBarcode: map[string]bool{},
	}
	categories, err := s.repo.FetchCategoriesTx(ctx, tx)
	if err != nil {
		return catalog, httperror.ServerError("failed to read categories", err)
	}
	// The oldest category wins when two have the same name.
	sort.Slice(categories, func(i, j int) bool { return categories[i].ID < categories[j].ID })
	for _, c := range categories {
		if _, ok := catalog.categories[importKey(c.Name)]; !ok {
			catalog.categories[importKey(c.Name)] = c.ID
		}
	}
	products, err := s.repo.FetchProductKeysTx(ctx, tx)
	if err != nil {
		return catalog, httperror.ServerError("failed to read products", err)
	}
	for _, p := range products {
		catalog.byName[importKey(p.Name)] = true
		if barcode := strings.TrimSpace(p.Barcode); barcode != "" {
			catalog.byBarcode[barcode] = true
		}
	}
	return catalog, nil
}

func (s *inventoryService) saveImport(
	ctx context.Context, tx *sqlx.Tx, rows []checkedRow, catalog importCatalog,
	report types.ProductImportReport, userID int,
) (types.ProductImportResult, map[int]time.Time, error) {
	result := types.ProductImportResult{
		Skipped: report.Summary.Skip, NewCategories: report.Summary.NewCategories,
	}
	for _, name := range report.NewCategories {
		id, err := s.repo.CreateCategoryTx(ctx, tx, name)
		if err != nil {
			return result, nil, httperror.ServerError("failed to create a category", err)
		}
		catalog.categories[importKey(name)] = id
	}

	var batches []model.ProductBatch
	expiries := map[int]time.Time{}
	for _, row := range rows {
		if row.report.Status != types.ProductImportNew {
			continue
		}
		product := row.product
		product.CategoryID = catalog.categories[row.categoryKey]
		productID, err := s.repo.CreateProductTx(ctx, tx, product)
		if err != nil {
			return result, nil, httperror.ServerError("failed to create a product", err)
		}
		priceID, err := s.repo.CreateProductPriceTx(ctx, tx, model.ProductPrice{
			Name: constant.DefaultPriceName, ProductID: productID, QuantityPerUnit: 1,
			SellingPriceKobo: row.sellingKobo,
		})
		if err != nil {
			return result, nil, httperror.ServerError("failed to create a price", err)
		}
		if err = s.repo.UpdateProductDefaultPriceTx(ctx, tx, priceID, productID); err != nil {
			return result, nil, httperror.ServerError("failed to set a default price", err)
		}
		for _, option := range row.options {
			option.ProductID = productID
			if _, err = s.repo.CreateProductPriceTx(ctx, tx, option); err != nil {
				return result, nil, httperror.ServerError("failed to create a price option", err)
			}
		}
		result.Created++
		if row.quantity > 0 {
			batches = append(batches, model.ProductBatch{
				ProductID: productID, PriceID: priceID, Quantity: row.quantity,
				CostPriceKobo: product.CostPriceKobo, ExpiryDate: row.expiry,
			})
			if row.expiry != nil {
				expiries[productID] = *row.expiry
			}
		}
	}
	if len(batches) == 0 {
		return result, expiries, nil
	}

	supplier, err := s.repo.FindOrCreateSupplierTx(ctx, tx, OpeningStockSupplier)
	if err != nil {
		return result, nil, httperror.ServerError("failed to record the opening stock", err)
	}
	batchID, err := s.repo.CreateReceivingBatchTx(ctx, tx, model.ReceivingBatch{
		SupplierName: supplier.Name, SupplierID: &supplier.ID, ReceviedByID: userID,
	})
	if err != nil || batchID == 0 {
		return result, nil, httperror.ServerError("failed to record the opening stock", err)
	}
	for i := range batches {
		batches[i].ReceivingBatchID = batchID
	}
	saved, err := s.repo.BulkCreateProductBatchTx(ctx, tx, batches)
	if err != nil {
		return result, nil, httperror.ServerError("failed to record the opening stock", err)
	}
	movements := make([]model.StockMovement, len(saved))
	for i, batch := range saved {
		movements[i] = model.StockMovement{
			ProductID: batch.ProductID, Quantity: batch.Quantity, ReferenceID: batch.ID,
			MovementType: model.MovementTypeInPurchase,
		}
	}
	if err = s.repo.BulkCreateStockMovementTx(ctx, tx, movements); err != nil {
		return result, nil, httperror.ServerError("failed to record the opening stock", err)
	}
	result.OpeningStock = len(batches)
	result.ReceivingBatchID = batchID
	return result, expiries, nil
}
