package service_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/testdb"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"pharmacy/service"
)

// These run the real service and SQL against a throwaway database; see internal/testdb.

// asUser is a request context carrying the given permission keys, as the middleware builds it.
func asUser(keys ...string) context.Context {
	perms := map[string]bool{}
	for _, key := range keys {
		perms[key] = true
	}
	return context.WithValue(context.Background(), constant.PermissionsSessionKey, perms)
}

type fixture struct {
	db  *sqlx.DB
	svc service.InventoryService
	uid int
	ctx context.Context
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := testdb.New(t, 0)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`)
	db.MustExec(`INSERT INTO category (name) VALUES ('General')`)
	f := &fixture{
		db:  db,
		svc: service.NewInventoryService(repository.NewStore(db)),
		ctx: asUser(constant.ApprovePurchaseOrderPermissionKey),
	}
	if err := db.Get(&f.uid, `SELECT id FROM users LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := f.db.Get(&n, query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (f *fixture) product(t *testing.T, name string) int {
	t.Helper()
	var category int
	f.db.Get(&category, `SELECT id FROM category LIMIT 1`)
	res, err := f.svc.CreateProduct(f.ctx, types.CreateProductRequest{
		Name: name, Barcode: name, Manufacturer: "M", CategoryID: category,
		ReorderLevel: 5, CostPrice: 100, SellingPrice: 150,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res.ID
}

// stocked creates a product with stock to sell.
func (f *fixture) stocked(t *testing.T, name string, quantity int) int {
	t.Helper()
	id := f.product(t, name)
	f.db.MustExec(`INSERT INTO stock_movement (product_id, quantity, reference_id, movement_type)
		VALUES ($1, $2, 0, 'IN_MANUAL_ADJUSTMENT')`, id, quantity)
	return id
}

func (f *fixture) order(
	t *testing.T,
	supplier string,
	items ...types.PurchaseOrderItem,
) types.PurchaseOrder {
	t.Helper()
	id, err := f.svc.SavePurchaseOrder(
		f.ctx,
		types.PurchaseOrderRequest{Supplier: supplier, Items: items},
		f.uid,
	)
	if err != nil {
		t.Fatal(err)
	}
	return f.get(t, id)
}

// twoLineOrder is an order for 10 of Alpha and 5 of Beta, both known products.
func (f *fixture) twoLineOrder(t *testing.T) (alpha, beta int, po types.PurchaseOrder) {
	t.Helper()
	alpha, beta = f.product(t, "Alpha"), f.product(t, "Beta")
	po = f.order(t, "Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
		types.PurchaseOrderItem{ProductID: &beta, Name: "Beta", Quantity: 5},
	)
	return alpha, beta, po
}

func (f *fixture) get(t *testing.T, id int) types.PurchaseOrder {
	t.Helper()
	order, err := f.svc.GetPurchaseOrder(f.ctx, id, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	return order
}

func (f *fixture) receive(key, supplier string, orderID int, rows ...types.ReceiveItem) error {
	for i := range rows {
		rows[i].CostPrice, rows[i].SellingPrice = 100, 150
		rows[i].Expiry = time.Now().AddDate(1, 0, 0)
	}
	return f.svc.ReceiveProductSupply(f.ctx, types.ReceiveSupplyRequest{
		Supplier:        supplier,
		UserID:          f.uid,
		PurchaseOrderID: orderID,
		IdempotencyKey:  key,
		Products:        rows,
	})
}

func (f *fixture) stock(t *testing.T, productID int) int {
	t.Helper()
	var stock int
	if err := f.db.Get(
		&stock,
		`SELECT stock FROM inventory_view WHERE id = $1`,
		productID,
	); err != nil {
		t.Fatal(err)
	}
	return stock
}

func status(err error) int {
	var httperr *httperror.HTTPError
	if errors.As(err, &httperr) {
		return httperr.Code
	}
	return 0
}

func TestPartialSupplyAndTransferInvariant(t *testing.T) {
	f := newFixture(t)
	alpha := f.product(t, "Alpha")
	po := f.order(t, "emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10, Note: "blister"},
		types.PurchaseOrderItem{Name: "Never Seen", Quantity: 4},
	)
	if po.Supplier != "emzor" || po.SupplierID == nil || po.Version != 1 || po.Status != "open" {
		t.Fatalf("unexpected new order: %+v", po)
	}

	if err := f.receive(
		"k1",
		"Emzor",
		po.ID,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: po.Items[0].ID, Quantity: 4},
	); err != nil {
		t.Fatal(err)
	}
	po = f.get(t, po.ID)
	if po.Status != "partial" || po.Items[0].ReceivedQuantity != 4 || po.Version != 2 {
		t.Fatalf("unexpected order after a partial receipt: %+v", po)
	}
	// Both spellings resolve to the supplier created by the order.
	var suppliers int
	f.db.Get(&suppliers, `SELECT count(*) FROM supplier`)
	if suppliers != 1 {
		t.Fatalf("one supplier expected, got %d", suppliers)
	}

	// The batch records which order line it was received against.
	var linked int
	f.db.Get(
		&linked,
		`SELECT count(*) FROM product_batch WHERE purchase_order_item_id = $1 AND quantity = 4`,
		po.Items[0].ID,
	)
	if linked != 1 {
		t.Fatalf("the stock batch should reference the order line, got %d", linked)
	}

	// Ordered = received + outstanding: moving the rest carries 6, not 10, and 4 for the new item.
	moved, err := f.svc.MovePurchaseOrderOutstanding(
		f.ctx,
		po.ID,
		f.get(t, po.ID).Version,
		"Fidson",
		"supplier out of stock",
		f.uid,
	)
	if err != nil {
		t.Fatal(err)
	}
	next, original := f.get(t, moved), f.get(t, po.ID)
	if original.Status != "closed" || original.MovedToID == nil || *original.MovedToID != moved {
		t.Fatalf("original should be closed and point at the new order: %+v", original)
	}
	if next.Status != "open" || next.SourceOrderID == nil || *next.SourceOrderID != po.ID ||
		next.Supplier != "Fidson" {
		t.Fatalf("unexpected new order: %+v", next)
	}
	if len(next.Items) != 2 || next.Items[0].Quantity != 6 || next.Items[0].Note != "blister" ||
		next.Items[1].Quantity != 4 {
		t.Fatalf("outstanding quantities not carried over: %+v", next.Items)
	}
	if original.Items[0].Quantity != 10 || original.Items[0].ReceivedQuantity != 4 {
		t.Fatalf("the original keeps what it ordered and received: %+v", original.Items)
	}

	// The remainder cannot be taken by a second order, and the closed order cannot be received.
	if _, err = f.svc.MovePurchaseOrderOutstanding(
		f.ctx,
		po.ID,
		f.get(t, po.ID).Version,
		"Other",
		"again",
		f.uid,
	); status(
		err,
	) != http.StatusConflict {
		t.Fatalf("a second move should conflict, got %v", err)
	}
	err = f.receive(
		"k2",
		"Emzor",
		po.ID,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: po.Items[0].ID, Quantity: 1},
	)
	if status(err) != http.StatusConflict {
		t.Fatalf("receiving on a closed order should conflict, got %v", err)
	}

	// The new supplier delivers against the new order.
	if err = f.receive(
		"k3",
		"fidson",
		moved,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: next.Items[0].ID, Quantity: 6},
	); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, moved); got.Items[0].ReceivedQuantity != 6 {
		t.Fatalf("unexpected receipt on the new order: %+v", got.Items)
	}
	if stock := f.stock(t, alpha); stock != 10 {
		t.Fatalf("stock should be 4 + 6, got %d", stock)
	}
}

func TestFailedReceiptLeavesNothingBehind(t *testing.T) {
	f := newFixture(t)
	alpha, beta := f.product(t, "Alpha"), f.product(t, "Beta")
	po := f.order(
		t,
		"Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 5},
	)

	// The order line is for Alpha, so receiving Beta against it is refused after stock was
	// already being written; everything must roll back together.
	err := f.receive(
		"k1",
		"Emzor",
		po.ID,
		types.ReceiveItem{ID: beta, PurchaseOrderItemID: po.Items[0].ID, Quantity: 3},
	)
	if status(err) != http.StatusBadRequest {
		t.Fatalf("receiving another product against a line should be rejected, got %v", err)
	}
	if stock := f.stock(t, beta); stock != 0 {
		t.Fatalf("a rejected receipt must not change stock, got %d", stock)
	}
	if got := f.get(t, po.ID); got.Items[0].ReceivedQuantity != 0 || got.Version != 1 {
		t.Fatalf("a rejected receipt must not touch the order: %+v", got)
	}
	var batches, audits int
	f.db.Get(&batches, `SELECT count(*) FROM receiving_batch`)
	f.db.Get(&audits, `SELECT count(*) FROM audit_log WHERE action = 'received'`)
	if batches != 0 || audits != 0 {
		t.Fatalf("nothing should be recorded, got %d batches and %d audit entries", batches, audits)
	}
}

func TestRetriedReceiptIsAppliedOnce(t *testing.T) {
	f := newFixture(t)
	alpha := f.product(t, "Alpha")
	po := f.order(
		t,
		"Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)
	row := types.ReceiveItem{ID: alpha, PurchaseOrderItemID: po.Items[0].ID, Quantity: 4}

	for attempt := 0; attempt < 3; attempt++ {
		if err := f.receive("same-key", "Emzor", po.ID, row); err != nil {
			t.Fatalf("attempt %d: %v", attempt, err)
		}
	}
	if got := f.get(t, po.ID); got.Items[0].ReceivedQuantity != 4 {
		t.Fatalf("the retried receipt must count once, got %d", got.Items[0].ReceivedQuantity)
	}
	if stock := f.stock(t, alpha); stock != 4 {
		t.Fatalf("stock must be received once, got %d", stock)
	}
}

func TestConcurrentReceiptsAreAllRecorded(t *testing.T) {
	f := newFixture(t)
	alpha := f.product(t, "Alpha")
	po := f.order(
		t,
		"Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)

	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, key := range []string{"a", "b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- f.receive(key, "Emzor", po.ID, types.ReceiveItem{ID: alpha, PurchaseOrderItemID: po.Items[0].ID, Quantity: 6})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a delivery may exceed the order, so both receipts are recorded: %v", err)
		}
	}
	// 12 against 10 ordered: the order and stock must agree on every unit that arrived.
	got := f.get(t, po.ID)
	if got.Items[0].ReceivedQuantity != 12 || f.stock(t, alpha) != 12 || got.Status != "received" {
		t.Fatalf("order and stock must agree on 12: %+v stock %d", got, f.stock(t, alpha))
	}
}

func TestReceivingMoreThanOrdered(t *testing.T) {
	f := newFixture(t)
	alpha, beta, po := f.twoLineOrder(t)

	// Alpha arrives with a bonus (one line over two rows), Beta is short.
	if err := f.receive("k1", "Emzor", po.ID,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: po.Items[0].ID, Quantity: 9},
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: po.Items[0].ID, Quantity: 3},
		types.ReceiveItem{ID: beta, PurchaseOrderItemID: po.Items[1].ID, Quantity: 2},
	); err != nil {
		t.Fatalf("receiving more than was ordered: %v", err)
	}
	got := f.get(t, po.ID)
	if got.Items[0].ReceivedQuantity != 12 || got.Items[1].ReceivedQuantity != 2 ||
		got.Status != "partial" {
		t.Fatalf("unexpected order: %+v", got)
	}
	if stock := f.stock(t, alpha); stock != 12 {
		t.Fatalf("all 12 units that arrived must be in stock, got %d", stock)
	}

	// Beta's shortfall is what is still outstanding; Alpha's excess must not offset it.
	if err := f.receive("k2", "Emzor", po.ID,
		types.ReceiveItem{ID: beta, PurchaseOrderItemID: po.Items[1].ID, Quantity: 3},
	); err != nil {
		t.Fatal(err)
	}
	if got = f.get(t, po.ID); got.Status != "received" {
		t.Fatalf("every line has arrived, so the order is received: %+v", got)
	}
}

// A delivery entered by hand with a related order: only some of the order arrived, with a product
// that was never on it. Rows that name a line count towards the order; the rest are plain stock.
func TestReceiptWithSomeItemsOnTheRelatedOrder(t *testing.T) {
	f := newFixture(t)
	alpha, beta, po := f.twoLineOrder(t)
	gamma := f.product(t, "Gamma")

	if err := f.receive("k1", "Emzor", po.ID,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: po.Items[0].ID, Quantity: 2},
		types.ReceiveItem{ID: gamma, Quantity: 7},
	); err != nil {
		t.Fatal(err)
	}
	got := f.get(t, po.ID)
	if got.Items[0].ReceivedQuantity != 2 || got.Items[1].ReceivedQuantity != 0 ||
		got.Status != "partial" || len(got.Items) != 2 {
		t.Fatalf("only the row on the order should count towards it: %+v", got)
	}
	for id, want := range map[int]int{alpha: 2, beta: 0, gamma: 7} {
		if stock := f.stock(t, id); stock != want {
			t.Fatalf("product %d: want %d in stock, got %d", id, want, stock)
		}
	}
}

func TestOverReceivedLineIsNotOutstanding(t *testing.T) {
	f := newFixture(t)
	alpha, _, po := f.twoLineOrder(t)
	if err := f.receive("k1", "Emzor", po.ID,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: po.Items[0].ID, Quantity: 14},
	); err != nil {
		t.Fatal(err)
	}
	moved, err := f.svc.MovePurchaseOrderOutstanding(
		f.ctx, po.ID, f.get(t, po.ID).Version, "Fidson", "supplier out of stock", f.uid,
	)
	if err != nil {
		t.Fatal(err)
	}
	next := f.get(t, moved)
	if len(next.Items) != 1 || next.Items[0].Name != "Beta" || next.Items[0].Quantity != 5 {
		t.Fatalf("only Beta is outstanding; Alpha arrived in full and more: %+v", next.Items)
	}
}

func TestConcurrentTransfersCreateOneOrder(t *testing.T) {
	f := newFixture(t)
	alpha := f.product(t, "Alpha")
	po := f.order(
		t,
		"Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)

	results := make(chan error, 2)
	version := f.get(t, po.ID).Version
	for _, supplier := range []string{"Fidson", "Neimeth"} {
		go func() {
			_, err := f.svc.MovePurchaseOrderOutstanding(
				f.ctx,
				po.ID,
				version,
				supplier,
				"out of stock",
				f.uid,
			)
			results <- err
		}()
	}
	var ok, conflict int
	for i := 0; i < 2; i++ {
		switch err := <-results; {
		case err == nil:
			ok++
		case status(err) == http.StatusConflict:
			conflict++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("one transfer should win and one conflict, got %d and %d", ok, conflict)
	}
	var orders int
	f.db.Get(
		&orders,
		`SELECT count(*) FROM purchase_order WHERE source_purchase_order_id = $1`,
		po.ID,
	)
	if orders != 1 {
		t.Fatalf("the outstanding items must exist on exactly one new order, got %d", orders)
	}
}

func TestStaleEditsAreRefused(t *testing.T) {
	f := newFixture(t)
	alpha := f.product(t, "Alpha")
	po := f.order(
		t,
		"Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)
	line := po.Items[0]

	// Person B loads the order, then person A saves an extra line.
	staleVersion := po.Version
	_, err := f.svc.SavePurchaseOrder(f.ctx, types.PurchaseOrderRequest{
		ID: po.ID, Version: po.Version, Supplier: "Emzor",
		Items: []types.PurchaseOrderItem{
			{ID: line.ID, ProductID: &alpha, Name: "Alpha", Quantity: 10},
			{Name: "Added by A", Quantity: 2},
		},
	}, f.uid)
	if err != nil {
		t.Fatal(err)
	}

	// B saves from the old copy: without the version check this would delete A's line.
	_, err = f.svc.SavePurchaseOrder(f.ctx, types.PurchaseOrderRequest{
		ID:       po.ID,
		Version:  staleVersion,
		Supplier: "Emzor",
		Items: []types.PurchaseOrderItem{
			{ID: line.ID, ProductID: &alpha, Name: "Alpha", Quantity: 12},
		},
	}, f.uid)
	if status(err) != http.StatusConflict {
		t.Fatalf("a stale edit should conflict, got %v", err)
	}
	got := f.get(t, po.ID)
	if len(got.Items) != 2 || got.Items[0].Quantity != 10 {
		t.Fatalf("the stale edit must not change anything: %+v", got.Items)
	}

	// A receipt also moves the version, so an editor holding an older copy cannot save over it.
	if err = f.receive(
		"k",
		"Emzor",
		po.ID,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: line.ID, Quantity: 3},
	); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.SavePurchaseOrder(f.ctx, types.PurchaseOrderRequest{
		ID:       po.ID,
		Version:  got.Version,
		Supplier: "Emzor",
		Items: []types.PurchaseOrderItem{
			{ID: line.ID, ProductID: &alpha, Name: "Alpha", Quantity: 10},
		},
	}, f.uid)
	if status(err) != http.StatusConflict {
		t.Fatalf("an edit made before a receipt should conflict, got %v", err)
	}

	// A closed order cannot be reopened by an edit that has the current version.
	current := f.get(t, po.ID)
	if err = f.svc.ClosePurchaseOrder(
		f.ctx,
		po.ID,
		f.get(t, po.ID).Version,
		"supplier cannot deliver",
		f.uid,
	); err != nil {
		t.Fatal(err)
	}
	closed := f.get(t, po.ID)
	_, err = f.svc.SavePurchaseOrder(f.ctx, types.PurchaseOrderRequest{
		ID:      po.ID,
		Version: closed.Version,
		Items:   []types.PurchaseOrderItem{{ID: line.ID, Name: "Alpha", Quantity: 10}},
	}, f.uid)
	if status(err) != http.StatusConflict ||
		f.get(t, po.ID).Status != constant.PurchaseOrderClosed {
		t.Fatalf("a closed order must stay closed, got %v", err)
	}
	if closed.Version <= current.Version {
		t.Fatal("closing should change the version")
	}
}

func TestAuditTrailOfAnOrder(t *testing.T) {
	f := newFixture(t)
	alpha := f.product(t, "Alpha")
	po := f.order(
		t,
		"Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)

	_, err := f.svc.SavePurchaseOrder(f.ctx, types.PurchaseOrderRequest{
		ID:       po.ID,
		Version:  po.Version,
		Supplier: "Emzor",
		Note:     "call first",
		Items: []types.PurchaseOrderItem{
			{ID: po.Items[0].ID, ProductID: &alpha, Name: "Alpha", Quantity: 12},
		},
	}, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.receive(
		"k",
		"Emzor",
		po.ID,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: po.Items[0].ID, Quantity: 5},
	); err != nil {
		t.Fatal(err)
	}
	if err = f.svc.ClosePurchaseOrder(
		f.ctx,
		po.ID,
		f.get(t, po.ID).Version,
		"supplier cannot deliver",
		f.uid,
	); err != nil {
		t.Fatal(err)
	}

	history, err := f.svc.GetPurchaseOrderHistory(f.ctx, po.ID, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, record := range history {
		actions = append(actions, record.Action)
		if record.Actor != "tester" {
			t.Fatalf("the actor should be recorded: %+v", record)
		}
	}
	// Newest first.
	want := []string{"closed", "received", "edited", "created"}
	if len(actions) != len(want) {
		t.Fatalf("expected %v, got %v", want, actions)
	}
	for i := range want {
		if actions[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, actions)
		}
	}
	if history[0].Reason != "supplier cannot deliver" {
		t.Fatalf("the reason should be stored: %+v", history[0])
	}

	if _, err = f.svc.GetPurchaseOrderHistory(
		f.ctx, 9999, f.uid,
	); status(
		err,
	) != http.StatusNotFound {
		t.Fatalf("history of an unknown order should be not found, got %v", err)
	}
}

func TestTransferAndAuditAreAtomic(t *testing.T) {
	f := newFixture(t)
	alpha := f.product(t, "Alpha")
	po := f.order(
		t,
		"Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)

	// Break the audit write for the second entry of the transfer. The whole transfer must roll
	// back: no new order, the original still open.
	f.db.MustExec(`
		CREATE FUNCTION fail_second_audit() RETURNS trigger AS $$
		BEGIN
			IF NEW.action = 'created' AND NEW.details ? 'moved_from_purchase_order_id' THEN
				RAISE EXCEPTION 'audit write failed';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql`)
	f.db.MustExec(
		`CREATE TRIGGER fail_audit BEFORE INSERT ON audit_log FOR EACH ROW EXECUTE FUNCTION fail_second_audit()`,
	)

	if _, err := f.svc.MovePurchaseOrderOutstanding(
		f.ctx,
		po.ID,
		po.Version,
		"Fidson",
		"out of stock",
		f.uid,
	); err == nil {
		t.Fatal("the transfer should fail when its audit record cannot be written")
	}
	got := f.get(t, po.ID)
	var orders int
	f.db.Get(&orders, `SELECT count(*) FROM purchase_order`)
	if got.Status != "open" || got.MovedToID != nil || orders != 1 {
		t.Fatalf("a failed transfer must leave nothing behind: %+v, %d orders", got, orders)
	}
}

func TestApprovalWorkflow(t *testing.T) {
	f := newFixture(t)
	f.db.MustExec(`INSERT INTO users (username, password) VALUES ('cashier', 'x'), ('other', 'x')`)
	var cashier, other int
	f.db.Get(&cashier, `SELECT id FROM users WHERE username = 'cashier'`)
	f.db.Get(&other, `SELECT id FROM users WHERE username = 'other'`)
	alpha := f.product(t, "Alpha")
	drafter := asUser(constant.DraftPurchaseOrderPermissionKey)
	items := []types.PurchaseOrderItem{{ProductID: &alpha, Name: "Alpha", Quantity: 10}}

	// A cashier writes a draft. It cannot be received against, and managers can already see it.
	id, err := f.svc.SavePurchaseOrder(
		drafter, types.PurchaseOrderRequest{Supplier: "Emzor", Items: items}, cashier,
	)
	if err != nil {
		t.Fatal(err)
	}
	draft := f.get(t, id)
	if draft.Status != "draft" || draft.CreatedBy != "cashier" || draft.Version != 1 {
		t.Fatalf("unexpected draft: %+v", draft)
	}
	if err = f.receive(
		"k",
		"Emzor",
		id,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: draft.Items[0].ID, Quantity: 1},
	); status(
		err,
	) != http.StatusConflict {
		t.Fatalf("an unapproved order cannot be received against, got %v", err)
	}
	counts, err := f.svc.CountPendingPurchaseOrders(f.ctx)
	if err != nil || counts.Drafts != 1 || counts.Pending != 0 {
		t.Fatalf("the manager should see one draft: %+v %v", counts, err)
	}

	// A user with no purchase order permission cannot see or change it. Another drafter can do
	// both: the draft is shared so nobody writes the same order twice.
	outsider := asUser()
	stranger := asUser(constant.DraftPurchaseOrderPermissionKey)
	if _, err = f.svc.GetPurchaseOrder(outsider, id, other); status(err) != http.StatusNotFound {
		t.Fatalf("someone without purchase order rights must not see the draft, got %v", err)
	}
	if _, err = f.svc.SavePurchaseOrder(
		outsider, types.PurchaseOrderRequest{ID: id, Version: draft.Version, Items: items}, other,
	); status(
		err,
	) != http.StatusForbidden {
		t.Fatalf("someone without purchase order rights must not edit the draft, got %v", err)
	}
	if _, err = f.svc.GetPurchaseOrder(stranger, id, other); err != nil {
		t.Fatalf("another drafter should see the draft, got %v", err)
	}
	items[0].Quantity = 12
	if _, err = f.svc.SavePurchaseOrder(stranger, types.PurchaseOrderRequest{
		ID:       id,
		Version:  draft.Version,
		Supplier: "Emzor",
		Items: []types.PurchaseOrderItem{
			{ID: draft.Items[0].ID, ProductID: &alpha, Name: "Alpha", Quantity: 12},
		},
	}, other); err != nil {
		t.Fatalf("another drafter should be able to fix the draft, got %v", err)
	}
	draft = f.get(t, id)

	// A stale copy (the author's, loaded before the second person saved) is refused.
	if _, err = f.svc.SavePurchaseOrder(
		drafter,
		types.PurchaseOrderRequest{ID: id, Version: draft.Version - 1, Items: items},
		cashier,
	); status(
		err,
	) != http.StatusConflict {
		t.Fatalf("a stale edit should conflict, got %v", err)
	}

	// "I'm done": anyone who can draft submits, not only the author. After that only a manager
	// can change it, unless it is pulled back to a draft.
	if err = f.svc.SubmitPurchaseOrder(
		outsider, id, draft.Version, other,
	); status(
		err,
	) != http.StatusForbidden {
		t.Fatalf("someone without purchase order rights cannot submit, got %v", err)
	}
	if err = f.svc.SubmitPurchaseOrder(stranger, id, draft.Version, other); err != nil {
		t.Fatalf("another drafter should be able to submit, got %v", err)
	}
	submitted := f.get(t, id)
	if submitted.Status != "pending_approval" || submitted.Version <= draft.Version {
		t.Fatalf("unexpected submitted order: %+v", submitted)
	}
	_, err = f.svc.SavePurchaseOrder(
		drafter,
		types.PurchaseOrderRequest{ID: id, Version: submitted.Version, Items: items},
		cashier,
	)
	if status(err) != http.StatusConflict {
		t.Fatalf("a drafter cannot change a submitted order, got %v", err)
	}

	// The author spots a mistake and pulls it back, edits it and submits it again.
	if err = f.svc.WithdrawPurchaseOrder(
		outsider, id, submitted.Version, other,
	); status(
		err,
	) != http.StatusForbidden {
		t.Fatalf("someone without purchase order rights cannot pull it back, got %v", err)
	}
	if err = f.svc.WithdrawPurchaseOrder(
		drafter, id, submitted.Version-1, cashier,
	); status(
		err,
	) != http.StatusConflict {
		t.Fatalf("a stale pull back should conflict, got %v", err)
	}
	if err = f.svc.WithdrawPurchaseOrder(drafter, id, submitted.Version, cashier); err != nil {
		t.Fatal(err)
	}
	withdrawn := f.get(t, id)
	if withdrawn.Status != "draft" || withdrawn.Version <= submitted.Version {
		t.Fatalf("unexpected pulled back order: %+v", withdrawn)
	}
	if err = f.svc.WithdrawPurchaseOrder(
		drafter, id, withdrawn.Version, cashier,
	); status(
		err,
	) != http.StatusConflict {
		t.Fatalf("a draft cannot be pulled back, got %v", err)
	}
	if err = f.svc.SubmitPurchaseOrder(drafter, id, withdrawn.Version, cashier); err != nil {
		t.Fatal(err)
	}
	submitted = f.get(t, id)
	counts, _ = f.svc.CountPendingPurchaseOrders(f.ctx)
	if counts.Pending != 1 || counts.Drafts != 0 {
		t.Fatalf("the manager should see one order waiting: %+v", counts)
	}

	// Every drafter and manager sees the order; someone with no purchase order rights sees only
	// their own, so nothing.
	mine, _ := f.svc.ListPurchaseOrders(drafter, "drafts", cashier)
	theirs, _ := f.svc.ListPurchaseOrders(stranger, "drafts", other)
	all, _ := f.svc.ListPurchaseOrders(f.ctx, "drafts", f.uid)
	none, _ := f.svc.ListPurchaseOrders(outsider, "drafts", other)
	if len(mine) != 1 || len(theirs) != 1 || len(all) != 1 || len(none) != 0 {
		t.Fatalf("visibility wrong: author %d, other drafter %d, manager %d, outsider %d",
			len(mine), len(theirs), len(all), len(none))
	}

	// A cashier cannot approve; the manager edits, then approves.
	if err = f.svc.ApprovePurchaseOrder(
		drafter, id, submitted.Version, cashier,
	); status(
		err,
	) != http.StatusForbidden {
		t.Fatalf("a cashier cannot approve, got %v", err)
	}
	_, err = f.svc.SavePurchaseOrder(f.ctx, types.PurchaseOrderRequest{
		ID:       id,
		Version:  submitted.Version,
		Supplier: "Emzor",
		Note:     "approved with changes",
		Items: []types.PurchaseOrderItem{
			{ID: submitted.Items[0].ID, ProductID: &alpha, Name: "Alpha", Quantity: 8},
			{Name: "Added by manager", Quantity: 2},
		},
	}, f.uid)
	if err != nil {
		t.Fatal(err)
	}
	edited := f.get(t, id)
	if edited.Status != "pending_approval" || len(edited.Items) != 2 {
		t.Fatalf("a manager's edit keeps the order pending: %+v", edited)
	}
	if err = f.svc.ApprovePurchaseOrder(
		f.ctx, id, submitted.Version, f.uid,
	); status(
		err,
	) != http.StatusConflict {
		t.Fatalf("approving a stale copy should conflict, got %v", err)
	}
	if err = f.svc.ApprovePurchaseOrder(f.ctx, id, edited.Version, f.uid); err != nil {
		t.Fatal(err)
	}
	approved := f.get(t, id)
	if approved.Status != "open" || approved.ApprovedBy != "tester" || approved.ApprovedAt == nil {
		t.Fatalf("unexpected approved order: %+v", approved)
	}
	if err = f.svc.ApprovePurchaseOrder(
		f.ctx, id, approved.Version, f.uid,
	); status(
		err,
	) != http.StatusConflict {
		t.Fatalf("an open order cannot be approved again, got %v", err)
	}

	// Cashiers still see it, read-only, in the active tab as well, and can read its history.
	if got, err := f.svc.GetPurchaseOrder(
		drafter, id, cashier,
	); err != nil ||
		got.Status != "open" {
		t.Fatalf("the author should still see the approved order: %+v %v", got, err)
	}
	if active, _ := f.svc.ListPurchaseOrders(stranger, "active", other); len(active) != 1 {
		t.Fatalf(
			"another drafter should see the approved order in the active tab, got %d", len(active),
		)
	}
	if _, err = f.svc.SavePurchaseOrder(
		drafter,
		types.PurchaseOrderRequest{ID: id, Version: approved.Version, Items: items},
		cashier,
	); status(
		err,
	) != http.StatusForbidden {
		t.Fatalf("the author cannot edit an approved order, got %v", err)
	}
	if err = f.svc.ClosePurchaseOrder(
		drafter, id, approved.Version, "no longer needed", cashier,
	); status(
		err,
	) != http.StatusForbidden {
		t.Fatalf("a cashier cannot close an order, got %v", err)
	}
	history, err := f.svc.GetPurchaseOrderHistory(drafter, id, cashier)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, record := range history {
		actions = append(actions, record.Action)
	}
	want := []string{
		"approved", "edited", "submitted", "withdrawn", "submitted", "edited", "created",
	}
	if len(actions) != len(want) {
		t.Fatalf("expected %v, got %v", want, actions)
	}
	for i := range want {
		if actions[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, actions)
		}
	}
	if _, err = f.svc.GetPurchaseOrderHistory(stranger, id, other); err != nil {
		t.Fatalf("another drafter may read the activity, got %v", err)
	}
	if _, err = f.svc.GetPurchaseOrderHistory(
		outsider, id, other,
	); status(
		err,
	) != http.StatusNotFound {
		t.Fatalf("someone without purchase order rights must not read the activity, got %v", err)
	}

	// Once approved it behaves like any open order.
	if err = f.receive(
		"k2",
		"Emzor",
		id,
		types.ReceiveItem{ID: alpha, PurchaseOrderItemID: approved.Items[0].ID, Quantity: 8},
	); err != nil {
		t.Fatal(err)
	}
}

func TestRejectingADraft(t *testing.T) {
	f := newFixture(t)
	f.db.MustExec(`INSERT INTO users (username, password) VALUES ('cashier', 'x')`)
	var cashier int
	f.db.Get(&cashier, `SELECT id FROM users WHERE username = 'cashier'`)
	drafter := asUser(constant.DraftPurchaseOrderPermissionKey)

	// Managers can reject a draft the author has not even submitted.
	id, err := f.svc.SavePurchaseOrder(
		drafter,
		types.PurchaseOrderRequest{Items: []types.PurchaseOrderItem{{Name: "Thing", Quantity: 1}}},
		cashier,
	)
	if err != nil {
		t.Fatal(err)
	}
	draft := f.get(t, id)
	if err = f.svc.RejectPurchaseOrder(
		drafter, id, draft.Version, "not needed", cashier,
	); status(
		err,
	) != http.StatusForbidden {
		t.Fatalf("a cashier cannot reject, got %v", err)
	}
	if err = f.svc.RejectPurchaseOrder(
		f.ctx, id, draft.Version, "", f.uid,
	); status(
		err,
	) != http.StatusBadRequest {
		t.Fatalf("rejecting needs a reason, got %v", err)
	}
	if err = f.svc.ClosePurchaseOrder(
		f.ctx, id, draft.Version, "not needed", f.uid,
	); status(
		err,
	) != http.StatusConflict {
		t.Fatalf("an unapproved order is rejected, not closed, got %v", err)
	}
	if err = f.svc.RejectPurchaseOrder(
		f.ctx, id, draft.Version, "we already have stock", f.uid,
	); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, id); got.Status != "closed" || got.ApprovedAt != nil {
		t.Fatalf("a rejected order is closed and was never approved, got %+v", got)
	}
	history, _ := f.svc.GetPurchaseOrderHistory(f.ctx, id, f.uid)
	if history[0].Action != "rejected" || history[0].Reason != "we already have stock" ||
		history[0].Actor != "tester" {
		t.Fatalf("the rejection should be recorded: %+v", history[0])
	}
}

func TestManagersCreateApprovedOrdersAndOthersNeedPermission(t *testing.T) {
	f := newFixture(t)
	items := []types.PurchaseOrderItem{{Name: "Thing", Quantity: 1}}
	if po := f.order(
		t, "Emzor", items...); po.Status != "open" || po.ApprovedBy != "tester" ||
		po.ApprovedAt == nil {
		t.Fatalf("a manager's order starts open and approved by its author: %+v", po)
	}
	if _, err := f.svc.SavePurchaseOrder(
		asUser(), types.PurchaseOrderRequest{Items: items}, f.uid,
	); status(
		err,
	) != http.StatusForbidden {
		t.Fatalf("a user with neither permission cannot create orders, got %v", err)
	}
}

// draft is a draft written by a cashier, who has no approval permission.
func (f *fixture) draft(
	t *testing.T, supplier string, items ...types.PurchaseOrderItem,
) types.PurchaseOrder {
	t.Helper()
	id, err := f.svc.SavePurchaseOrder(
		asUser(constant.DraftPurchaseOrderPermissionKey),
		types.PurchaseOrderRequest{Supplier: supplier, Items: items},
		f.uid,
	)
	if err != nil {
		t.Fatal(err)
	}
	return f.get(t, id)
}

func (f *fixture) merge(open, draft types.PurchaseOrder) error {
	return f.svc.MergePurchaseOrder(f.ctx, open.ID, types.MergePurchaseOrderRequest{
		Version: open.Version, DraftID: draft.ID, DraftVersion: draft.Version,
	}, f.uid)
}

func quantities(order types.PurchaseOrder) map[string]int {
	got := map[string]int{}
	for _, item := range order.Items {
		got[item.Name] = item.Quantity
	}
	return got
}

func TestMergeDraftIntoOpenOrder(t *testing.T) {
	f := newFixture(t)
	alpha, beta, gamma := f.product(t, "Alpha"), f.product(t, "Beta"), f.product(t, "Gamma")
	open := f.order(t, "Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
		types.PurchaseOrderItem{ProductID: &beta, Name: "Beta", Quantity: 5},
	)
	draft := f.draft(t, "Fidson",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 15},
		types.PurchaseOrderItem{ProductID: &gamma, Name: "Gamma", Quantity: 3},
	)

	if err := f.merge(open, draft); err != nil {
		t.Fatal(err)
	}

	merged := f.get(t, open.ID)
	if merged.Status != constant.PurchaseOrderDraft {
		t.Fatalf("the merged order should be a draft, got %s", merged.Status)
	}
	if merged.ApprovedAt != nil || merged.ApprovedBy != "" {
		t.Fatalf(
			"the approval stamp should be cleared, got %v %q", merged.ApprovedAt, merged.ApprovedBy,
		)
	}
	if merged.Supplier != "Emzor" {
		t.Fatalf("the open order keeps its supplier, got %q", merged.Supplier)
	}
	want := map[string]int{"Alpha": 15, "Beta": 5, "Gamma": 3}
	got := quantities(merged)
	if len(got) != len(want) || got["Alpha"] != 15 || got["Beta"] != 5 || got["Gamma"] != 3 {
		t.Fatalf("expected %v, got %v", want, got)
	}
	if merged.Version <= open.Version {
		t.Fatalf("the version should have moved on from %d, got %d", open.Version, merged.Version)
	}
	if retired := f.get(t, draft.ID); retired.Status != constant.PurchaseOrderClosed {
		t.Fatalf("the old draft should be closed, got %s", retired.Status)
	}
	for _, id := range []int{open.ID, draft.ID} {
		n := f.count(t, `SELECT count(*) FROM audit_log
			WHERE entity_type = 'purchase_order' AND entity_id = $1 AND action = 'merged'`, id)
		if n != 1 {
			t.Fatalf("order %d: expected one merged audit entry, got %d", id, n)
		}
	}
}

func TestMergeRefusesAnOrderWithReceivedStock(t *testing.T) {
	f := newFixture(t)
	alpha, beta := f.product(t, "Alpha"), f.product(t, "Beta")
	open := f.order(t, "Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)
	draft := f.draft(t, "",
		types.PurchaseOrderItem{ProductID: &beta, Name: "Beta", Quantity: 3},
	)
	line := types.ReceiveItem{ID: alpha, PurchaseOrderItemID: open.Items[0].ID, Quantity: 4}
	if err := f.receive("k1", "Emzor", open.ID, line); err != nil {
		t.Fatal(err)
	}
	open = f.get(t, open.ID)

	if err := f.merge(open, draft); status(err) != http.StatusConflict {
		t.Fatalf("expected 409, got %v", err)
	}
	if got := f.get(
		t, open.ID,
	); got.Status != constant.PurchaseOrderPartial ||
		len(got.Items) != 1 {
		t.Fatalf(
			"the partial order must be untouched, got %s with %d lines", got.Status, len(got.Items),
		)
	}
	if got := f.get(t, draft.ID); got.Status != constant.PurchaseOrderDraft {
		t.Fatalf("the draft must be untouched, got %s", got.Status)
	}
}

func TestMergeTwoApprovedOrders(t *testing.T) {
	f := newFixture(t)
	alpha, beta := f.product(t, "Alpha"), f.product(t, "Beta")
	kept := f.order(t, "Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)
	other := f.order(t, "Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 4},
		types.PurchaseOrderItem{ProductID: &beta, Name: "Beta", Quantity: 6},
	)

	if err := f.merge(kept, other); err != nil {
		t.Fatal(err)
	}

	merged := f.get(t, kept.ID)
	if merged.Status != constant.PurchaseOrderDraft || merged.ApprovedAt != nil {
		t.Fatalf("the kept order should be an unapproved draft, got %s %v",
			merged.Status, merged.ApprovedAt)
	}
	if got := quantities(merged); len(got) != 2 || got["Alpha"] != 10 || got["Beta"] != 6 {
		t.Fatalf("expected Alpha 10 and Beta 6, got %v", got)
	}
	if closed := f.get(t, other.ID); closed.Status != constant.PurchaseOrderClosed {
		t.Fatalf("the merged order should be closed, got %s", closed.Status)
	}
}

func TestPullBackApprovedOrder(t *testing.T) {
	f := newFixture(t)
	alpha := f.product(t, "Alpha")
	order := f.order(t, "Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)
	drafter := asUser(constant.DraftPurchaseOrderPermissionKey)
	if err := f.svc.WithdrawPurchaseOrder(
		drafter, order.ID, order.Version, f.uid,
	); status(err) != http.StatusForbidden {
		t.Fatalf("a drafter must not pull back an approved order, got %v", err)
	}

	if err := f.svc.WithdrawPurchaseOrder(f.ctx, order.ID, order.Version, f.uid); err != nil {
		t.Fatal(err)
	}
	got := f.get(t, order.ID)
	if got.Status != constant.PurchaseOrderDraft || got.ApprovedAt != nil || got.ApprovedBy != "" {
		t.Fatalf("expected an unapproved draft, got %s %v %q",
			got.Status, got.ApprovedAt, got.ApprovedBy)
	}
	n := f.count(t, `SELECT count(*) FROM audit_log
		WHERE entity_type = 'purchase_order' AND entity_id = $1 AND action = 'withdrawn'
		AND details->>'status_before' = 'open'`, order.ID)
	if n != 1 {
		t.Fatalf("expected one withdrawn audit entry from open, got %d", n)
	}

	// Received stock keeps an order approved.
	received := f.order(t, "Emzor",
		types.PurchaseOrderItem{ProductID: &alpha, Name: "Alpha", Quantity: 10},
	)
	line := types.ReceiveItem{ID: alpha, PurchaseOrderItemID: received.Items[0].ID, Quantity: 2}
	if err := f.receive("k1", "Emzor", received.ID, line); err != nil {
		t.Fatal(err)
	}
	received = f.get(t, received.ID)
	if err := f.svc.WithdrawPurchaseOrder(
		f.ctx, received.ID, received.Version, f.uid,
	); status(err) != http.StatusConflict {
		t.Fatalf("expected 409 for an order with received stock, got %v", err)
	}
}

func TestConcurrentMergesOfOneDraftCommitOnce(t *testing.T) {
	f := newFixture(t)
	alpha, beta := f.product(t, "Alpha"), f.product(t, "Beta")
	line := func(product *int, name string, quantity int) types.PurchaseOrderItem {
		return types.PurchaseOrderItem{ProductID: product, Name: name, Quantity: quantity}
	}
	first := f.order(t, "Emzor", line(&alpha, "Alpha", 1))
	second := f.order(t, "Fidson", line(&alpha, "Alpha", 2))
	draft := f.draft(t, "", line(&beta, "Beta", 3))

	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, open := range []types.PurchaseOrder{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- f.merge(open, draft)
		}()
	}
	wg.Wait()
	close(results)
	var ok, refused int
	for err := range results {
		switch {
		case err == nil:
			ok++
		case status(err) == http.StatusConflict:
			refused++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 || refused != 1 {
		t.Fatalf("one merge should win and one conflict, got %d and %d", ok, refused)
	}
	withBeta := f.count(t, `SELECT count(*) FROM purchase_order_item i
		JOIN purchase_order o ON o.id = i.purchase_order_id
		WHERE o.status <> 'closed' AND i.product_id = $1`, beta)
	if withBeta != 1 {
		t.Fatalf("the draft's line should land on exactly one order, got %d", withBeta)
	}
}

func TestMergedOrderGoesThroughApprovalAgain(t *testing.T) {
	f := newFixture(t)
	alpha, beta := f.product(t, "Alpha"), f.product(t, "Beta")
	line := func(product *int, name string, quantity int) types.PurchaseOrderItem {
		return types.PurchaseOrderItem{ProductID: product, Name: name, Quantity: quantity}
	}
	open := f.order(t, "Emzor", line(&alpha, "Alpha", 10))
	draft := f.draft(t, "", line(&beta, "Beta", 3))
	if err := f.merge(open, draft); err != nil {
		t.Fatal(err)
	}

	merged := f.get(t, open.ID)
	if err := f.svc.SubmitPurchaseOrder(f.ctx, merged.ID, merged.Version, f.uid); err != nil {
		t.Fatal(err)
	}
	merged = f.get(t, open.ID)
	if err := f.svc.ApprovePurchaseOrder(f.ctx, merged.ID, merged.Version, f.uid); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, open.ID); got.Status != constant.PurchaseOrderOpen || got.ApprovedAt == nil {
		t.Fatalf("expected an approved open order, got %s", got.Status)
	}
}
