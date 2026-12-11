package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/model"
	"pharmacy/repository"
)

// holdReferenceAlphabet is Crockford's base32: 32 symbols, so a random byte maps evenly, and no
// I, L, O or U to misread on a screen.
const holdReferenceAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// holdReferenceTries bounds the retries when a new reference is already taken, which with 40
// random bits a day should never happen.
const holdReferenceTries = 5

// newHoldReference is TYPE-YYYYMMDD-XXXXXXXX with 8 random symbols (40 bits), so two holds on the
// same day don't get the same reference (T-137; it was 4 random digits).
func newHoldReference(holdType constant.HoldTransactionType, now time.Time) string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf) // crypto/rand.Read never returns an error
	for i, b := range buf {
		buf[i] = holdReferenceAlphabet[int(b)%len(holdReferenceAlphabet)]
	}
	return fmt.Sprintf("%s-%s-%s", holdType, now.Format("20060102"), buf)
}

// saveHold saves a held sale or receiving list. Holding again with the reference of a hold of the
// same type replaces that hold's contents. Anything else (no reference, one that was finished or
// deleted meanwhile, or another type's) becomes a new hold under a reference the server makes, so
// a new hold never replaces another, and a sale and a receiving list never replace each other.
// Two people who resume the same hold and hold it again still save over each other, as before.
func saveHold(
	ctx context.Context, repo repository.PharmacyRepository,
	holdType constant.HoldTransactionType, reference string, payload json.RawMessage,
	failure string,
) error {
	hold := model.HeldTransaction{Type: string(holdType), Reference: reference, Payload: payload}
	if reference != "" {
		updated, err := repo.UpdateHeldTransaction(ctx, hold)
		if err != nil {
			log.Println(err)
			return httperror.ServerError(failure, err)
		}
		if updated {
			return nil
		}
	}
	for range holdReferenceTries {
		hold.Reference = newHoldReference(holdType, time.Now())
		inserted, err := repo.InsertHeldTransaction(ctx, hold)
		if err != nil {
			log.Println(err)
			return httperror.ServerError(failure, err)
		}
		if inserted {
			return nil
		}
	}
	err := fmt.Errorf("no free hold reference after %d tries", holdReferenceTries)
	log.Println(err)
	return httperror.ServerError(failure, err)
}
