package types

import (
	"context"
	"time"
)

// StoreSettings are the pharmacy's own details (T-030): the name shown on every screen and
// slip, and the address, phone and footer printed on receipts.
type StoreSettings struct {
	Name          string    `json:"name"           db:"name"`
	Address       string    `json:"address"        db:"address"`
	Phone         string    `json:"phone"          db:"phone"`
	ReceiptFooter string    `json:"receipt_footer" db:"receipt_footer"`
	Version       int       `json:"version"        db:"version"`
	UpdatedAt     time.Time `json:"updated_at"     db:"updated_at"`
}

// StoreSettingsRequest is an edit from Administration -> Store; Version is the one the page
// loaded.
type StoreSettingsRequest struct {
	Name          string `json:"name"`
	Address       string `json:"address"`
	Phone         string `json:"phone"`
	ReceiptFooter string `json:"receipt_footer"`
	Version       int    `json:"version"`
}

// DefaultStoreName and DefaultReceiptFooter stand in when the settings can't be read and none
// were read before (the footer is migration 55's default).
const (
	DefaultStoreName     = "Pharmacy"
	DefaultReceiptFooter = "Thank you"
)

type storeSettingsKey struct{}

// WithStoreSettings puts the settings in a request's context (middleware.StoreSettings), where
// pages and the error page read the store name.
func WithStoreSettings(ctx context.Context, s StoreSettings) context.Context {
	return context.WithValue(ctx, storeSettingsKey{}, s)
}

// StoreSettingsFrom returns the request's settings, or only the default name when none were put
// there (a handler run outside the middleware stack).
func StoreSettingsFrom(ctx context.Context) StoreSettings {
	if s, ok := ctx.Value(storeSettingsKey{}).(StoreSettings); ok && s.Name != "" {
		return s
	}
	return StandInStoreSettings()
}

// StandInStoreSettings are served when the settings can't be read and none were read before.
func StandInStoreSettings() StoreSettings {
	return StoreSettings{Name: DefaultStoreName, ReceiptFooter: DefaultReceiptFooter}
}
