package service_test

import (
	"context"
	"net/http"
	"testing"

	"pharmacy/internal/testdb"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"pharmacy/service"
)

func TestStoreSettingsAgainstTheDatabase(t *testing.T) {
	db := testdb.New(t, 0)
	db.MustExec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`)
	var uid int
	if err := db.Get(&uid, `SELECT id FROM users LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	svc := service.NewStoreSettingsService(repository.NewStore(db))
	ctx := context.Background()

	seeded, err := svc.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if seeded.Name != "Primocrest Pharmacy" || seeded.ReceiptFooter != "Thank you" ||
		seeded.Version != 1 {
		t.Fatalf("seed %+v", seeded)
	}

	saved, err := svc.Update(ctx, uid, types.StoreSettingsRequest{
		Name: "Ada Pharmacy", Address: "12 Allen Avenue\nIkeja", Phone: "0803 123 4567",
		ReceiptFooter: "", Version: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Version != 2 || saved.Name != "Ada Pharmacy" || saved.ReceiptFooter != "" {
		t.Fatalf("saved %+v", saved)
	}

	var updatedBy int
	if err := db.Get(&updatedBy, `SELECT updated_by_id FROM store_settings`); err != nil {
		t.Fatal(err)
	}
	if updatedBy != uid {
		t.Fatalf("updated_by_id %d", updatedBy)
	}
	var audits int
	if err := db.Get(&audits, `SELECT count(*) FROM audit_log
		WHERE entity_type = 'store_settings' AND action = 'updated'
		AND details->'name'->>'to' = 'Ada Pharmacy'`); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("audit entries %d", audits)
	}

	_, err = svc.Update(ctx, uid, types.StoreSettingsRequest{Name: "Late", Version: 1})
	requireCodeAndReason(t, err, http.StatusConflict, "changed")

	// The database refuses a second row and an over-long name even past the service.
	if _, err := db.Exec(`INSERT INTO store_settings (id, name) VALUES (2, 'x')`); err == nil {
		t.Fatal("second row accepted")
	}
	if _, err := db.Exec(`UPDATE store_settings SET name = repeat('a', 81)`); err == nil {
		t.Fatal("long name accepted")
	}
}
