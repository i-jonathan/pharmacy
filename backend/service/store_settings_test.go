package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"pharmacy/httperror"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

// fakeStoreRepo holds the one settings row in memory.
type fakeStoreRepo struct {
	repository.PharmacyRepository

	row     types.StoreSettings
	reads   int
	readErr error
	// duringRead runs inside FetchStoreSettings, before it returns the row it read.
	duringRead func()
	saved      []types.StoreSettings
	audit      []types.AuditEntry
}

func (r *fakeStoreRepo) BeginTx(context.Context) (*sqlx.Tx, error) { return nil, nil }
func (r *fakeStoreRepo) RollbackTx(*sqlx.Tx)                       {}
func (r *fakeStoreRepo) CommitTx(*sqlx.Tx) error                   { return nil }

func (r *fakeStoreRepo) InsertAuditLogTx(_ context.Context, _ *sqlx.Tx, e types.AuditEntry) error {
	r.audit = append(r.audit, e)
	return nil
}

func (r *fakeStoreRepo) FetchStoreSettings(ctx context.Context) (types.StoreSettings, error) {
	r.reads++
	if err := ctx.Err(); err != nil {
		return types.StoreSettings{}, err
	}
	if r.readErr != nil {
		return types.StoreSettings{}, r.readErr
	}
	row := r.row
	if r.duringRead != nil {
		r.duringRead()
	}
	return row, nil
}

func (r *fakeStoreRepo) FetchStoreSettingsForUpdateTx(
	context.Context, *sqlx.Tx,
) (types.StoreSettings, error) {
	return r.row, nil
}

func (r *fakeStoreRepo) UpdateStoreSettingsTx(
	_ context.Context, _ *sqlx.Tx, s types.StoreSettings, _ int,
) (types.StoreSettings, error) {
	s.Version = r.row.Version + 1
	r.row = s
	r.saved = append(r.saved, s)
	return s, nil
}

func newFakeStore() *fakeStoreRepo {
	return &fakeStoreRepo{row: types.StoreSettings{
		Name: "Primocrest Pharmacy", ReceiptFooter: "Thank you", Version: 1,
	}}
}

func validStoreRequest() types.StoreSettingsRequest {
	return types.StoreSettingsRequest{
		Name: "Ada Pharmacy", Address: "12 Allen Avenue\nIkeja, Lagos", Phone: "0803 123 4567",
		ReceiptFooter: "Thank you", Version: 1,
	}
}

func requireCode(t *testing.T, err error, status int, code string) {
	t.Helper()
	var httperr *httperror.HTTPError
	if !errors.As(err, &httperr) || httperr.Code != status || httperr.Reason != code {
		t.Fatalf("expected %d %q, got %v", status, code, err)
	}
}

func TestStoreSettingsUpdateSavesTrimmedAndAudits(t *testing.T) {
	repo := newFakeStore()
	svc := NewStoreSettingsService(repo)
	req := validStoreRequest()
	req.Name = "  Ada Pharmacy  "
	req.Address = "12 Allen Avenue\r\nIkeja, Lagos\n"

	saved, err := svc.Update(context.Background(), 7, req)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Name != "Ada Pharmacy" || saved.Address != "12 Allen Avenue\nIkeja, Lagos" {
		t.Fatalf("not trimmed: %+v", saved)
	}
	if saved.Version != 2 {
		t.Fatalf("version %d", saved.Version)
	}
	if len(repo.audit) != 1 {
		t.Fatalf("audit entries: %d", len(repo.audit))
	}
	e := repo.audit[0]
	if e.ActorID != 7 || e.EntityType != "store_settings" || e.Action != "updated" {
		t.Fatalf("audit %+v", e)
	}
	var details map[string]map[string]string
	if err := json.Unmarshal(e.Details, &details); err != nil {
		t.Fatal(err)
	}
	if details["name"]["from"] != "Primocrest Pharmacy" || details["name"]["to"] != "Ada Pharmacy" {
		t.Fatalf("details %s", e.Details)
	}
	if _, ok := details["receipt_footer"]; ok {
		t.Fatalf("unchanged field audited: %s", e.Details)
	}
}

func TestStoreSettingsUpdateRefusesBadInput(t *testing.T) {
	long := strings.Repeat("a", 81)
	cases := map[string]func(*types.StoreSettingsRequest){
		"empty name":        func(r *types.StoreSettingsRequest) { r.Name = "   " },
		"long name":         func(r *types.StoreSettingsRequest) { r.Name = long },
		"name line break":   func(r *types.StoreSettingsRequest) { r.Name = "Ada\nPharmacy" },
		"long address":      func(r *types.StoreSettingsRequest) { r.Address = strings.Repeat("a", 201) },
		"four line address": func(r *types.StoreSettingsRequest) { r.Address = "a\nb\n\nc\nd" },
		"long phone":        func(r *types.StoreSettingsRequest) { r.Phone = strings.Repeat("1", 41) },
		"phone line break":  func(r *types.StoreSettingsRequest) { r.Phone = "0803\n0804" },
		"long footer":       func(r *types.StoreSettingsRequest) { r.ReceiptFooter = strings.Repeat("a", 201) },
		"control char":      func(r *types.StoreSettingsRequest) { r.ReceiptFooter = "Thanks\x07" },
		"invisible name":    func(r *types.StoreSettingsRequest) { r.Name = "\u200b\u200b" },
		"reversed address":  func(r *types.StoreSettingsRequest) { r.Address = "\u202eLagos" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			repo := newFakeStore()
			req := validStoreRequest()
			change(&req)
			_, err := NewStoreSettingsService(repo).Update(context.Background(), 7, req)
			requireCode(t, err, http.StatusBadRequest, "")
			if len(repo.saved) != 0 {
				t.Fatal("saved bad input")
			}
		})
	}
}

func TestStoreSettingsBlankLinesAndTabsAreTidiedNotRefused(t *testing.T) {
	repo := newFakeStore()
	req := validStoreRequest()
	req.Address = "Line 1\n\n  Line 2\r\rLine 3\n"
	req.Phone = "0803\t123 4567"
	saved, err := NewStoreSettingsService(repo).Update(context.Background(), 7, req)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Address != "Line 1\nLine 2\nLine 3" || saved.Phone != "0803 123 4567" {
		t.Fatalf("saved %q / %q", saved.Address, saved.Phone)
	}
}

func TestStoreSettingsLengthCountsCharactersNotBytes(t *testing.T) {
	repo := newFakeStore()
	req := validStoreRequest()
	req.Name = strings.Repeat("é", 80)
	if _, err := NewStoreSettingsService(repo).Update(context.Background(), 7, req); err != nil {
		t.Fatal(err)
	}
}

func TestStoreSettingsUpdateRefusesStaleVersion(t *testing.T) {
	repo := newFakeStore()
	repo.row.Version = 3
	_, err := NewStoreSettingsService(repo).Update(context.Background(), 7, validStoreRequest())
	requireCode(t, err, http.StatusConflict, "changed")
	if len(repo.saved) != 0 || len(repo.audit) != 0 {
		t.Fatal("stale edit written")
	}
}

func TestStoreSettingsNoChangeWritesNothing(t *testing.T) {
	repo := newFakeStore()
	req := types.StoreSettingsRequest{
		Name: "Primocrest Pharmacy", ReceiptFooter: "Thank you ", Version: 1,
	}
	saved, err := NewStoreSettingsService(repo).Update(context.Background(), 7, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.saved) != 0 || len(repo.audit) != 0 || saved.Version != 1 {
		t.Fatalf("no-change edit wrote: %+v", saved)
	}
}

func TestStoreSettingsGetIsCachedAndRefreshedBySave(t *testing.T) {
	repo := newFakeStore()
	svc := NewStoreSettingsService(repo)
	ctx := context.Background()
	if got := svc.Get(ctx).Name; got != "Primocrest Pharmacy" {
		t.Fatalf("got %q", got)
	}
	svc.Get(ctx)
	if repo.reads != 1 {
		t.Fatalf("reads %d, want 1", repo.reads)
	}
	if _, err := svc.Update(ctx, 7, validStoreRequest()); err != nil {
		t.Fatal(err)
	}
	if got := svc.Get(ctx).Name; got != "Ada Pharmacy" {
		t.Fatalf("after save got %q", got)
	}
	if repo.reads != 1 {
		t.Fatalf("save should refresh the copy without a read, reads %d", repo.reads)
	}
}

func TestStoreSettingsGetReadsAgainAfterTTL(t *testing.T) {
	repo := newFakeStore()
	svc := NewStoreSettingsService(repo).(*storeSettingsService)
	now := time.Now()
	svc.now = func() time.Time { return now }
	svc.Get(context.Background())
	now = now.Add(storeSettingsTTL + time.Second)
	svc.Get(context.Background())
	if repo.reads != 2 {
		t.Fatalf("reads %d, want 2", repo.reads)
	}
}

func TestStoreSettingsGetKeepsLastCopyOrDefaultOnReadError(t *testing.T) {
	repo := newFakeStore()
	repo.readErr = errors.New("db down")
	svc := NewStoreSettingsService(repo).(*storeSettingsService)
	now := time.Now()
	svc.now = func() time.Time { return now }

	got := svc.Get(context.Background())
	if got.Name != types.DefaultStoreName || got.ReceiptFooter != types.DefaultReceiptFooter {
		t.Fatalf("no copy yet: got %+v", got)
	}
	// A failed read isn't tried again on every request.
	svc.Get(context.Background())
	if repo.reads != 1 {
		t.Fatalf("reads %d right after a failure, want 1", repo.reads)
	}

	repo.readErr = nil
	now = now.Add(storeSettingsRetry + time.Second)
	if got := svc.Get(context.Background()).Name; got != "Primocrest Pharmacy" {
		t.Fatalf("after the retry wait got %q", got)
	}
	repo.readErr = errors.New("db down")
	now = now.Add(storeSettingsTTL + time.Second)
	if got := svc.Get(context.Background()).Name; got != "Primocrest Pharmacy" {
		t.Fatalf("last copy: got %q", got)
	}
}

// A read that started before a save and finished after it doesn't bring the old details back.
func TestStoreSettingsOlderReadDoesNotReplaceASave(t *testing.T) {
	repo := newFakeStore()
	svc := NewStoreSettingsService(repo).(*storeSettingsService)
	repo.duringRead = func() {
		repo.duringRead = nil
		if _, err := svc.Update(context.Background(), 7, validStoreRequest()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := svc.Get(context.Background()).Name; got != "Ada Pharmacy" {
		t.Fatalf("got %q", got)
	}
}

// A database put back to an older row (a restore) shows at the next read, whatever its version.
func TestStoreSettingsReadOfALowerVersionIsKept(t *testing.T) {
	repo := newFakeStore()
	repo.row.Version = 7
	svc := NewStoreSettingsService(repo).(*storeSettingsService)
	now := time.Now()
	svc.now = func() time.Time { return now }
	svc.Get(context.Background())
	repo.row = types.StoreSettings{Name: "Restored Pharmacy", Version: 3}
	now = now.Add(storeSettingsTTL + time.Second)
	if got := svc.Get(context.Background()).Name; got != "Restored Pharmacy" {
		t.Fatalf("got %q", got)
	}
}

// A request the browser gave up on still reads the row for everyone else.
func TestStoreSettingsCancelledRequestStillReads(t *testing.T) {
	repo := newFakeStore()
	svc := NewStoreSettingsService(repo)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := svc.Get(ctx).Name; got != "Primocrest Pharmacy" {
		t.Fatalf("got %q", got)
	}
}

func TestStoreSettingsUpdateNeedsAVersion(t *testing.T) {
	repo := newFakeStore()
	req := validStoreRequest()
	req.Version = 0
	_, err := NewStoreSettingsService(repo).Update(context.Background(), 7, req)
	requireCode(t, err, http.StatusBadRequest, "")
}

// While one request reads the row, the others are served the copy instead of waiting.
func TestStoreSettingsServesTheCopyWhileReading(t *testing.T) {
	repo := newFakeStore()
	svc := NewStoreSettingsService(repo).(*storeSettingsService)
	now := time.Now()
	svc.now = func() time.Time { return now }
	svc.Get(context.Background())
	now = now.Add(storeSettingsTTL + time.Second)
	svc.reading = true
	if got := svc.Get(context.Background()).Name; got != "Primocrest Pharmacy" {
		t.Fatalf("got %q", got)
	}
	if repo.reads != 1 {
		t.Fatalf("reads %d, want 1", repo.reads)
	}
}

func TestStoreSettingsEmojiNameIsAccepted(t *testing.T) {
	repo := newFakeStore()
	req := validStoreRequest()
	req.Name = "\U0001F468\u200d\u2695\ufe0f Care Pharmacy"
	if _, err := NewStoreSettingsService(repo).Update(context.Background(), 7, req); err != nil {
		t.Fatal(err)
	}
}

// At start-up, with no copy yet, requests wait for the read under way instead of each reading.
func TestStoreSettingsFirstReadIsShared(t *testing.T) {
	repo := newFakeStore()
	svc := NewStoreSettingsService(repo).(*storeSettingsService)
	release := make(chan struct{})
	started := make(chan struct{})
	repo.duringRead = func() {
		close(started)
		<-release
	}
	first := make(chan string)
	go func() { first <- svc.Get(context.Background()).Name }()
	<-started
	second := make(chan string)
	go func() { second <- svc.Get(context.Background()).Name }()
	close(release)
	if a, b := <-first, <-second; a != "Primocrest Pharmacy" || b != "Primocrest Pharmacy" {
		t.Fatalf("got %q and %q", a, b)
	}
	if repo.reads != 1 {
		t.Fatalf("reads %d, want 1", repo.reads)
	}
}
