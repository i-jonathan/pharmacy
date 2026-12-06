package service_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"pharmacy/httperror"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"pharmacy/service"
)

// stockTake is a fixture with an in-progress stock taking.
type stockTake struct {
	*fixture
	takes service.StockTakingService
	sales service.SaleService
	id    int
}

func newStockTake(t *testing.T) *stockTake {
	t.Helper()
	f := newFixture(t)
	st := &stockTake{
		fixture: f,
		takes:   service.NewStockTakingService(repository.NewStore(f.db)),
		sales:   service.NewSaleService(repository.NewStore(f.db)),
	}
	id, err := st.takes.CreateStockTaking(
		f.ctx, types.StockTakingData{Name: "December", CreatedByID: f.uid},
	)
	if err != nil {
		t.Fatal(err)
	}
	st.id = id
	return st
}

func intp(n int) *int { return &n }

func strp(s string) *string { return &s }

// save sends a count as the dashboard does.
func (st *stockTake) save(productID int, dispensary, store *int, notes string) error {
	return st.takes.UpdateStockTakingItemCount(st.ctx, types.StockTakingItemCount{
		StockTakingID: st.id, ProductID: productID, UpdatedByID: st.uid,
		DispensaryCount: dispensary, StoreCount: store, Notes: strp(notes),
	})
}

func (st *stockTake) mustSave(t *testing.T, productID int, dispensary, store *int, notes string) {
	t.Helper()
	if err := st.save(productID, dispensary, store, notes); err != nil {
		t.Fatal(err)
	}
}

func (st *stockTake) complete(t *testing.T) {
	t.Helper()
	if err := st.takes.CompleteStockTaking(st.ctx, st.id, st.uid); err != nil {
		t.Fatal(err)
	}
}

func (st *stockTake) sell(t *testing.T, productID, quantity int) {
	t.Helper()
	var priceID int
	if err := st.db.Get(
		&priceID, `SELECT id FROM product_price WHERE product_id = $1`, productID,
	); err != nil {
		t.Fatal(err)
	}
	total := float64(150 * quantity)
	_, err := st.sales.CreateSale(asUser(), types.Sale{
		CashierID: st.uid, IdempotencyKey: time.Now().Format(time.RFC3339Nano),
		Subtotal: total, Total: total,
		Items: []types.SaleItem{{
			ProductID: productID, Quantity: quantity, PriceID: priceID, UnitPrice: 150,
			Total: total,
		}},
		Payments: []types.SalePayment{{Amount: total, PaymentMethod: "Cash"}},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (st *stockTake) snapshot(t *testing.T, productID int) int {
	t.Helper()
	return st.count(t, `SELECT snapshot_quantity FROM stock_taking_item
		WHERE stock_taking_id = $1 AND product_id = $2`, st.id, productID)
}

func refusedWith(err error, code int, reason string) bool {
	var refusal *httperror.HTTPError
	return errors.As(err, &refusal) && refusal.Code == code &&
		(reason == "" || refusal.Reason == reason)
}

// The card's scenario: the product is first saved at 50, 5 are sold, and the count is corrected
// to 45, which is what's on the shelf. The sale must not be taken off a second time.
func TestARecountAfterASaleIsNotTakenOffTwice(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 50)

	st.mustSave(t, pid, intp(50), nil, "")
	st.sell(t, pid, 5)
	st.mustSave(t, pid, intp(45), nil, "")
	if got := st.snapshot(t, pid); got != 45 {
		t.Fatalf("snapshot after recount %d, want 45", got)
	}

	// Sold after its count: stands on top of the count.
	st.sell(t, pid, 2)
	st.complete(t)
	if got := st.stock(t, pid); got != 43 {
		t.Fatalf("stock %d, want 43 (45 counted, 2 sold since)", got)
	}
}

func TestStockReceivedAfterACountIsKept(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Amoxil", 10)

	st.mustSave(t, pid, intp(8), intp(0), "") // 2 missing
	if err := st.receive("rcv", "Emzor", 0,
		types.ReceiveItem{ID: pid, Quantity: 6}); err != nil {
		t.Fatal(err)
	}
	st.complete(t)
	if got := st.stock(t, pid); got != 14 {
		t.Fatalf("stock %d, want 14 (8 counted, 6 received since)", got)
	}
}

func TestANoteOnlySaveLeavesTheSnapshotAndStockAlone(t *testing.T) {
	st := newStockTake(t)
	uncounted := st.stocked(t, "Vitamin C", 30)
	counted := st.stocked(t, "Zinc", 20)

	// A note on a product nobody has counted stores no counts...
	st.mustSave(t, uncounted, nil, nil, "box damaged")
	if n := st.count(t, `SELECT COUNT(*) FROM stock_taking_item WHERE product_id = $1
		AND dispensary_count IS NULL AND store_count IS NULL`, uncounted); n != 1 {
		t.Fatal("a note-only save stored counts")
	}

	// ...and a note saved after a sale keeps the count's snapshot.
	st.mustSave(t, counted, intp(20), nil, "")
	st.sell(t, counted, 4)
	st.mustSave(t, counted, intp(20), nil, "two on the top shelf")
	if got := st.snapshot(t, counted); got != 20 {
		t.Fatalf("snapshot moved to %d on a note-only save, want 20", got)
	}

	st.complete(t)
	if got := st.stock(t, uncounted); got != 30 {
		t.Fatalf("uncounted stock %d, want 30 untouched", got)
	}
	if got := st.stock(t, counted); got != 16 {
		t.Fatalf("counted stock %d, want 16 (20 counted, 4 sold since)", got)
	}
}

func TestANegativeOrHugeCountIsRefused(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 5)

	if err := st.save(pid, intp(-1), nil, ""); !refusedWith(err, http.StatusBadRequest, "") {
		t.Fatalf("want 400 for a negative count, got %v", err)
	}
	if err := st.save(pid, nil, intp(-3), ""); !refusedWith(err, http.StatusBadRequest, "") {
		t.Fatalf("want 400 for a negative store count, got %v", err)
	}
	tooMany := service.MaxStockTakingCount + 1
	if err := st.save(pid, intp(tooMany), nil, ""); !refusedWith(err, http.StatusBadRequest, "") {
		t.Fatalf("want 400 for a count over the limit, got %v", err)
	}
	if n := st.count(t, `SELECT COUNT(*) FROM stock_taking_item`); n != 0 {
		t.Fatal("a refused count wrote a row")
	}
}

func TestACompletedStockTakingTakesNoCountsAndCompletesOnce(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 10)
	st.mustSave(t, pid, intp(7), nil, "")
	st.complete(t)

	if err := st.save(pid, intp(9), nil, ""); !refusedWith(
		err, http.StatusConflict, "not_in_progress",
	) {
		t.Fatalf("want 409 not_in_progress for a count after completion, got %v", err)
	}
	err := st.takes.CompleteStockTaking(st.ctx, st.id, st.uid)
	if !refusedWith(err, http.StatusConflict, "not_in_progress") {
		t.Fatalf("want 409 not_in_progress completing twice, got %v", err)
	}
	if got := st.stock(t, pid); got != 7 {
		t.Fatalf("stock %d, want 7", got)
	}
}

func TestACountForAnUnknownStockTakingIsNotFound(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 10)
	err := st.takes.UpdateStockTakingItemCount(st.ctx, types.StockTakingItemCount{
		StockTakingID: st.id + 99, ProductID: pid, UpdatedByID: st.uid, DispensaryCount: intp(1),
	})
	if !refusedWith(err, http.StatusNotFound, "") {
		t.Fatalf("want 404, got %v", err)
	}
}

func TestTwoCompletionsAtOnceAdjustStockOnce(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 10)
	st.mustSave(t, pid, intp(4), nil, "")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = st.takes.CompleteStockTaking(st.ctx, st.id, st.uid)
		}()
	}
	wg.Wait()

	if got := st.stock(t, pid); got != 4 {
		t.Fatalf("stock %d, want 4 (posted once); errors %v", got, errs)
	}
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !refusedWith(err, http.StatusConflict, "not_in_progress") {
			t.Fatalf("unexpected error %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d completions succeeded, want 1", ok)
	}
}

func TestTwoFirstSavesAtOnceBothLand(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 10)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		errs[0] = st.takes.UpdateStockTakingItemCount(st.ctx, types.StockTakingItemCount{
			StockTakingID: st.id, ProductID: pid, UpdatedByID: st.uid, DispensaryCount: intp(6),
		})
	}()
	go func() {
		defer wg.Done()
		errs[1] = st.takes.UpdateStockTakingItemCount(st.ctx, types.StockTakingItemCount{
			StockTakingID: st.id, ProductID: pid, UpdatedByID: st.uid, StoreCount: intp(3),
		})
	}()
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
	if n := st.count(t, `SELECT COUNT(*) FROM stock_taking_item WHERE product_id = $1
		AND dispensary_count = 6 AND store_count = 3`, pid); n != 1 {
		t.Fatal("one of the two counts was lost")
	}
}

// A count saved while another transaction holds the product (an adjustment, sale or receipt in
// flight) waits for it, so its snapshot includes that change.
func TestACountWaitsForAStockChangeInFlight(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 10)

	tx := st.db.MustBegin()
	tx.MustExec(`SELECT id FROM product WHERE id = $1 FOR NO KEY UPDATE`, pid)
	tx.MustExec(`INSERT INTO stock_movement (product_id, quantity, reference_id, movement_type)
		VALUES ($1, 5, 0, 'IN_MANUAL_ADJUSTMENT')`, pid)

	done := make(chan error, 1)
	go func() { done <- st.save(pid, intp(15), nil, "") }()
	select {
	case err := <-done:
		tx.Rollback()
		t.Fatalf("the count saved while the product was locked (err %v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := st.snapshot(t, pid); got != 15 {
		t.Fatalf("snapshot %d, want 15 (including the change in flight)", got)
	}
}

// Completion locks the products it posts to, so a sale in flight on one of them finishes first
// and the next sale reads stock after the completion.
func TestCompletionWaitsForASaleInFlight(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 10)
	st.mustSave(t, pid, intp(6), nil, "")

	tx := st.db.MustBegin()
	tx.MustExec(`SELECT id FROM product WHERE id = $1 FOR NO KEY UPDATE`, pid)

	done := make(chan error, 1)
	go func() { done <- st.takes.CompleteStockTaking(st.ctx, st.id, st.uid) }()
	select {
	case err := <-done:
		tx.Rollback()
		t.Fatalf("completion posted while the product was locked (err %v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := st.stock(t, pid); got != 6 {
		t.Fatalf("stock %d, want 6", got)
	}
}

// Completion reads only rows with a count; a product nobody touched keeps its stock. (Before T-111
// it read every product and set each uncounted one to zero.)
func TestAProductNotCountedKeepsItsStock(t *testing.T) {
	st := newStockTake(t)
	counted := st.stocked(t, "Panadol", 10)
	untouched := st.stocked(t, "Amoxil", 25)
	st.mustSave(t, counted, intp(9), nil, "")
	st.complete(t)
	if got := st.stock(t, untouched); got != 25 {
		t.Fatalf("stock of a product nobody counted is %d, want 25", got)
	}
}

// Clearing both boxes puts a product back to not counted: completion leaves it alone.
func TestClearingACountMakesTheProductNotCountedAgain(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Amoxil", 120)

	st.mustSave(t, pid, intp(5), intp(2), "")
	err := st.takes.UpdateStockTakingItemCount(st.ctx, types.StockTakingItemCount{
		StockTakingID: st.id, ProductID: pid, UpdatedByID: st.uid,
		DispensarySent: true, StoreSent: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := st.count(t, `SELECT COUNT(*) FROM stock_taking_item WHERE product_id = $1
		AND dispensary_count IS NULL AND store_count IS NULL`, pid); n != 1 {
		t.Fatal("the counts were not cleared")
	}
	st.complete(t)
	if got := st.stock(t, pid); got != 120 {
		t.Fatalf("stock %d, want 120 untouched", got)
	}
}

// A row with no count shows today's stock as System, not the stock when its note was saved.
func TestARowWithoutACountShowsTodaysStock(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Zinc", 50)
	st.mustSave(t, pid, nil, nil, "top shelf")
	st.sell(t, pid, 20)

	items, err := st.takes.FetchStockTakingItems(st.ctx, st.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ProductID == pid {
			if item.SnapshotQuantity == nil || *item.SnapshotQuantity != 30 {
				t.Fatalf("System shows %v, want 30", item.SnapshotQuantity)
			}
			return
		}
	}
	t.Fatal("product missing from the items")
}

// A save that leaves the counts out (a note edited on a page that hasn't seen someone else's count)
// keeps the stored counts.
func TestASaveWithoutCountsKeepsSomeoneElsesCount(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 20)
	st.mustSave(t, pid, intp(10), intp(4), "")

	var body types.StockTakingItemCount
	if err := json.Unmarshal([]byte(`{"notes": "top shelf", "updated_expiry": null}`),
		&body); err != nil {
		t.Fatal(err)
	}
	body.StockTakingID, body.ProductID, body.UpdatedByID = st.id, pid, st.uid
	if err := st.takes.UpdateStockTakingItemCount(st.ctx, body); err != nil {
		t.Fatal(err)
	}
	if n := st.count(t, `SELECT COUNT(*) FROM stock_taking_item WHERE product_id = $1
		AND dispensary_count = 10 AND store_count = 4 AND notes = 'top shelf'`, pid); n != 1 {
		t.Fatal("a save without counts changed the stored counts")
	}
}

// saveExpiry sends a count with an expiry, as the dashboard does after the expiry box is changed.
func (st *stockTake) saveExpiry(t *testing.T, productID int, expiry string) {
	t.Helper()
	err := st.takes.UpdateStockTakingItemCount(st.ctx, types.StockTakingItemCount{
		StockTakingID: st.id, ProductID: productID, UpdatedByID: st.uid,
		DispensaryCount: intp(5), UpdatedExpiry: strp(expiry),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (st *stockTake) setExpiry(t *testing.T, productID int, expiry string) {
	t.Helper()
	if _, err := st.db.Exec(
		`UPDATE product SET current_expiry = $2 WHERE id = $1`, productID, expiry,
	); err != nil {
		t.Fatal(err)
	}
}

func (st *stockTake) expiry(t *testing.T, productID int) string {
	t.Helper()
	var expiry *string
	if err := st.db.Get(&expiry,
		`SELECT to_char(current_expiry, 'YYYY-MM-DD') FROM product WHERE id = $1`, productID,
	); err != nil {
		t.Fatal(err)
	}
	if expiry == nil {
		return ""
	}
	return *expiry
}

func (st *stockTake) expiryAudits(t *testing.T, productID int) []string {
	t.Helper()
	var details []string
	if err := st.db.Select(&details, `SELECT details::text FROM audit_log
		WHERE entity_type = 'product' AND entity_id = $1 AND action = 'expiry_changed'
		ORDER BY id`, productID); err != nil {
		t.Fatal(err)
	}
	return details
}

// A count or note saved without an expiry leaves the product's expiry as it is, set or not. This
// guards the server side only: T-158's overwrite came from the dashboard sending the expiry on
// every save, which is checked in the browser (there are no JS tests).
func TestASaveWithoutAnExpiryLeavesTheExpiryAlone(t *testing.T) {
	st := newStockTake(t)
	set := st.stocked(t, "Panadol", 20)
	st.setExpiry(t, set, "2027-05-01")
	empty := st.stocked(t, "Zinc", 20)
	st.mustSave(t, set, intp(10), nil, "")
	st.mustSave(t, empty, nil, nil, "top shelf")
	if got := st.expiry(t, set); got != "2027-05-01" {
		t.Fatalf("expiry %q, want 2027-05-01", got)
	}
	if got := st.expiry(t, empty); got != "" {
		t.Fatalf("expiry %q, want none", got)
	}
}

// A changed expiry is saved with an audit entry of what it replaced; the same date again writes
// nothing.
func TestAnExpiryChangedInAStockTakeIsAudited(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Panadol", 20)
	st.setExpiry(t, pid, "2027-05-01")

	st.saveExpiry(t, pid, "2027-09-01")
	if got := st.expiry(t, pid); got != "2027-09-01" {
		t.Fatalf("expiry %q, want 2027-09-01", got)
	}
	audits := st.expiryAudits(t, pid)
	if len(audits) != 1 {
		t.Fatalf("%d audit entries, want 1", len(audits))
	}
	st.checkExpiryAudit(t, audits[0], "2027-05-01", "2027-09-01")

	st.saveExpiry(t, pid, "2027-09-01")
	if n := len(st.expiryAudits(t, pid)); n != 1 {
		t.Fatalf("the same expiry again wrote %d audit entries, want 1 in all", n)
	}
}

// The items carry the expiry actually stored, so the dashboard can show "—" when there is none.
func TestTheItemsShowTheStoredExpiry(t *testing.T) {
	st := newStockTake(t)
	set := st.stocked(t, "Panadol", 20)
	st.setExpiry(t, set, "2027-05-01")
	empty := st.stocked(t, "Zinc", 20)

	items, err := st.takes.FetchStockTakingItems(st.ctx, st.id)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, item := range items {
		switch item.ProductID {
		case set:
			seen++
			if item.CurrentExpiry == nil ||
				item.CurrentExpiry.Format("2006-01-02") != "2027-05-01" {
				t.Fatalf("stored expiry %v, want 2027-05-01", item.CurrentExpiry)
			}
		case empty:
			seen++
			if item.CurrentExpiry != nil {
				t.Fatalf("stored expiry %v, want none", item.CurrentExpiry)
			}
		}
	}
	if seen != 2 {
		t.Fatal("products missing from the items")
	}
}

// checkExpiryAudit checks an expiry_changed entry: from ("" for none), to and the stock taking.
func (st *stockTake) checkExpiryAudit(t *testing.T, audit, from, to string) {
	t.Helper()
	var details struct {
		From          *string `json:"from"`
		To            *string `json:"to"`
		StockTakingID int     `json:"stock_taking_id"`
	}
	if err := json.Unmarshal([]byte(audit), &details); err != nil {
		t.Fatal(err)
	}
	day := func(s *string) string {
		if s == nil {
			return ""
		}
		return strings.SplitN(*s, "T", 2)[0]
	}
	if day(details.From) != from || day(details.To) != to || details.StockTakingID != st.id {
		t.Fatalf("audit details %s, want from %q to %q", audit, from, to)
	}
}

// A product with no expiry gets the one read off the shelf, audited as from none.
func TestAnExpirySetOnAProductWithoutOneIsAudited(t *testing.T) {
	st := newStockTake(t)
	pid := st.stocked(t, "Zinc", 20)
	st.saveExpiry(t, pid, "2027-09-01")
	if got := st.expiry(t, pid); got != "2027-09-01" {
		t.Fatalf("expiry %q, want 2027-09-01", got)
	}
	audits := st.expiryAudits(t, pid)
	if len(audits) != 1 {
		t.Fatalf("%d audit entries, want 1", len(audits))
	}
	st.checkExpiryAudit(t, audits[0], "", "2027-09-01")
}
