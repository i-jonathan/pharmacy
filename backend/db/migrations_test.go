package db_test

import (
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"

	"pharmacy/internal/testdb"
)

// The purchase order migration reshapes live data (it backfills suppliers from receipts), so it
// is exercised against the schema as production has it: everything up to 39 applied, with
// receipts already in place.
const (
	purchaseOrderMigration   = 40
	auditLogMigration        = 41
	approvalMigration        = 42
	permissionsMigration     = 43
	stockAdjustmentMigration = 44
	movementIndexMigration   = 45
	requestHashMigration     = 46
	customerMigration        = 47
	overReceiptMigration     = 48
	salesCustomerMigration   = 49
	saleOldCustomerMigration = 50
	healthCheckMigration     = 51
)

func count(t *testing.T, db *sqlx.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.Get(&n, query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func mustFail(t *testing.T, db *sqlx.DB, wantInError, query string, args ...any) {
	t.Helper()
	_, err := db.Exec(query, args...)
	if err == nil {
		t.Fatalf("expected %q to fail", query)
	}
	if wantInError != "" && !strings.Contains(err.Error(), wantInError) {
		t.Fatalf("expected error containing %q, got %v", wantInError, err)
	}
}

func seedReceipts(t *testing.T, db *sqlx.DB) {
	t.Helper()
	db.MustExec(`INSERT INTO users (username, password) VALUES ('legacy', 'x')`)
	db.MustExec(`
		INSERT INTO receiving_batch (supplier_name, received_by_id)
		SELECT name, (SELECT id FROM users LIMIT 1)
		FROM unnest(ARRAY['Emzor', 'emzor ', 'Emzor', 'Fidson', '  FIDSON', '']) AS name`)
}

func TestPurchaseOrderMigrationBackfillsSuppliers(t *testing.T) {
	db := testdb.New(t, purchaseOrderMigration-1)
	seedReceipts(t, db)
	testdb.Migrate(t, db, purchaseOrderMigration-1, purchaseOrderMigration)

	var suppliers []string
	if err := db.Select(&suppliers, `SELECT name FROM supplier ORDER BY name`); err != nil {
		t.Fatal(err)
	}
	// Spellings differing only by case or spaces collapse into one supplier. The most used
	// spelling wins; with a tie the C-collation order decides.
	if len(suppliers) != 2 || suppliers[0] != "Emzor" || suppliers[1] != "FIDSON" {
		t.Fatalf("unexpected suppliers: %q", suppliers)
	}

	if n := count(t, db, `SELECT count(*) FROM receiving_batch WHERE supplier_id IS NULL`); n != 1 {
		t.Fatalf("only the blank-named receipt should stay unlinked, got %d", n)
	}
	if n := count(t, db, `
		SELECT count(*) FROM receiving_batch rb JOIN supplier s ON s.id = rb.supplier_id
		WHERE lower(btrim(rb.supplier_name)) = lower(btrim(s.name))`); n != 5 {
		t.Fatalf("receipts should link to the supplier with their name, got %d", n)
	}
	if n := count(t, db, `SELECT count(*) FROM receiving_batch`); n != 6 {
		t.Fatalf("no receipt may be lost, got %d", n)
	}
	var original string
	if err := db.Get(
		&original, `SELECT supplier_name FROM receiving_batch WHERE supplier_name LIKE '  %'`,
	); err != nil ||
		original != "  FIDSON" {
		t.Fatalf("the name written on a receipt must not be rewritten: %q %v", original, err)
	}
}

func TestPurchaseOrderMigrationConstraints(t *testing.T) {
	db := testdb.New(t, 0)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('u', 'x')`)

	db.MustExec(`INSERT INTO supplier (name) VALUES ('Emzor')`)
	mustFail(t, db, "supplier_name_unique_idx", `INSERT INTO supplier (name) VALUES ('  EMZOR ')`)
	mustFail(t, db, "", `INSERT INTO supplier (name) VALUES ('   ')`)

	mustFail(
		t,
		db,
		"purchase_order_status_check",
		`INSERT INTO purchase_order (status) VALUES ('bogus')`,
	)
	for _, status := range []string{"open", "partial", "received", "closed"} {
		db.MustExec(`INSERT INTO purchase_order (status) VALUES ($1)`, status)
	}
	if v := count(t, db, `SELECT version FROM purchase_order LIMIT 1`); v != 1 {
		t.Fatalf("orders start at version 1, got %d", v)
	}

	var orderID int
	db.Get(&orderID, `SELECT id FROM purchase_order LIMIT 1`)
	mustFail(
		t,
		db,
		"",
		`INSERT INTO purchase_order_item (purchase_order_id, item_name, quantity) VALUES ($1, 'x', 0)`,
		orderID,
	)
	mustFail(
		t,
		db,
		"",
		`INSERT INTO purchase_order_item (purchase_order_id, item_name, quantity, received_quantity) VALUES ($1, 'x', 5, -1)`,
		orderID,
	)
	// Migration 48 lets a line receive more than it ordered; TestOverReceiptMigration covers it.
	db.MustExec(
		`INSERT INTO purchase_order_item (purchase_order_id, item_name, quantity, received_quantity) VALUES ($1, 'x', 5, 6)`,
		orderID,
	)
	db.MustExec(
		`INSERT INTO purchase_order_item (purchase_order_id, item_name, quantity, received_quantity) VALUES ($1, 'x', 5, 5)`,
		orderID,
	)

	// An order's leftovers can be taken over by only one other order.
	db.MustExec(`INSERT INTO purchase_order (source_purchase_order_id) VALUES ($1)`, orderID)
	mustFail(
		t,
		db,
		"purchase_order_source_unique_idx",
		`INSERT INTO purchase_order (source_purchase_order_id) VALUES ($1)`,
		orderID,
	)
}

func TestAuditLogIsAppendOnly(t *testing.T) {
	db := testdb.New(t, 0)
	db.MustExec(
		`INSERT INTO audit_log (entity_type, entity_id, action) VALUES ('purchase_order', 1, 'created')`,
	)

	mustFail(t, db, "append-only", `UPDATE audit_log SET action = 'edited'`)
	mustFail(t, db, "append-only", `DELETE FROM audit_log`)
	if n := count(t, db, `SELECT count(*) FROM audit_log`); n != 1 {
		t.Fatalf("the entry must survive, got %d rows", n)
	}
	if action := count(
		t, db, `SELECT count(*) FROM audit_log WHERE action = 'created'`,
	); action != 1 {
		t.Fatal("the entry must be unchanged")
	}
}

func TestPurchaseOrderMigrationRollsBackCleanly(t *testing.T) {
	db := testdb.New(t, purchaseOrderMigration-1)
	seedReceipts(t, db)
	testdb.Migrate(t, db, purchaseOrderMigration-1, purchaseOrderMigration)

	testdb.Rollback(t, db, purchaseOrderMigration)

	for _, table := range []string{"supplier", "purchase_order", "purchase_order_item"} {
		if n := count(
			t, db, `SELECT count(*) FROM information_schema.tables WHERE table_name = $1`, table,
		); n != 0 {
			t.Fatalf("table %s should be gone after rollback", table)
		}
	}
	for _, column := range [][2]string{{"receiving_batch", "supplier_id"}, {"product_batch", "purchase_order_item_id"}} {
		q := `SELECT count(*) FROM information_schema.columns WHERE table_name = $1 AND column_name = $2`
		if n := count(t, db, q, column[0], column[1]); n != 0 {
			t.Fatalf("column %s.%s should be gone after rollback", column[0], column[1])
		}
	}
	if n := count(t, db, `SELECT count(*) FROM receiving_batch`); n != 6 {
		t.Fatalf("rolling back must keep the existing receipts, got %d", n)
	}

	// And it applies again on top of the rolled-back schema.
	testdb.Migrate(t, db, purchaseOrderMigration-1, purchaseOrderMigration)
	if n := count(t, db, `SELECT count(*) FROM supplier`); n != 2 {
		t.Fatalf("re-applying should backfill again, got %d suppliers", n)
	}
}

func TestAuditLogMigrationRollsBackCleanly(t *testing.T) {
	db := testdb.New(t, 0)
	db.MustExec(
		`INSERT INTO audit_log (entity_type, entity_id, action) VALUES ('purchase_order', 1, 'created')`,
	)

	testdb.Rollback(t, db, auditLogMigration)
	if n := count(
		t, db, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'audit_log'`,
	); n != 0 {
		t.Fatal("audit_log should be gone after rollback")
	}
	if n := count(
		t, db, `SELECT count(*) FROM pg_proc WHERE proname = 'audit_log_append_only'`,
	); n != 0 {
		t.Fatal("the trigger function should be gone after rollback")
	}
	// The purchase order schema from the previous migration is untouched.
	if n := count(
		t, db, `SELECT count(*) FROM information_schema.tables WHERE table_name = 'purchase_order'`,
	); n != 1 {
		t.Fatal("purchase orders must survive rolling back the audit log")
	}

	testdb.Migrate(t, db, auditLogMigration-1, auditLogMigration)
	db.MustExec(
		`INSERT INTO audit_log (entity_type, entity_id, action) VALUES ('purchase_order', 2, 'created')`,
	)
}

func TestApprovalMigrationAddsDraftStatesAndRollsBackSafely(t *testing.T) {
	db := testdb.New(t, approvalMigration-1)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('u', 'x')`)
	mustFail(
		t,
		db,
		"purchase_order_status_check",
		`INSERT INTO purchase_order (status) VALUES ('draft')`,
	)
	db.MustExec(
		`INSERT INTO purchase_order (status, created_by_id) SELECT s, (SELECT id FROM users) FROM unnest(ARRAY['open', 'closed']) s`,
	)

	testdb.Migrate(t, db, approvalMigration-1, approvalMigration)
	// Orders from before approval existed count as approved by their author.
	if n := count(
		t,
		db,
		`SELECT count(*) FROM purchase_order WHERE approved_by_id = created_by_id AND approved_at IS NOT NULL`,
	); n != 2 {
		t.Fatalf("existing orders should be marked approved, got %d", n)
	}
	for _, status := range []string{"draft", "pending_approval", "open"} {
		db.MustExec(
			`INSERT INTO purchase_order (status, created_by_id) VALUES ($1, (SELECT id FROM users))`,
			status,
		)
	}
	mustFail(
		t,
		db,
		"purchase_order_status_check",
		`INSERT INTO purchase_order (status) VALUES ('approved')`,
	)
	db.MustExec(
		`UPDATE purchase_order SET approved_by_id = (SELECT id FROM users), approved_at = NOW() WHERE status = 'open'`,
	)

	// Rolling back closes the orders that were never approved and keeps every row.
	testdb.Rollback(t, db, approvalMigration)
	if n := count(t, db, `SELECT count(*) FROM purchase_order`); n != 5 {
		t.Fatalf("no order may be lost on rollback, got %d", n)
	}
	if n := count(
		t, db, `SELECT count(*) FROM purchase_order WHERE status IN ('draft', 'pending_approval')`,
	); n != 0 {
		t.Fatalf("drafts cannot exist under the old rules, got %d", n)
	}
	if n := count(
		t,
		db,
		`SELECT count(*) FROM information_schema.columns WHERE table_name = 'purchase_order' AND column_name = 'approved_by_id'`,
	); n != 0 {
		t.Fatal("approved_by_id should be gone after rollback")
	}

	testdb.Migrate(t, db, approvalMigration-1, approvalMigration)
	db.MustExec(`INSERT INTO purchase_order (status) VALUES ('draft')`)
}

func TestPurchaseOrderPermissionsMigration(t *testing.T) {
	db := testdb.New(t, permissionsMigration-1)

	granted := func() []string {
		t.Helper()
		var rows []string
		err := db.Select(&rows, `
			SELECT r.name || ':' || p.action
			FROM role_permissions rp
			JOIN roles r ON r.id = rp.role_id
			JOIN permissions p ON p.id = rp.permission_id
			WHERE p.resource = 'PurchaseOrder'
			ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if len(granted()) != 0 {
		t.Fatal("nothing should be granted before the migration")
	}

	testdb.Migrate(t, db, permissionsMigration-1, permissionsMigration)
	want := "Admin:Approve,Cashier:Draft,Manager:Approve"
	if got := strings.Join(granted(), ","); got != want {
		t.Fatalf("expected %s, got %s", want, got)
	}
	// The permissions the app checks for are named exactly as it builds them at login:
	// lowercase resource:action.
	var keys []string
	if err := db.Select(
		&keys,
		`SELECT lower(resource || ':' || action) FROM permissions WHERE resource = 'PurchaseOrder' ORDER BY 1`,
	); err != nil {
		t.Fatal(err)
	}
	if strings.Join(keys, ",") != "purchaseorder:approve,purchaseorder:draft" {
		t.Fatalf("unexpected permission keys %v", keys)
	}

	// Running it again, for example after an administrator already created the permissions by
	// hand, adds nothing twice.
	db.MustExec(`DELETE FROM role_permissions rp USING permissions p, roles r
		WHERE rp.permission_id = p.id AND rp.role_id = r.id AND p.action = 'Approve' AND r.name = 'Admin'`)
	run := func() {
		testdb.Rollback(t, db, permissionsMigration)
		testdb.Migrate(t, db, permissionsMigration-1, permissionsMigration)
	}
	run()
	if got := strings.Join(granted(), ","); got != want {
		t.Fatalf("expected %s after re-applying, got %s", want, got)
	}
	testdb.Migrate(t, db, permissionsMigration-1, permissionsMigration)
	if got := strings.Join(granted(), ","); got != want {
		t.Fatalf("applying twice must not duplicate grants: %s", got)
	}

	testdb.Rollback(t, db, permissionsMigration)
	if len(granted()) != 0 {
		t.Fatal("rollback should remove the grants")
	}
	if n := count(
		t, db, `SELECT count(*) FROM permissions WHERE resource = 'PurchaseOrder'`,
	); n != 0 {
		t.Fatalf("rollback should remove the permissions, got %d", n)
	}
}

func TestStockAdjustmentMigration(t *testing.T) {
	db := testdb.New(t, stockAdjustmentMigration-1)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('m', 'x')`)
	db.MustExec(`INSERT INTO category (name) VALUES ('General')`)
	db.MustExec(`INSERT INTO product (name, category_id) SELECT 'Amoxil', id FROM category`)

	testdb.Migrate(t, db, stockAdjustmentMigration-1, stockAdjustmentMigration)

	var grants []string
	err := db.Select(&grants, `
		SELECT r.name || ':' || p.action
		FROM role_permissions rp
		JOIN roles r ON r.id = rp.role_id
		JOIN permissions p ON p.id = rp.permission_id
		WHERE p.resource = 'Stock' AND p.action IN ('Adjust', 'Flag')
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	want := "Admin:Adjust,Admin:Flag,Cashier:Flag,Manager:Adjust,Manager:Flag"
	if got := strings.Join(grants, ","); got != want {
		t.Fatalf("expected %s, got %s", want, got)
	}

	addAdjustment := `INSERT INTO stock_adjustment (reason, created_by_id)
		VALUES ($1, (SELECT id FROM users))`
	db.MustExec(addAdjustment, "damaged")
	mustFail(t, db, "stock_adjustment_reason_check", addAdjustment, "borrowed")
	// An item has to change the quantity or the expiry.
	mustFail(t, db, "stock_adjustment_item_changes_something", `
		INSERT INTO stock_adjustment_item
			(stock_adjustment_id, product_id, quantity_before, quantity_change)
		VALUES ((SELECT id FROM stock_adjustment), (SELECT id FROM product), 5, 0)`)
	db.MustExec(`
		INSERT INTO stock_adjustment_item
			(stock_adjustment_id, product_id, quantity_before, quantity_change)
		VALUES ((SELECT id FROM stock_adjustment), (SELECT id FROM product), 5, -2)`)
	db.MustExec(`INSERT INTO stock_flag (product_id, note, flagged_by_id)
		VALUES ((SELECT id FROM product), 'two packs crushed', (SELECT id FROM users))`)
	mustFail(t, db, "stock_flag_status_check", `UPDATE stock_flag SET status = 'maybe'`)
	mustFail(t, db, "stock_flag_one_open_per_user", `
		INSERT INTO stock_flag (product_id, note, flagged_by_id)
		VALUES ((SELECT id FROM product), 'again', (SELECT id FROM users))`)

	testdb.Rollback(t, db, stockAdjustmentMigration)
	tables := `SELECT count(*) FROM information_schema.tables
		WHERE table_name IN ('stock_adjustment', 'stock_adjustment_item', 'stock_flag')`
	if n := count(t, db, tables); n != 0 {
		t.Fatalf("the adjustment tables should be gone after rollback, %d left", n)
	}
	newPerms := `SELECT count(*) FROM permissions
		WHERE resource = 'Stock' AND action IN ('Adjust', 'Flag')`
	if n := count(t, db, newPerms); n != 0 {
		t.Fatal("the new permissions should be removed on rollback")
	}
	kept := `SELECT count(*) FROM permissions WHERE resource = 'Stock' AND action = 'Complete'`
	if n := count(t, db, kept); n != 1 {
		t.Fatal("existing stock permissions must survive the rollback")
	}

	testdb.Migrate(t, db, stockAdjustmentMigration-1, stockAdjustmentMigration)
	db.MustExec(addAdjustment, "expired")
}

func TestStockMovementProductIndexMigration(t *testing.T) {
	db := testdb.New(t, movementIndexMigration-1)
	index := `SELECT count(*) FROM pg_indexes
		WHERE tablename = 'stock_movement' AND indexname = 'stock_movement_product_idx'`

	testdb.Migrate(t, db, movementIndexMigration-1, movementIndexMigration)
	if n := count(t, db, index); n != 1 {
		t.Fatalf("expected the product index on stock_movement, found %d", n)
	}

	testdb.Rollback(t, db, movementIndexMigration)
	if n := count(t, db, index); n != 0 {
		t.Fatalf("rollback should drop the index, found %d", n)
	}
	testdb.Migrate(t, db, movementIndexMigration-1, movementIndexMigration)
}

func TestStockAdjustmentRequestHashMigration(t *testing.T) {
	db := testdb.New(t, requestHashMigration-1)
	column := `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'stock_adjustment' AND column_name = 'request_hash'`
	globalKey := `SELECT count(*) FROM pg_indexes
		WHERE indexname = 'stock_adjustment_idempotency_key_unique'
		AND indexdef NOT LIKE '%created_by_id%'`

	// Migration 44 allowed one key for two users; 46 keeps it on the earliest save only.
	db.MustExec(`INSERT INTO users (username, password) VALUES ('a', 'x'), ('b', 'x')`)
	db.MustExec(`INSERT INTO stock_adjustment (reason, created_by_id, idempotency_key)
		SELECT 'other', id, 'shared-key' FROM users ORDER BY id`)

	testdb.Migrate(t, db, requestHashMigration-1, requestHashMigration)
	kept := `SELECT count(*) FROM stock_adjustment WHERE idempotency_key = 'shared-key'
		AND id = (SELECT min(id) FROM stock_adjustment)`
	if count(t, db, kept) != 1 ||
		count(t, db, `SELECT count(*) FROM stock_adjustment WHERE idempotency_key IS NULL`) != 1 {
		t.Fatal("a key shared by two users should stay only on the earliest save")
	}
	if count(t, db, column) != 1 || count(t, db, globalKey) != 1 {
		t.Fatal("expected request_hash and a retry key unique across users")
	}

	testdb.Rollback(t, db, requestHashMigration)
	if count(t, db, column) != 0 || count(t, db, globalKey) != 0 {
		t.Fatal("rollback should drop request_hash and restore the per-user key index")
	}
	testdb.Migrate(t, db, requestHashMigration-1, requestHashMigration)
}

func TestCustomerMigration(t *testing.T) {
	db := testdb.New(t, customerMigration-1)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('cashier', 'x')`)
	testdb.Migrate(t, db, customerMigration-1, customerMigration)

	var grants []string
	err := db.Select(&grants, `
		SELECT r.name || ':' || p.action
		FROM role_permissions rp
		JOIN roles r ON r.id = rp.role_id
		JOIN permissions p ON p.id = rp.permission_id
		WHERE p.resource = 'Customer'
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	want := "Admin:Manage,Admin:View,Cashier:Manage,Cashier:View,Manager:Manage,Manager:View"
	if got := strings.Join(grants, ","); got != want {
		t.Fatalf("expected %s, got %s", want, got)
	}
	var keys []string
	if err = db.Select(
		&keys,
		`SELECT lower(resource || ':' || action) FROM permissions WHERE resource = 'Customer' ORDER BY 1`,
	); err != nil {
		t.Fatal(err)
	}
	if strings.Join(keys, ",") != "customer:manage,customer:view" {
		t.Fatalf("unexpected permission keys %v", keys)
	}

	add := `INSERT INTO customer (name, phone, created_by_id)
		VALUES ($1, NULLIF($2, ''), (SELECT id FROM users))`
	db.MustExec(add, "Ada", "+2348031234567")
	// Customers with no phone can be many; a phone belongs to one customer, deactivated or not.
	db.MustExec(add, "Walk-in one", "")
	db.MustExec(add, "Walk-in two", "")
	mustFail(t, db, "customer_phone_unique", add, "Ada's sister", "+2348031234567")
	db.MustExec(`UPDATE customer SET active = FALSE WHERE name = 'Ada'`)
	mustFail(t, db, "customer_phone_unique", add, "Ada's sister", "+2348031234567")
	// A name can't be blank.
	mustFail(t, db, "customer_name_check", add, "   ", "")

	var c struct {
		Consent bool `db:"contact_consent"`
		Version int  `db:"version"`
	}
	if err = db.Get(
		&c, `SELECT contact_consent, version FROM customer WHERE name = 'Walk-in one'`,
	); err != nil {
		t.Fatal(err)
	}
	if c.Consent || c.Version != 1 {
		t.Fatalf("a new customer starts without consent at version 1, got %+v", c)
	}

	testdb.Rollback(t, db, customerMigration)
	if n := count(t, db, `SELECT count(*) FROM permissions WHERE resource = 'Customer'`); n != 0 {
		t.Fatalf("rollback should remove the permissions, got %d", n)
	}
	mustFail(t, db, "customer", `SELECT 1 FROM customer`)

	// It can be applied again after a rollback, without doubling the permissions or grants.
	testdb.Migrate(t, db, customerMigration-1, customerMigration)
	if n := count(t, db, `SELECT count(*) FROM permissions WHERE resource = 'Customer'`); n != 2 {
		t.Fatalf("expected 2 permissions after re-applying, got %d", n)
	}
	if n := count(t, db, `
		SELECT count(*) FROM role_permissions rp
		JOIN permissions p ON p.id = rp.permission_id WHERE p.resource = 'Customer'`); n != 6 {
		t.Fatalf("expected 6 grants after re-applying, got %d", n)
	}
}

func TestOverReceiptMigration(t *testing.T) {
	db := testdb.New(t, overReceiptMigration-1)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('manager', 'x')`)
	db.MustExec(`INSERT INTO purchase_order (supplier_name, created_by_id)
		VALUES ('Emzor', (SELECT id FROM users))`)
	addLine := `INSERT INTO purchase_order_item (purchase_order_id, item_name, quantity, received_quantity)
		VALUES ((SELECT id FROM purchase_order), 'Alpha', $1, $2)`

	// Before: a line can never have received more than it ordered.
	mustFail(t, db, "purchase_order_item_check", addLine, 10, 12)

	testdb.Migrate(t, db, overReceiptMigration-1, overReceiptMigration)
	db.MustExec(addLine, 10, 12)
	// Nothing else about the line was loosened.
	mustFail(t, db, "received_quantity", addLine, 10, -1)
	mustFail(t, db, "quantity", addLine, 0, 0)

	// The rollback refuses while a line is over-received instead of rewriting what arrived.
	mustFail(t, db, "purchase_order_item_check", `
		ALTER TABLE purchase_order_item
		ADD CONSTRAINT purchase_order_item_check
		CHECK (received_quantity <= quantity)`)
	db.MustExec(`UPDATE purchase_order_item SET received_quantity = quantity`)
	testdb.Rollback(t, db, overReceiptMigration)
	mustFail(t, db, "purchase_order_item_check", addLine, 10, 12)
}

// The check was created unnamed in 000040. If a database ended up with it under another name,
// the migration still finds it by what it tests.
func TestOverReceiptMigrationFindsARenamedCheck(t *testing.T) {
	db := testdb.New(t, overReceiptMigration-1)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('manager', 'x')`)
	db.MustExec(`INSERT INTO purchase_order (supplier_name, created_by_id)
		VALUES ('Emzor', (SELECT id FROM users))`)
	db.MustExec(`ALTER TABLE purchase_order_item
		RENAME CONSTRAINT purchase_order_item_check TO some_other_name`)
	testdb.Migrate(t, db, overReceiptMigration-1, overReceiptMigration)
	db.MustExec(
		`INSERT INTO purchase_order_item (purchase_order_id, item_name, quantity, received_quantity)
		VALUES ((SELECT id FROM purchase_order), 'Alpha', 10, 12)`,
	)
}

func TestSalesCustomerMigration(t *testing.T) {
	db := testdb.New(t, salesCustomerMigration-1)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('cashier', 'x')`)
	addSale := `INSERT INTO sales (receipt_number, status, cashier_id, subtotal, total, customer_id)
		VALUES ($1, 'complete', (SELECT id FROM users), 100, 100, $2)`
	db.MustExec(`INSERT INTO sales (receipt_number, status, cashier_id, subtotal, total)
		VALUES ('OLD-1', 'complete', (SELECT id FROM users), 100, 100)`)

	testdb.Migrate(t, db, salesCustomerMigration-1, salesCustomerMigration)

	// Sales made before the migration have no customer.
	if n := count(t, db, `SELECT count(*) FROM sales WHERE customer_id IS NULL`); n != 1 {
		t.Fatalf("the earlier sale should have no customer, got %d without", n)
	}
	db.MustExec(`INSERT INTO customer (name, created_by_id) VALUES ('Ada', (SELECT id FROM users))`)
	var customer int
	if err := db.Get(&customer, `SELECT id FROM customer`); err != nil {
		t.Fatal(err)
	}
	db.MustExec(addSale, "NEW-1", customer)
	db.MustExec(addSale, "NEW-2", nil) // a walk-in
	mustFail(t, db, "sales_customer_id_fkey", addSale, "NEW-3", customer+100)
	// A customer with sales can't be deleted from under them.
	mustFail(t, db, "sales_customer_id_fkey", `DELETE FROM customer WHERE id = $1`, customer)
	if n := count(
		t, db, `SELECT count(*) FROM pg_indexes WHERE indexname = 'sales_customer_idx'`,
	); n != 1 {
		t.Fatalf("expected the sales_customer_idx index, got %d", n)
	}

	testdb.Rollback(t, db, salesCustomerMigration)
	mustFail(t, db, "customer_id", `SELECT customer_id FROM sales`)
	if n := count(t, db, `SELECT count(*) FROM sales`); n != 3 {
		t.Fatalf("rolling back must keep the sales, got %d", n)
	}
	testdb.Migrate(t, db, salesCustomerMigration-1, salesCustomerMigration)
	if n := count(
		t, db, `SELECT count(*) FROM pg_indexes WHERE indexname = 'sales_customer_idx'`,
	); n != 1 {
		t.Fatalf("expected the index again after re-applying, got %d", n)
	}
}

func TestSaleOldCustomerMigration(t *testing.T) {
	db := testdb.New(t, saleOldCustomerMigration-1)
	testdb.Migrate(t, db, saleOldCustomerMigration-1, saleOldCustomerMigration)

	grants := func() string {
		var rows []string
		err := db.Select(&rows, `
			SELECT r.name || ':' || lower(p.resource || ':' || p.action)
			FROM role_permissions rp
			JOIN roles r ON r.id = rp.role_id
			JOIN permissions p ON p.id = rp.permission_id
			WHERE p.resource = 'Sale'
			ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(rows, ",")
	}
	// Managers and admins only: the key is the permission lowercased, as at sign-in.
	want := "Admin:sale:changeoldcustomer,Manager:sale:changeoldcustomer"
	if got := grants(); got != want {
		t.Fatalf("expected %s, got %s", want, got)
	}

	testdb.Rollback(t, db, saleOldCustomerMigration)
	if n := count(t, db, `SELECT count(*) FROM permissions WHERE resource = 'Sale'`); n != 0 {
		t.Fatalf("rolling back must remove the permission, found %d", n)
	}
	testdb.Migrate(t, db, saleOldCustomerMigration-1, saleOldCustomerMigration)
	if got := grants(); got != want {
		t.Fatalf("expected %s again after re-applying, got %s", want, got)
	}
}

func TestHealthCheckMigration(t *testing.T) {
	db := testdb.New(t, healthCheckMigration-1)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('nurse', 'x')`)
	db.MustExec(`INSERT INTO customer (name, created_by_id) VALUES ('Ada', (SELECT id FROM users))`)
	testdb.Migrate(t, db, healthCheckMigration-1, healthCheckMigration)

	grants := func() string {
		var rows []string
		err := db.Select(&rows, `
			SELECT r.name || ':' || lower(p.resource || ':' || p.action)
			FROM role_permissions rp
			JOIN roles r ON r.id = rp.role_id
			JOIN permissions p ON p.id = rp.permission_id
			WHERE p.resource = 'HealthCheck'
			ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(rows, ",")
	}
	want := "Admin:healthcheck:correct,Admin:healthcheck:record,Admin:healthcheck:view," +
		"Cashier:healthcheck:record," +
		"Manager:healthcheck:correct,Manager:healthcheck:record,Manager:healthcheck:view"
	if got := grants(); got != want {
		t.Fatalf("expected %s, got %s", want, got)
	}

	// An existing customer starts without health consent.
	if n := count(t, db, `SELECT count(*) FROM customer WHERE health_consent`); n != 0 {
		t.Fatalf("no customer should have health consent yet, %d do", n)
	}

	add := `INSERT INTO health_check (customer_id, taken_by_id, systolic, diastolic, pulse,
			glucose, glucose_unit, glucose_context, note)
		VALUES ((SELECT id FROM customer), (SELECT id FROM users), $1, $2, $3, $4, $5, $6, $7)`
	db.MustExec(add, 120, 80, 72, nil, nil, nil, "")
	db.MustExec(add, nil, nil, nil, 5.6, "mmol/L", "fasting", "")
	db.MustExec(add, 140, 90, nil, 110, "mg/dL", "random", "after a walk")
	db.MustExec(add, 300, 200, 250, 50.0, "mmol/L", "after_meal", "")
	db.MustExec(add, 50, 30, 20, 20, "mg/dL", "fasting", "")

	refused := []struct {
		name string
		args []any
	}{
		{"nothing measured", []any{nil, nil, nil, nil, nil, nil, ""}},
		{"systolic alone", []any{120, nil, nil, nil, nil, nil, ""}},
		{"diastolic alone", []any{nil, 80, nil, nil, nil, nil, ""}},
		{"pulse alone", []any{nil, nil, 72, nil, nil, nil, ""}},
		{"systolic not above diastolic", []any{80, 80, nil, nil, nil, nil, ""}},
		{"systolic too high", []any{301, 80, nil, nil, nil, nil, ""}},
		{"systolic too low", []any{49, 30, nil, nil, nil, nil, ""}},
		{"diastolic too high", []any{290, 201, nil, nil, nil, nil, ""}},
		{"diastolic too low", []any{100, 29, nil, nil, nil, nil, ""}},
		{"pulse too high", []any{120, 80, 251, nil, nil, nil, ""}},
		{"pulse too low", []any{120, 80, 19, nil, nil, nil, ""}},
		{"glucose without unit", []any{nil, nil, nil, 5.6, nil, "fasting", ""}},
		{"glucose without context", []any{nil, nil, nil, 5.6, "mmol/L", nil, ""}},
		{"unit without glucose", []any{120, 80, nil, nil, "mmol/L", nil, ""}},
		{"unknown unit", []any{nil, nil, nil, 5.6, "mg", "fasting", ""}},
		{"unknown context", []any{nil, nil, nil, 5.6, "mmol/L", "lunch", ""}},
		{"mmol/L too high", []any{nil, nil, nil, 50.1, "mmol/L", "fasting", ""}},
		{"mmol/L too low", []any{nil, nil, nil, 0.9, "mmol/L", "fasting", ""}},
		{"mg/dL too high", []any{nil, nil, nil, 900.1, "mg/dL", "fasting", ""}},
		{"mg/dL too low", []any{nil, nil, nil, 19.9, "mg/dL", "fasting", ""}},
		{"note too long", []any{120, 80, nil, nil, nil, nil, strings.Repeat("x", 501)}},
	}
	for _, r := range refused {
		_, err := db.Exec(add, r.args...)
		if err == nil {
			t.Errorf("%s: expected the database to refuse it", r.name)
		}
	}

	// A retry key is used once.
	keyed := `INSERT INTO health_check
			(customer_id, taken_by_id, systolic, diastolic, idempotency_key)
		VALUES ((SELECT id FROM customer), (SELECT id FROM users), 120, 80, 'k1')`
	db.MustExec(keyed)
	mustFail(t, db, "health_check_idempotency_key_unique", keyed)

	testdb.Rollback(t, db, healthCheckMigration)
	n := count(t, db, `SELECT count(*) FROM permissions WHERE resource = 'HealthCheck'`)
	if n != 0 {
		t.Fatalf("rolling back must remove the permissions, found %d", n)
	}
	mustFail(t, db, "health_check", `SELECT 1 FROM health_check`)
	mustFail(t, db, "health_consent", `SELECT health_consent FROM customer`)

	testdb.Migrate(t, db, healthCheckMigration-1, healthCheckMigration)
	if got := grants(); got != want {
		t.Fatalf("expected %s again after re-applying, got %s", want, got)
	}
}

const backupRunMigration = 54

func TestBackupRunMigration(t *testing.T) {
	db := testdb.New(t, backupRunMigration)

	db.MustExec(`INSERT INTO backup_run (trigger) VALUES ('scheduled')`)
	db.MustExec(`UPDATE backup_run SET status = 'ok', finished_at = now(), copy_status = 'copied'`)

	mustFail(t, db, "backup_run_trigger_check", `INSERT INTO backup_run (trigger) VALUES ('cron')`)
	// A run is finished exactly when it is no longer running.
	mustFail(t, db, "backup_run_check",
		`INSERT INTO backup_run (trigger, status) VALUES ('manual', 'ok')`)
	mustFail(t, db, "backup_run_check",
		`INSERT INTO backup_run (trigger, finished_at) VALUES ('manual', now())`)
	mustFail(t, db, "backup_run_copy_status_check",
		`UPDATE backup_run SET copy_status = 'maybe'`)

	testdb.Rollback(t, db, backupRunMigration)
	mustFail(t, db, "backup_run", `SELECT 1 FROM backup_run`)

	testdb.Migrate(t, db, backupRunMigration-1, backupRunMigration)
	if n := count(t, db, `SELECT count(*) FROM backup_run`); n != 0 {
		t.Fatalf("re-applying should start empty, got %d rows", n)
	}
}
