package xboxnetwork

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

type activeConnection struct {
	UserID, AccountID, Epoch, Xuid string
	Generation                     int64
}
type workItem struct {
	RunID, Kind, TitleID, CursorValue string
	Retries                           int
	Expected                          *int
	CursorHistory, Seen               json.RawMessage
}

func (b *Backend) Queue(ctx context.Context, user string) error {
	if !b.Enabled() {
		return errors.New("xbox unavailable")
	}
	var found string
	return b.db.NewRaw(`UPDATE xbox_connections SET next_sync=CASE WHEN EXISTS (SELECT 1 FROM xbox_sync_runs r WHERE r.epoch=xbox_connections.epoch AND r.status='running') THEN next_sync ELSE greatest(now(),retry_after) END WHERE user_id=? AND refresh_cipher IS NOT NULL RETURNING epoch`, user).Scan(ctx, &found)
}
func (b *Backend) SyncBatch(ctx context.Context) error {
	if !b.Enabled() {
		return nil
	}
	var conn activeConnection
	var runID string
	var profileFresh bool
	// Claim a bounded batch. next_sync doubles as the recovery lease after a crash.
	err := b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		err := tx.NewRaw(`SELECT c.user_id,c.account_id,c.epoch,c.generation,a.xuid FROM xbox_connections c JOIN xbox_accounts a ON a.id=c.account_id
 WHERE c.refresh_cipher IS NOT NULL AND c.next_sync<=now() ORDER BY c.next_sync LIMIT 1 FOR UPDATE OF c SKIP LOCKED`).Scan(ctx, &conn)
		if err != nil {
			return err
		}
		err = tx.NewRaw(`INSERT INTO xbox_sync_runs(id,account_id,epoch) VALUES(?,?,?) ON CONFLICT(epoch) WHERE status='running' DO UPDATE SET epoch=excluded.epoch RETURNING id`, uuid.NewString(), conn.AccountID, conn.Epoch).Scan(ctx, &runID)
		if err != nil {
			return err
		}
		if err = tx.NewRaw("SELECT succeeded>0 AND started_at>now()-interval '10 minutes' FROM xbox_sync_runs WHERE id=?", runID).Scan(ctx, &profileFresh); err != nil {
			return err
		}
		for _, kind := range []string{"history", "titles"} {
			if err = enqueue(ctx, tx, runID, kind, ""); err != nil {
				return err
			}
		}
		_, err = tx.NewRaw(`UPDATE xbox_connections SET next_sync=now()+interval '5 minutes' WHERE epoch=?`, conn.Epoch).Exec(ctx)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var id sessionIdentity
	// Commit rotation before exchanging the short-lived access token at Xbox.
	var access string
	err = b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var encrypted string
		err := tx.NewRaw(`SELECT refresh_cipher FROM xbox_connections WHERE epoch=? AND generation=? AND refresh_cipher IS NOT NULL FOR UPDATE`, conn.Epoch, conn.Generation).Scan(ctx, &encrypted)
		if err != nil {
			return err
		}
		refresh, err := b.cipher.Decrypt(encrypted)
		if err != nil {
			return revoke(ctx, tx, conn.Epoch, runID)
		}
		var t tokenResult
		code, err := b.form(ctx, "token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {string(refresh)}}, &t)
		if t.Error == "invalid_grant" || code == 401 || code == 403 {
			return revoke(ctx, tx, conn.Epoch, runID)
		}
		if err != nil || code != 200 || t.Access == "" {
			return b.deferBatch(ctx, tx, conn.Epoch, runID, "refresh_failed", err)
		}
		if t.Refresh != "" {
			encrypted, err = b.cipher.Encrypt([]byte(t.Refresh))
			if err != nil {
				return err
			}
		}
		access = t.Access
		_, err = tx.NewRaw(`UPDATE xbox_connections SET refresh_cipher=?,generation=generation+1 WHERE epoch=? AND generation=?`, encrypted, conn.Epoch, conn.Generation).Exec(ctx)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || access == "" {
		return err
	}
	conn.Generation++
	err = readSessionIdentity(ctx, b.client, access, nil, &id, profileFresh)
	if err != nil || conn.Xuid != id.xuid {
		return b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
			if e := guard(ctx, tx, conn); e != nil {
				return ignoreDetached(e)
			}
			if err == nil {
				return revoke(ctx, tx, conn.Epoch, runID)
			}
			return b.deferBatch(ctx, tx, conn.Epoch, runID, "identity_failed", err)
		})
	}
	for i := 0; i < b.batch; i++ {
		var stop bool
		err = b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
			var w workItem
			err := tx.NewRaw(`SELECT run_id,kind,title_id,cursor_value,retries,expected,to_json(cursors) AS cursor_history,to_json(seen_ids) AS seen FROM xbox_sync_work WHERE run_id=? AND NOT done AND due<=now() ORDER BY CASE kind WHEN 'history' THEN 0 WHEN 'titles' THEN 1 ELSE 2 END,due,title_id,kind LIMIT 1 FOR UPDATE`, runID).Scan(ctx, &w)
			if errors.Is(err, sql.ErrNoRows) {
				stop = true
				if err := guard(ctx, tx, conn); err != nil {
					return err
				}
				return b.settle(ctx, tx, conn, runID)
			}
			if err != nil {
				return err
			}
			code, reason, delay, err := b.step(ctx, tx, conn, id.header, w)
			if err != nil {
				return err
			}
			if i == 0 && !profileFresh {
				profile, marshalErr := json.Marshal(id.Profile)
				if marshalErr != nil {
					return marshalErr
				}
				if _, err = tx.NewRaw(`UPDATE xbox_connections SET profile=?::jsonb WHERE epoch=?`, string(profile), conn.Epoch).Exec(ctx); err != nil {
					return err
				}
			}
			if w.Kind != "match" && w.Kind != "store" && reason != "missing_or_ambiguous_scid" {
				_, err = tx.NewRaw("UPDATE xbox_sync_runs SET requests=requests+1 WHERE id=?", runID).Exec(ctx)
			}
			if err != nil {
				return err
			}
			if reason == "" {
				return nil
			}
			if _, err = tx.NewRaw(`UPDATE xbox_sync_runs SET issues=issues || jsonb_build_object(?::text,?::text) WHERE id=?`, w.Kind, reason, runID).Exec(ctx); err != nil {
				return err
			}
			if _, err = tx.NewRaw("UPDATE xbox_sync_work SET outcome=? WHERE run_id=? AND kind=? AND title_id=?", reason, w.RunID, w.Kind, w.TitleID).Exec(ctx); err != nil {
				return err
			}
			if reason != "missing_or_ambiguous_scid" && (code == 401 || code == 429 || code >= 500 || code == 0) {
				if _, err = tx.NewRaw("UPDATE xbox_sync_runs SET recoverable_errors=recoverable_errors+1 WHERE id=?", runID).Exec(ctx); err != nil {
					return err
				}
				if w.Retries < 3 {
					delay = max(delay, time.Minute<<w.Retries)
					_, err = tx.NewRaw(`UPDATE xbox_sync_work SET retries=retries+1,due=now()+? * interval '1 second' WHERE run_id=? AND kind=? AND title_id=?`, int(delay.Seconds()), runID, w.Kind, w.TitleID).Exec(ctx)
					if err != nil {
						return err
					}
					stop = true
					_, err = tx.NewRaw(`UPDATE xbox_connections SET next_sync=now()+? * interval '1 second',retry_after=now()+? * interval '1 second' WHERE epoch=?`, int(delay.Seconds()), int(delay.Seconds()), conn.Epoch).Exec(ctx)
					return err
				}
				if code == 429 || code == 401 {
					stop = true
					return b.deferBatch(ctx, tx, conn.Epoch, runID, reason, rateDelay(delay))
				}
			}
			return finishWork(ctx, tx, w, false)
		})
		if err != nil {
			return ignoreDetached(err)
		}
		if stop {
			return nil
		}
	}
	return ignoreDetached(b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if e := guard(ctx, tx, conn); e != nil {
			return e
		}
		return b.settle(ctx, tx, conn, runID)
	}))
}
func ignoreDetached(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
func guard(ctx context.Context, tx bun.Tx, c activeConnection) error {
	var ok int
	return tx.NewRaw(`SELECT 1 FROM xbox_connections WHERE epoch=? AND generation=? AND account_id=? AND refresh_cipher IS NOT NULL FOR UPDATE`, c.Epoch, c.Generation, c.AccountID).Scan(ctx, &ok)
}
func revoke(ctx context.Context, tx bun.Tx, epoch, run string) error {
	if _, err := tx.NewRaw(`UPDATE xbox_connections SET refresh_cipher=NULL,generation=generation+1 WHERE epoch=?`, epoch).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewRaw(`UPDATE xbox_sync_runs SET status='failed',finished_at=now(),issues=issues || '{"credentials":"reauth_required"}'::jsonb WHERE id=?`, run).Exec(ctx)
	return err
}
func (b *Backend) deferBatch(ctx context.Context, tx bun.Tx, epoch, run, reason string, cause error) error {
	var limited rateDelay
	errors.As(cause, &limited)
	delay := max(5*time.Minute, time.Duration(limited))
	if _, err := tx.NewRaw(`UPDATE xbox_connections SET next_sync=now()+? * interval '1 second',retry_after=now()+? * interval '1 second' WHERE epoch=?`, int(delay.Seconds()), int(delay.Seconds()), epoch).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewRaw(`UPDATE xbox_sync_runs SET status=CASE WHEN succeeded>0 THEN 'partial' ELSE 'failed' END,finished_at=now(),issues=issues || jsonb_build_object('service',?::text) WHERE id=?`, reason, run).Exec(ctx)
	return err
}
func enqueue(ctx context.Context, tx bun.Tx, run, kind, title string) error {
	_, err := tx.NewRaw(`INSERT INTO xbox_sync_work(run_id,kind,title_id) VALUES(?,?,?) ON CONFLICT DO NOTHING`, run, kind, title).Exec(ctx)
	return err
}
func finishWork(ctx context.Context, tx bun.Tx, w workItem, success bool) error {
	if success {
		if _, err := tx.NewRaw(`UPDATE xbox_sync_runs SET succeeded=succeeded+1 WHERE id=?`, w.RunID).Exec(ctx); err != nil {
			return err
		}
	}
	_, err := tx.NewRaw(`UPDATE xbox_sync_work SET done=true,outcome=CASE WHEN ? THEN 'complete' ELSE outcome END WHERE run_id=? AND kind=? AND title_id=?`, success, w.RunID, w.Kind, w.TitleID).Exec(ctx)
	return err
}
func (b *Backend) settle(ctx context.Context, tx bun.Tx, c activeConnection, run string) error {
	var due *time.Time
	if err := tx.NewRaw(`SELECT min(due) FROM xbox_sync_work WHERE run_id=? AND NOT done`, run).Scan(ctx, &due); err != nil {
		return err
	}
	if due == nil {
		if _, err := tx.NewRaw(`UPDATE xbox_sync_runs r SET summary=(SELECT jsonb_build_object(
   'discovered',count(*),'new',count(*) FILTER(WHERE rt.is_new),'existing',count(*) FILTER(WHERE NOT rt.is_new),
   'matched',count(coalesce(t.manual_igdb_id,e.resolved_igdb_id)),'unmatched',count(*)-count(coalesce(t.manual_igdb_id,e.resolved_igdb_id)),'ambiguous',count(*) FILTER(WHERE e.resolved_igdb_id IS NULL AND t.manual_igdb_id IS NULL AND t.match_level='ambiguous'),
   'minutes_valid',count(*) FILTER(WHERE m.outcome='complete' AND t.minutes_status IN ('observed','observed_zero')),
   'minutes_missing',count(*) FILTER(WHERE m.run_id IS NULL OR t.minutes_status IN ('absent','unavailable')),
   'minutes_errors',count(*) FILTER(WHERE m.run_id IS NOT NULL AND m.outcome <> 'complete' AND t.minutes_status NOT IN ('absent','unavailable') AND left(t.minutes_status,8)<>'invalid_'),
   'non_retryable_http_errors',(SELECT count(*) FROM xbox_sync_work WHERE run_id=r.id AND (outcome IN ('access_denied','bad_request_unspecified','invalid_parameters','contract_version_rejected') OR (outcome ~ '^(catalog_)?http_4[0-9]{2}$' AND outcome NOT IN ('http_401','http_429')))),
   'failed_tasks',(SELECT count(*) FROM xbox_sync_work WHERE run_id=r.id AND outcome NOT IN ('complete','coverage_unknown','missing_or_ambiguous_scid','inconsistent_page','missing_list','inconsistent_rows','total_changed','inconsistent_total','invalid_cursor','invalid_or_repeated_cursor','safety_limit')),
   'coverage_unknown_tasks',(SELECT count(*) FROM xbox_sync_work WHERE run_id=r.id AND outcome='coverage_unknown'),
   'unavailable_tasks',(SELECT count(*) FROM xbox_sync_work WHERE run_id=r.id AND outcome='missing_or_ambiguous_scid'),
   'partial_response_tasks',(SELECT count(*) FROM xbox_sync_work WHERE run_id=r.id AND outcome IN ('inconsistent_page','missing_list','inconsistent_rows','total_changed','inconsistent_total','invalid_cursor','invalid_or_repeated_cursor','safety_limit')),
   'minutes_invalid',count(*) FILTER(WHERE left(t.minutes_status,8)='invalid_' AND m.run_id IS NOT NULL),
   'achievements_complete',count(*) FILTER(WHERE d.outcome='complete'),'achievements_partial',count(*) FILTER(WHERE d.run_id IS NOT NULL AND d.outcome IS DISTINCT FROM 'complete'),
   'discovery_coverage',(SELECT CASE WHEN count(*) FILTER(WHERE outcome='complete')=2 THEN 'complete' ELSE 'unknown' END FROM xbox_sync_work WHERE run_id=r.id AND kind IN ('history','titles')))
  FROM xbox_run_titles rt JOIN xbox_titles t ON t.account_id=r.account_id AND t.title_id=rt.title_id JOIN external_games e ON e.id=t.external_game_id
  LEFT JOIN xbox_sync_work m ON m.run_id=r.id AND m.title_id=t.title_id AND m.kind='minutes'
  LEFT JOIN xbox_sync_work d ON d.run_id=r.id AND d.title_id=t.title_id AND d.kind='detail' WHERE rt.run_id=r.id)
  WHERE r.id=?`, run).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewRaw(`UPDATE xbox_sync_runs SET finished_at=now(),status=CASE WHEN issues='{}' THEN 'complete' WHEN succeeded>0 OR titles_processed>0 THEN 'partial' ELSE 'failed' END WHERE id=?`, run).Exec(ctx); err != nil {
			return err
		}
		for _, q := range []string{`DELETE FROM xbox_run_titles WHERE run_id=?`, `DELETE FROM xbox_sync_work WHERE run_id=?`, `DELETE FROM xbox_achievement_stage WHERE run_id=?`} {
			if _, err := tx.NewRaw(q, run).Exec(ctx); err != nil {
				return err
			}
		}
		next := time.Now().Add(b.interval)
		due = &next
	}
	_, err := tx.NewRaw(`UPDATE xbox_connections SET next_sync=? WHERE epoch=?`, *due, c.Epoch).Exec(ctx)
	return err
}
