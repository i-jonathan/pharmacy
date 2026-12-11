package service_test

import (
	"net/http"
	"pharmacy/internal/constant"
	"pharmacy/internal/testdb"
	"pharmacy/repository"
	"pharmacy/service"
	"strings"
	"testing"
)

// The bulk product import (T-031) against a real database.

const importHeader = "name,category,cost_price,selling_price,barcode,opening_quantity," +
	"expiry_date,option_1_name,option_1_quantity,option_1_price\n"

func TestImportProductsAgainstTheDatabase(t *testing.T) {
	db := testdb.New(t, 0)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`)
	db.MustExec(`INSERT INTO category (name) VALUES ('Analgesics')`)
	f := &fixture{
		db:  db,
		svc: service.NewInventoryService(repository.NewStore(db)),
		ctx: asUser(constant.EditInventoryPermissionKey),
	}
	if err := db.Get(&f.uid, `SELECT id FROM users LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	existing := f.product(t, "Vitamin C")

	sheet := []byte(importHeader +
		"Paracetamol 500mg,analgesics,250,400,6151,100,2030-06-30,Card of 10,10,3500\n" +
		"Amoxicillin 500mg,Antibiotics,1000,1500,,0,,,,\n" +
		"vitamin c,Vitamins,50,80,,5,,,,\n" +
		"Cough syrup,Antibiotics,700,1100,,12,,,,\n")

	report, err := f.svc.PreviewProductImport(f.ctx, sheet)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.New != 3 || report.Summary.Skip != 1 || report.Summary.NewCategories != 1 {
		t.Fatalf("preview %+v", report.Summary)
	}
	if n := f.count(t, `SELECT count(*) FROM product`); n != 1 {
		t.Fatalf("the preview saved something: %d products", n)
	}

	result, refused, err := f.svc.ImportProducts(f.ctx, sheet, "stock.csv", "key-1", f.uid)
	if err != nil || refused != nil {
		t.Fatalf("import: %v %+v", err, refused)
	}
	if result.Created != 3 || result.Skipped != 1 || result.NewCategories != 1 ||
		result.OpeningStock != 2 || result.ReceivingBatchID == 0 {
		t.Fatalf("result %+v", result)
	}

	var stock struct {
		Stock    int `db:"stock"`
		Category int `db:"category_id"`
		Price    int `db:"selling_price"`
		Options  int `db:"options"`
	}
	err = db.Get(&stock, `
		SELECT iv.stock, p.category_id, pp.selling_price,
			(SELECT count(*) FROM product_price WHERE product_id = p.id) AS options
		FROM product p
		JOIN inventory_view iv ON iv.id = p.id
		JOIN product_price pp ON pp.id = p.default_price_id
		WHERE p.name = 'Paracetamol 500mg'`)
	if err != nil {
		t.Fatal(err)
	}
	var analgesics int
	db.Get(&analgesics, `SELECT id FROM category WHERE name = 'Analgesics'`)
	if stock.Stock != 100 || stock.Category != analgesics || stock.Price != 40000 ||
		stock.Options != 2 {
		t.Fatalf("paracetamol %+v", stock)
	}
	if n := f.count(t, `SELECT count(*) FROM category WHERE name = 'Antibiotics'`); n != 1 {
		t.Fatalf("Antibiotics categories: %d", n)
	}
	if n := f.count(t, `SELECT count(*) FROM product WHERE lower(name) = 'vitamin c'`); n != 1 {
		t.Fatalf("the existing product was imported again: %d", n)
	}
	if n := f.count(t, `SELECT count(*) FROM product_batch WHERE product_id = $1`,
		existing); n != 0 {
		t.Fatalf("the existing product got stock: %d batches", n)
	}
	if n := f.count(t, `
		SELECT count(*) FROM receiving_batch rb JOIN supplier s ON s.id = rb.supplier_id
		WHERE rb.id = $1 AND s.name = $2 AND rb.received_by_id = $3`,
		result.ReceivingBatchID, service.OpeningStockSupplier, f.uid); n != 1 {
		t.Fatal("no opening-stock receipt")
	}
	if n := f.count(t, `SELECT count(*) FROM product
		WHERE name = 'Paracetamol 500mg' AND current_expiry = '2030-06-30'`); n != 1 {
		t.Fatal("current expiry not set")
	}
	if n := f.count(t, `SELECT count(*) FROM audit_log WHERE action = 'products_imported'
		AND details->>'file_name' = 'stock.csv'`); n != 1 {
		t.Fatal("no audit entry")
	}

	// A retry of the same file answers the first result and saves nothing more.
	again, refused, err := f.svc.ImportProducts(f.ctx, sheet, "stock.csv", "key-1", f.uid)
	if err != nil || refused != nil || again != result {
		t.Fatalf("retry: %+v %v %+v", again, err, refused)
	}
	if n := f.count(t, `SELECT count(*) FROM product`); n != 4 {
		t.Fatalf("products after retry: %d", n)
	}

	// Another user resending the same file under the same key is not a retry.
	var other int
	if err := db.Get(&other,
		`INSERT INTO users (username, password) VALUES ('second', 'x') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	_, _, err = f.svc.ImportProducts(f.ctx, sheet, "stock.csv", "key-1", other)
	requireStatus(t, err, http.StatusConflict)
	_, _, err = f.svc.ImportProducts(f.ctx, sheet, "stock.csv", strings.Repeat("k", 101), f.uid)
	requireStatus(t, err, http.StatusBadRequest)

	// The same key with another file is refused.
	zinc := []byte(importHeader + "Zinc,Vitamins,10,20,,,,,,\n")
	_, _, err = f.svc.ImportProducts(f.ctx, zinc, "zinc.csv", "key-1", f.uid)
	requireStatus(t, err, http.StatusConflict)

	// The sheet imported again under a new key: every row is now in the shop.
	_, _, err = f.svc.ImportProducts(f.ctx, sheet, "stock.csv", "key-2", f.uid)
	requireStatus(t, err, http.StatusBadRequest)

	// A sheet with a problem saves nothing and answers the report.
	bad := []byte(importHeader + "Zinc,Vitamins,10,20,,,,,,\nIron,Vitamins,abc,20,,,,,,\n")
	_, refused, err = f.svc.ImportProducts(f.ctx, bad, "bad.csv", "key-3", f.uid)
	if err != nil || refused == nil || refused.Summary.Error != 1 {
		t.Fatalf("bad sheet: %v %+v", err, refused)
	}
	if n := f.count(t, `SELECT count(*) FROM product WHERE name = 'Zinc'`); n != 0 {
		t.Fatal("a refused import saved a product")
	}

	// Without inventory:edit nothing is read or saved.
	_, err = f.svc.PreviewProductImport(asUser(), sheet)
	requireStatus(t, err, http.StatusForbidden)
	_, _, err = f.svc.ImportProducts(asUser(), zinc, "zinc.csv", "key-4", f.uid)
	requireStatus(t, err, http.StatusForbidden)
}
