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
		return errors.New("Xbox unavailable")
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
	err = readIdentity(ctx, b.client, access, nil, &id)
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
			if i == 0 {
				profile, _ := json.Marshal(id.Profile)
				if _, err = tx.NewRaw(`UPDATE xbox_connections SET profile=?::jsonb WHERE epoch=?`, string(profile), conn.Epoch).Exec(ctx); err != nil {
					return err
				}
			}
			if _, err = tx.NewRaw(`UPDATE xbox_sync_runs SET requests=requests+1 WHERE id=?`, runID).Exec(ctx); err != nil {
				return err
			}
			if reason == "" {
				return nil
			}
			if _, err = tx.NewRaw(`UPDATE xbox_sync_runs SET issues=issues || jsonb_build_object(?::text,?::text) WHERE id=?`, w.Kind, reason, runID).Exec(ctx); err != nil {
				return err
			}
			if code == 401 || code == 429 || code >= 500 || code == 0 {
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
	_, err = b.db.NewRaw(`UPDATE xbox_connections SET next_sync=now() WHERE epoch=? AND generation=?`, conn.Epoch, conn.Generation).Exec(ctx)
	return err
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
	_, err := tx.NewRaw(`UPDATE xbox_sync_work SET done=true WHERE run_id=? AND kind=? AND title_id=?`, w.RunID, w.Kind, w.TitleID).Exec(ctx)
	return err
}
func (b *Backend) settle(ctx context.Context, tx bun.Tx, c activeConnection, run string) error {
	var due *time.Time
	if err := tx.NewRaw(`SELECT min(due) FROM xbox_sync_work WHERE run_id=? AND NOT done`, run).Scan(ctx, &due); err != nil {
		return err
	}
	if due == nil {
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
