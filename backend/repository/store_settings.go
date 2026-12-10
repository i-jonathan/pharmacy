package repository

import (
	"context"
	"pharmacy/internal/types"

	"github.com/jmoiron/sqlx"
)

const storeSettingsColumns = `name, address, phone, receipt_footer, version, updated_at`

func (r *repo) FetchStoreSettings(ctx context.Context) (types.StoreSettings, error) {
	var s types.StoreSettings
	err := r.Data.GetContext(ctx, &s,
		`SELECT `+storeSettingsColumns+` FROM store_settings WHERE id = 1`)
	return s, err
}

func (r *repo) FetchStoreSettingsForUpdateTx(
	ctx context.Context, tx *sqlx.Tx,
) (types.StoreSettings, error) {
	var s types.StoreSettings
	err := tx.GetContext(ctx, &s,
		`SELECT `+storeSettingsColumns+` FROM store_settings WHERE id = 1 FOR UPDATE`)
	return s, err
}

func (r *repo) UpdateStoreSettingsTx(
	ctx context.Context, tx *sqlx.Tx, s types.StoreSettings, userID int,
) (types.StoreSettings, error) {
	var saved types.StoreSettings
	err := tx.GetContext(ctx, &saved, `
		UPDATE store_settings
		SET name = $1, address = $2, phone = $3, receipt_footer = $4,
			version = version + 1, updated_at = NOW(), updated_by_id = $5
		WHERE id = 1
		RETURNING `+storeSettingsColumns,
		s.Name, s.Address, s.Phone, s.ReceiptFooter, userID)
	return saved, err
}
