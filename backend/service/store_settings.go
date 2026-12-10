package service

import (
	"context"
	"log"
	"pharmacy/httperror"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jmoiron/sqlx"
)

// storeSettingsTTL bounds how long a change made outside this server (straight in the database)
// takes to show. A save through this server replaces the copy at once.
const storeSettingsTTL = time.Minute

// A failed read is tried again after storeSettingsRetry, and a read is given up after
// storeSettingsReadTimeout, so a database that is down doesn't hold up every request.
const (
	storeSettingsRetry       = 10 * time.Second
	storeSettingsReadTimeout = 2 * time.Second
)

// Limits match the store_settings checks in migration 55; lines are what a receipt can carry.
const (
	storeNameMax      = 80
	storeAddressMax   = 200
	storePhoneMax     = 40
	storeFooterMax    = 200
	storeMultiLineMax = 3
)

// storeSettingsService serves the pharmacy's own details (T-030). Every request reads them (the
// middleware is first in the stack), so they are kept in memory; the copy lives in this process
// (one server, docs/deployment.md).
type storeSettingsService struct {
	repo repository.PharmacyRepository
	now  func() time.Time

	mu       sync.Mutex
	cached   *types.StoreSettings // the last row read or saved; nil until one is
	nextRead time.Time            // when Get reads the row again
	reading  bool                 // a Get is reading it; others serve the copy meanwhile
}

func NewStoreSettingsService(repo repository.PharmacyRepository) StoreSettingsService {
	return &storeSettingsService{repo: repo, now: time.Now}
}

// Get never fails and never makes a request wait long: a page must still load when the database
// blips. It serves the copy in memory, reads the row again once the copy is a minute old (one
// read at a time, cut off after storeSettingsReadTimeout), and after a failed read keeps serving
// the copy, or the stand-in when it never read one, for storeSettingsRetry before trying again.
func (s *storeSettingsService) Get(ctx context.Context) types.StoreSettings {
	s.mu.Lock()
	if s.now().Before(s.nextRead) || (s.reading && s.cached != nil) {
		current := s.current()
		s.mu.Unlock()
		return current
	}
	s.reading = true
	s.mu.Unlock()

	readCtx, cancel := context.WithTimeout(ctx, storeSettingsReadTimeout)
	settings, err := s.repo.FetchStoreSettings(readCtx)
	cancel()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.reading = false
	if err != nil {
		log.Printf("store settings: read failed: %v", err)
		s.nextRead = s.now().Add(storeSettingsRetry)
		return s.current()
	}
	s.rememberLocked(settings)
	return s.current()
}

// current is the copy, or the stand-in before any read succeeded. Call with mu held.
func (s *storeSettingsService) current() types.StoreSettings {
	if s.cached != nil {
		return *s.cached
	}
	return types.StoreSettings{
		Name: types.DefaultStoreName, ReceiptFooter: types.DefaultReceiptFooter,
	}
}

// Load is the Administration form's read: unlike Get it reports a failure, so the form never
// edits a stand-in.
func (s *storeSettingsService) Load(ctx context.Context) (types.StoreSettings, error) {
	settings, err := s.repo.FetchStoreSettings(ctx)
	if err != nil {
		return types.StoreSettings{}, httperror.ServerError(
			"failed to load the store settings",
			err,
		)
	}
	s.remember(settings)
	return settings, nil
}

func (s *storeSettingsService) remember(settings types.StoreSettings) {
	s.mu.Lock()
	s.rememberLocked(settings)
	s.mu.Unlock()
}

// rememberLocked keeps the newer of the copy and settings: a read that started before a save
// can finish after it, and must not bring the old details back. Call with mu held.
func (s *storeSettingsService) rememberLocked(settings types.StoreSettings) {
	if s.cached == nil || settings.Version >= s.cached.Version {
		s.cached = &settings
	}
	s.nextRead = s.now().Add(storeSettingsTTL)
}

// Update saves an edit from Administration -> Store. It is refused with 409 "changed" when
// someone saved since the page loaded, and writes nothing when nothing changed.
func (s *storeSettingsService) Update(
	ctx context.Context, userID int, req types.StoreSettingsRequest,
) (types.StoreSettings, error) {
	next, err := cleanStoreSettings(req)
	if err != nil {
		return types.StoreSettings{}, err
	}

	var saved types.StoreSettings
	err = runInTx(ctx, s.repo, "failed to save the store settings", func(tx *sqlx.Tx) error {
		current, err := s.repo.FetchStoreSettingsForUpdateTx(ctx, tx)
		if err != nil {
			return httperror.ServerError("failed to load the store settings", err)
		}
		if current.Version != req.Version {
			e := httperror.Conflict(
				"Someone else saved the store details since you opened them. "+
					"Check the details shown now and save again.", nil)
			e.Reason = "changed"
			return e
		}
		changes := storeSettingsChanges(current, next)
		if len(changes) == 0 {
			saved = current
			return nil
		}
		saved, err = s.repo.UpdateStoreSettingsTx(ctx, tx, next, userID)
		if err != nil {
			return httperror.ServerError("failed to save the store settings", err)
		}
		return appendAudit(ctx, s.repo, tx, userID, "store_settings", 1, "updated", "", changes)
	})
	if err != nil {
		return types.StoreSettings{}, err
	}
	s.remember(saved)
	return saved, nil
}

func cleanStoreSettings(req types.StoreSettingsRequest) (types.StoreSettings, error) {
	// Each line as it prints: tabs read as spaces, any line ending counts, and blank lines (which
	// the slips leave out) are dropped, so the limits count only what prints.
	clean := func(v string) string {
		v = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ").Replace(v)
		var lines []string
		for _, line := range strings.Split(v, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "\n")
	}
	s := types.StoreSettings{
		Name:          clean(req.Name),
		Address:       clean(req.Address),
		Phone:         clean(req.Phone),
		ReceiptFooter: clean(req.ReceiptFooter),
	}
	checks := []struct {
		label, value string
		max, lines   int
	}{
		{"The store name", s.Name, storeNameMax, 1},
		{"The address", s.Address, storeAddressMax, storeMultiLineMax},
		{"The phone", s.Phone, storePhoneMax, 1},
		{"The receipt footer", s.ReceiptFooter, storeFooterMax, storeMultiLineMax},
	}
	if s.Name == "" {
		return s, httperror.BadRequest("Enter the store name.", nil)
	}
	for _, c := range checks {
		if n := utf8.RuneCountInString(c.value); n > c.max {
			return s, httperror.BadRequest(
				c.label+" is too long: keep it to "+strconv.Itoa(c.max)+" characters.", nil)
		}
		if lines := strings.Count(c.value, "\n") + 1; lines > c.lines {
			if c.lines == 1 {
				return s, httperror.BadRequest(c.label+" must be on one line.", nil)
			}
			return s, httperror.BadRequest(
				c.label+" can have at most "+strconv.Itoa(c.lines)+" lines.", nil)
		}
		for _, r := range c.value {
			if r != '\n' && unicode.IsControl(r) {
				return s, httperror.BadRequest(
					c.label+" has a character that can't be printed.",
					nil,
				)
			}
		}
	}
	return s, nil
}

// storeSettingsChanges lists each changed field as {from, to}: shop details, not personal data,
// so the values are kept.
func storeSettingsChanges(from, to types.StoreSettings) map[string]map[string]string {
	changes := map[string]map[string]string{}
	add := func(field, a, b string) {
		if a != b {
			changes[field] = map[string]string{"from": a, "to": b}
		}
	}
	add("name", from.Name, to.Name)
	add("address", from.Address, to.Address)
	add("phone", from.Phone, to.Phone)
	add("receipt_footer", from.ReceiptFooter, to.ReceiptFooter)
	return changes
}
