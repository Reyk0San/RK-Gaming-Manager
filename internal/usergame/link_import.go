package usergame

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/drzero42/nexorious/internal/enum"
	"github.com/uptrace/bun"
)

// PreparePlatformLink finds or creates a collection platform inside the
// caller's transaction. Existing collection metadata and ownership are kept.
func PreparePlatformLink(ctx context.Context, tx bun.Tx, user string, game int, platform, storefront, ownership string) (id string, created bool, err error) {
	input := PlatformInput{Platform: &platform, Storefront: &storefront}
	if err = validatePlatformRefs(ctx, tx, []PlatformInput{input}); err != nil {
		return "", false, err
	}
	if game < math.MinInt32 || game > math.MaxInt32 {
		return "", false, ErrValidation
	}
	ug, _, err := upsertUserGame(ctx, tx, AcquireParams{UserID: user, GameID: int32(game), Mode: ModeImport})
	if err != nil {
		return "", false, err
	}
	err = tx.NewRaw(`SELECT id FROM user_game_platforms WHERE user_game_id=? AND platform=? AND storefront=? FOR UPDATE`, ug, platform, storefront).Scan(ctx, &id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, false, err
	}
	if !enum.OwnershipStatus(ownership).Valid() {
		return "", false, ErrValidation
	}
	input.OwnershipStatus = &ownership
	id, err = insertPlatformStrict(ctx, tx, ug, input)
	if err != nil {
		return "", false, err
	}
	return id, true, clearWishlistOnAcquire(ctx, tx, ug)
}
