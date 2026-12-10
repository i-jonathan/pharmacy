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
	readDone chan struct{}        // closed when that read ends; waited on while there's no copy
	// saves counts the saves made through this server. A read keeps what it read only when no
	// save happened while it was reading, so a read that started first can't undo a save.
	saves uint64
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
	if s.reading {
		// No copy yet (start-up): wait for the read under way rather than start another.
		done := s.readDone
		s.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.current()
	}
	s.reading = true
	s.readDone = make(chan struct{})
	saves := s.saves
	s.mu.Unlock()

	// Not the request's own cancellation: a browser that gives up on one request must not make
	// the read count as failed for everyone else.
	readCtx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx), storeSettingsReadTimeout)
	settings, err := s.repo.FetchStoreSettings(readCtx)
	cancel()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.reading = false
	close(s.readDone)
	if err != nil {
		log.Printf("store settings: read failed: %v", err)
		s.nextRead = s.now().Add(storeSettingsRetry)
		return s.current()
	}
	s.keepReadLocked(settings, saves)
	return s.current()
}

// current is the copy, or the stand-in before any read succeeded. Call with mu held.
func (s *storeSettingsService) current() types.StoreSettings {
	if s.cached != nil {
		return *s.cached
	}
	return types.StandInStoreSettings()
}

// Load is the Administration form's read: unlike Get it reports a failure, so the form never
// edits a stand-in.
func (s *storeSettingsService) Load(ctx context.Context) (types.StoreSettings, error) {
	s.mu.Lock()
	saves := s.saves
	s.mu.Unlock()
	settings, err := s.repo.FetchStoreSettings(ctx)
	if err != nil {
		return types.StoreSettings{}, httperror.ServerError(
			"failed to load the store settings",
			err,
		)
	}
	s.mu.Lock()
	s.keepReadLocked(settings, saves)
	s.mu.Unlock()
	return settings, nil
}

// keepReadLocked keeps a row read when no save was made through this server since the read
// began (saves is the count then); otherwise the save's copy is newer. Whatever the row's
// version, a row read is the truth: a database restored to an older row shows within a minute.
// Call with mu held.
func (s *storeSettingsService) keepReadLocked(settings types.StoreSettings, saves uint64) {
	if s.saves == saves {
		s.cached = &settings
	}
	s.nextRead = s.now().Add(storeSettingsTTL)
}

// rememberSave keeps the row a save returned.
func (s *storeSettingsService) rememberSave(settings types.StoreSettings) {
	s.mu.Lock()
	s.saves++
	s.cached = &settings
	s.nextRead = s.now().Add(storeSettingsTTL)
	s.mu.Unlock()
}

// Update saves an edit from Administration -> Store. It is refused with 409 "changed" when
// someone saved since the page loaded, and writes nothing when nothing changed.
func (s *storeSettingsService) Update(
	ctx context.Context, userID int, req types.StoreSettingsRequest,
) (types.StoreSettings, error) {
	if req.Version <= 0 {
		return types.StoreSettings{}, httperror.BadRequest(
			"Send the version of the store details you loaded.", nil)
	}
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
	s.rememberSave(saved)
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
	if !hasVisibleCharacter(s.Name) {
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
			if r != '\n' && (unicode.IsControl(r) || isDirectionControl(r)) {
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

// hasVisibleCharacter is false for text that would print blank, such as only zero-width spaces.
func hasVisibleCharacter(v string) bool {
	for _, r := range v {
		if unicode.IsGraphic(r) && !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// isDirectionControl is a character that turns the text after it around (embeddings, overrides
// and isolates), which would print a name or address reversed. Plain right-to-left text, and
// the joiners inside emoji, are fine.
func isDirectionControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}
