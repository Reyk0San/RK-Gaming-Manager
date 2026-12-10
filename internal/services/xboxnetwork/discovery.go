package xboxnetwork

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uptrace/bun"
)

var (
	ErrInvalidSelection = errors.New("incompatible Xbox selection")
	ErrSelectionChanged = errors.New("Xbox connection or selection changed")
)

type DiscoveryQuery struct {
	Search, Platform, Category, Match, Linked, Conflict, Sort string
	Offset, Limit                                             int
}

type DiscoveryCounts struct {
	Total     int `json:"total"`
	Confirmed int `json:"confirmed"`
	Probable  int `json:"probable"`
	Ambiguous int `json:"ambiguous"`
	Unmatched int `json:"unmatched"`
	Linked    int `json:"linked"`
}

type DiscoveryView struct {
	Connection ConnectionState `json:"connection"`
	Epoch      string          `json:"epoch,omitempty"`
	Coverage   string          `json:"coverage"`
	Counts     DiscoveryCounts `json:"counts"`
	Filtered   int             `json:"filtered"`
	Titles     []TitleView     `json:"titles"`
}

func (b *Backend) Discovery(ctx context.Context, user string, q DiscoveryQuery) (DiscoveryView, error) {
	out := DiscoveryView{Connection: ConnectionState{Configured: b.Enabled()}, Titles: []TitleView{}, Coverage: "unknown"}
	err := b.db.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context, tx bun.Tx) error {
		err := tx.NewRaw(`SELECT c.epoch,c.refresh_cipher IS NOT NULL,c.refresh_cipher IS NULL,
			coalesce((SELECT CASE WHEN r.status='complete' AND
				coalesce(r.summary->>'minutes_missing','0')='0' AND coalesce(r.summary->>'minutes_errors','0')='0'
				AND coalesce(r.summary->>'minutes_invalid','0')='0' AND coalesce(r.summary->>'achievements_partial','0')='0'
				AND r.summary->>'discovery_coverage'='complete'
				THEN 'complete' WHEN r.status='running' THEN 'running' ELSE 'partial' END
			FROM xbox_sync_runs r WHERE r.epoch=c.epoch AND r.status<>'cancelled' ORDER BY r.started_at DESC LIMIT 1),'unknown')
			FROM xbox_connections c WHERE c.user_id=?`, user).Scan(ctx, &out.Epoch, &out.Connection.Connected, &out.Connection.ReauthRequired, &out.Coverage)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !out.Connection.Connected {
			out.Epoch = ""
			return nil
		}

		filter := `WHERE (?='' OR strpos(lower(name), lower(?))>0)
			AND (?='' OR platforms::jsonb @> jsonb_build_array(?::text))
			AND (?='' OR category=?)
			AND (?='' OR (?='confirmed' AND igdb IS NOT NULL AND match_diagnostic IS NULL)
				OR (?='none' AND (match_level='none' OR match_diagnostic IS NOT NULL))
				OR (match_level=? AND match_diagnostic IS NULL))
			AND (?='' OR collection_linked=(?='yes'))
			AND (?='' OR platform_conflict=(?='yes'))`
		args := []any{q.Search, q.Search, q.Platform, q.Platform, q.Category, q.Category, q.Match, q.Match, q.Match, q.Match, q.Linked, q.Linked, q.Conflict, q.Conflict}
		base := "WITH titles AS (" + titleSelect + ") "
		err = tx.NewRaw(base+`SELECT count(*) total,count(*) FILTER(WHERE igdb IS NOT NULL AND match_diagnostic IS NULL) confirmed,
			count(*) FILTER(WHERE match_level='probable') probable,count(*) FILTER(WHERE match_level='ambiguous') ambiguous,
			count(*) FILTER(WHERE match_level='none' OR match_diagnostic IS NOT NULL) unmatched,
			count(*) FILTER(WHERE collection_linked) linked,(SELECT count(*) FROM titles `+filter+`) filtered FROM titles`,
			append([]any{user}, args...)...).Scan(ctx, &out.Counts.Total, &out.Counts.Confirmed, &out.Counts.Probable, &out.Counts.Ambiguous, &out.Counts.Unmatched, &out.Counts.Linked, &out.Filtered)
		if err != nil {
			return err
		}
		order := "lower(name),id"
		switch q.Sort {
		case "playtime":
			order = "seconds DESC NULLS LAST," + order
		case "achievements":
			order = "percent DESC NULLS LAST," + order
		}
		return tx.NewRaw(base+"SELECT * FROM titles "+filter+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(append([]any{user}, args...), q.Limit, q.Offset)...).Scan(ctx, &out.Titles)
	})
	for i := range out.Titles {
		out.Titles[i].setImportPlatforms()
		out.Titles[i].StoreURL = out.Titles[i].VerifiedStoreURL
	}
	return out, err
}
