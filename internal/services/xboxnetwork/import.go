package xboxnetwork

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/uptrace/bun"
)

var discoveryPlatformIDs = map[string]int{"xbox-one": 49, "xbox-series": 169, "pc-windows": 6}

type ImportSelection struct {
	Epoch     string `json:"epoch"`
	IGDB      int    `json:"igdb_id"`
	Platform  string `json:"platform"`
	Ownership string `json:"ownership_status"`
	Sync      *bool  `json:"sync_from_source"`
}

type ImportResult struct {
	Outcome    string `json:"outcome"`
	PlatformID string `json:"platform_id"`
}

func lockSelection(ctx context.Context, tx bun.Tx, user, epoch string) (activeConnection, error) {
	var c activeConnection
	var live string
	err := tx.NewRaw(`SELECT account_id,user_id,epoch FROM xbox_connections
		WHERE user_id=? AND refresh_cipher IS NOT NULL FOR SHARE`, user).Scan(ctx, &c.AccountID, &c.UserID, &live)
	if err == nil && live != epoch {
		return c, ErrSelectionChanged
	}
	return c, err
}

func (b *Backend) Import(ctx context.Context, user, title string, in ImportSelection) (ImportResult, error) {
	if discoveryPlatformIDs[in.Platform] == 0 || in.Sync == nil || in.Epoch == "" || in.IGDB <= 0 {
		return ImportResult{}, ErrInvalidSelection
	}
	var out ImportResult
	err := b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		c, err := lockSelection(ctx, tx, user, in.Epoch)
		if err != nil {
			return err
		}
		var external string
		if err = tx.NewRaw("SELECT external_game_id FROM xbox_titles WHERE account_id=? AND title_id=? FOR UPDATE", c.AccountID, title).Scan(ctx, &external); err != nil {
			return err
		}
		var row TitleView
		if err = tx.NewRaw(titleSelect+" AND t.title_id=?", user, title).Scan(ctx, &row); err != nil {
			return err
		}
		var platforms []string
		if err = json.Unmarshal(row.ImportPlatforms, &platforms); err != nil {
			return err
		}
		if row.PlatformConflict || !slices.Contains(platforms, in.Platform) || row.MatchDiagnostic != nil ||
			row.IGDB == nil || *row.IGDB != in.IGDB || (row.MatchLevel != "manual" && row.MatchLevel != "certain") {
			return ErrInvalidSelection
		}
		id, created, err := usergame.PreparePlatformLink(ctx, tx, user, in.IGDB, in.Platform, "microsoft-store", in.Ownership)
		if errors.Is(err, usergame.ErrValidation) {
			return ErrInvalidSelection
		}
		if err != nil {
			return err
		}
		var otherLink bool
		if err = tx.NewRaw("SELECT EXISTS(SELECT 1 FROM user_game_platforms p JOIN user_games g ON g.id=p.user_game_id WHERE g.user_id=? AND p.external_game_id=? AND p.storefront='microsoft-store' AND p.id<>?)", user, external, id).Scan(ctx, &otherLink); err != nil {
			return err
		}
		if otherLink {
			return ErrSelectionChanged
		}
		out.PlatformID = id
		if row.CollectionLinked && row.SyncEnabled != nil && *row.SyncEnabled == *in.Sync {
			out.Outcome = "ignored"
			return nil
		}
		err = linkPlatform(ctx, tx, c, title, external, id, in.Sync)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSelectionChanged
		}
		if err != nil {
			return err
		}
		out.Outcome = "linked"
		if created {
			out.Outcome = "imported"
		}
		return nil
	})
	return out, err
}
