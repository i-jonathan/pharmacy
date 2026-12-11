# T-137 Held items: unique references and type checks

Card: T-137 · Branch: fix/T-137-unique-hold-references

## Goal
Two holds never share a reference, and a held sale and a held receiving list can't replace or
remove each other.

## What I found
- New references were `SALE-YYYYMMDD-NNNN` and `RECEIVING_ITEMS-YYYYMMDD-NNNN` with
  `rand.Intn(10000)` — `code` (`service/sales.go`, `service/inventory.go`). At 30 holds a day the
  chance of two sharing one is about 4%.
- Saving a hold was an upsert on `reference` alone, so a repeated reference silently replaced the
  other hold's contents, whatever its type — `code` (`repository/query.go`).
- Deleting, from the Held pages and when a sale or receiving finished, matched `reference` alone —
  `code`.
- Held items are a shared queue on purpose; any cashier may resume another's — `code`
  (`docs/features/customers/guide.md`).

## Decisions
- Who may delete: anyone, as today (owner, 2026-12-11: "Anybody can delete."). So no owner column,
  permission or audit entry; the card shrinks to the reference and type fixes.
- Approved: "Yes, fix holds" (2026-12-11).

## Design
- `service/held.go` `saveHold`: with a reference, update only the hold of that type and reference.
  Otherwise, or if there is none, insert a new hold under a server-made reference
  (`TYPE-YYYYMMDD-` + 8 Crockford base32 symbols from `crypto/rand`, 40 bits), with
  `ON CONFLICT DO NOTHING` and a few retries.
- Repository: `InsertHeldTransaction`, `UpdateHeldTransaction` (type and reference) and
  `DeleteHeldTransaction[Tx]` (type and reference) replace the upsert and the reference-only
  deletes.
- No migration (`reference` is already unique), no API or page change.

## Testing
Integration tests against Postgres: 51 holds get distinct, well-formed references; holding again
updates the same hold; a receiving hold under a sale's reference makes a new hold and deletes
across types touch nothing; a reference nobody holds becomes a new hold. Checked that three of
the four fail on the old code.

## Changes while building
- Review: finishing a sale now stops with "Failed to delete the held sale" when that delete fails,
  instead of logging it and failing the commit with an unrelated message (receiving already did).
- Left as they were (pre-existing, noted in the PR): two people who resume the same hold and hold
  it again save over each other; a hold retried after a lost response is saved twice, as the
  hold endpoints don't return the reference.

## Deploy notes
None: no migration or setting. Existing holds keep their references.

## Commits
Same style as T-031.

## Follow-up cards
None.

## Sources
- OWASP Authorization Cheat Sheet (object-level checks): https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html
- Crockford's Base32: https://www.crockford.com/base32.html
