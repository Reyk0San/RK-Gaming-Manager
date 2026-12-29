package xboxnetwork

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/drzero42/nexorious/internal/config"
	"github.com/drzero42/nexorious/internal/crypto"
	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

type gameCatalog interface {
	Configured() bool
	SearchGames(context.Context, string, int, []int) ([]igdb.GameMetadata, error)
	GetGameByID(context.Context, int) (*igdb.GameMetadata, error)
	ExternalGameURLs(context.Context, int) ([]string, error)
}

type Backend struct {
	catalog  gameCatalog
	db       *bun.DB
	cipher   *crypto.Encrypter
	client   *http.Client
	id       string
	batch    int
	interval time.Duration
}

func NewBackend(db *bun.DB, cipher *crypto.Encrypter, cfg *config.Config) *Backend {
	interval := cfg.XboxSyncInterval
	if interval < time.Minute {
		interval = 24 * time.Hour
	}
	return &Backend{db: db, cipher: cipher, client: secureClient(), id: cfg.XboxClientID, batch: min(32, max(1, cfg.XboxBatchSize)), interval: interval}
}
func (b *Backend) SetCatalog(c *igdb.Client) {
	if c == nil {
		b.catalog = nil
		return
	}
	b.catalog = c
}
func (b *Backend) Enabled() bool { return clientIDPattern.MatchString(b.id) && b.cipher != nil }

type Profile struct {
	Gamertag   string  `json:"gamertag,omitempty"`
	Avatar     string  `json:"avatar,omitempty"`
	Gamerscore *uint64 `json:"gamerscore,omitempty"`
}
type sessionIdentity struct {
	xuid, header string
	Profile      Profile
}
type rateDelay time.Duration

func (rateDelay) Error() string { return "rate limited" }
func rateLimitDelay(header string) rateDelay {
	delay := time.Minute
	if secs, e := strconv.Atoi(header); e == nil && secs >= 0 {
		delay = time.Duration(min(secs, 3600)) * time.Second
	} else if t, e := http.ParseTime(header); e == nil {
		delay = time.Until(t)
	}
	return rateDelay(max(time.Second, min(time.Hour, delay)))
}

type Challenge struct {
	ID      string    `json:"id"`
	URI     string    `json:"verification_uri"`
	Code    string    `json:"user_code"`
	Expires time.Time `json:"expires_at"`
}

func (b *Backend) form(ctx context.Context, path string, params url.Values, dst any) (int, error) {
	params.Set("client_id", b.id)
	return request(ctx, b.client, "POST", identityURL+path, "application/x-www-form-urlencoded", strings.NewReader(params.Encode()), nil, dst)
}
func (b *Backend) Start(ctx context.Context, user string) (Challenge, error) {
	var c Challenge
	if !b.Enabled() {
		return c, errors.New("xbox unavailable")
	}
	// Reserve the session before the network call so disconnect and a newer
	// challenge can invalidate an in-flight response.
	id := uuid.NewString()
	if _, err := b.db.NewRaw(`INSERT INTO xbox_authorizations(user_id,id,state,expires_at,poll_at,interval_seconds)
	VALUES(?,?,'starting',now()+interval '1 minute',now(),5) ON CONFLICT(user_id) DO UPDATE SET
	id=excluded.id,state='starting',device_cipher=NULL,expires_at=excluded.expires_at`, user, id).Exec(ctx); err != nil {
		return c, err
	}
	var v struct {
		Device   string `json:"device_code"`
		User     string `json:"user_code"`
		URI      string `json:"verification_uri"`
		Expires  int    `json:"expires_in"`
		Interval int
	}
	if _, err := b.form(ctx, "devicecode", url.Values{"scope": {"XboxLive.signin XboxLive.offline_access"}}, &v); err != nil {
		return c, err
	}
	if !validVerificationURI(v.URI) || !userCodePattern.MatchString(v.User) || v.Device == "" || v.Expires <= 0 || v.Expires > 3600 || v.Interval < 0 || v.Interval > v.Expires {
		return c, errors.New("invalid device challenge")
	}
	encrypted, err := b.cipher.Encrypt([]byte(v.Device))
	if err != nil {
		return c, err
	}
	c = Challenge{id, v.URI, v.User, time.Now().UTC().Add(time.Duration(v.Expires) * time.Second)}
	var saved string
	err = b.db.NewRaw(`UPDATE xbox_authorizations SET state='pending',device_cipher=?,expires_at=?,poll_at=now()+? * interval '1 second',interval_seconds=?
	WHERE user_id=? AND id=? AND state='starting' AND expires_at>now() RETURNING id`, encrypted, c.Expires, max(5, v.Interval), max(5, v.Interval), user, id).Scan(ctx, &saved)
	if err != nil {
		return Challenge{}, err
	}
	return c, nil
}
func (b *Backend) Authorization(ctx context.Context, user, id string) (string, error) {
	var state string
	err := b.db.NewRaw(`SELECT CASE WHEN state IN ('starting','pending') AND expires_at<=now() THEN 'expired' ELSE state END FROM xbox_authorizations WHERE user_id=? AND id::text=?`, user, id).Scan(ctx, &state)
	return state, err
}
func (b *Backend) Cancel(ctx context.Context, user, id string) error {
	_, err := b.db.NewRaw(`UPDATE xbox_authorizations SET state='cancelled',device_cipher=NULL WHERE user_id=? AND id::text=? AND state IN ('starting','pending')`, user, id).Exec(ctx)
	return err
}

type tokenResult struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Error   string
}

func (b *Backend) PollAuthorization(ctx context.Context) error {
	if !b.Enabled() {
		return nil
	}
	var row struct {
		UserID, ID, DeviceCipher string
		IntervalSeconds          int
		Expired                  bool
	}
	// Claim a poll for longer than the bounded identity exchange. Cancellation
	// and replacement stay available while the provider is responding.
	err := b.db.NewRaw(`WITH due AS (SELECT id FROM xbox_authorizations WHERE state='pending' AND least(poll_at,expires_at)<=now() ORDER BY poll_at LIMIT 1 FOR UPDATE SKIP LOCKED)
        UPDATE xbox_authorizations a SET poll_at=now()+interval '2 minutes' FROM due WHERE a.id=due.id
        RETURNING a.user_id,a.id,a.device_cipher,a.interval_seconds,a.expires_at<=now() AS expired`).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	finish := func(state string) error {
		_, e := b.db.NewRaw(`UPDATE xbox_authorizations SET state=?,device_cipher=NULL WHERE id=? AND state='pending'`, state, row.ID).Exec(ctx)
		return e
	}
	if row.Expired {
		return finish("expired")
	}
	device, err := b.cipher.Decrypt(row.DeviceCipher)
	if err != nil {
		return finish("failed")
	}
	var token tokenResult
	code, err := b.form(ctx, "token", url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {string(device)}}, &token)
	if token.Error == "authorization_pending" || token.Error == "slow_down" || code == 429 || code >= 500 || code == 0 {
		delay := row.IntervalSeconds
		if token.Error == "slow_down" {
			delay += 5
		}
		var limited rateDelay
		if errors.As(err, &limited) {
			delay = max(delay, int(time.Duration(limited)/time.Second))
		}
		_, err = b.db.NewRaw(`UPDATE xbox_authorizations SET interval_seconds=?,poll_at=now()+? * interval '1 second' WHERE id=? AND state='pending'`, delay, delay, row.ID).Exec(ctx)
		return err
	}
	if token.Error == "expired_token" {
		return finish("expired")
	}
	if err != nil || code != 200 || token.Access == "" || token.Refresh == "" {
		return finish("denied")
	}
	var identity sessionIdentity
	if err = readIdentity(ctx, b.client, token.Access, nil, &identity); err != nil {
		return finish("failed")
	}
	encrypted, err := b.cipher.Encrypt([]byte(token.Refresh))
	if err != nil {
		return err
	}
	return b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var claimed string
		if err := tx.NewRaw(`UPDATE xbox_authorizations SET state='connected',device_cipher=NULL WHERE id=? AND state='pending' AND expires_at>now() RETURNING id`, row.ID).Scan(ctx, &claimed); err != nil {
			return ignoreDetached(err)
		}
		var account string
		err = tx.NewRaw(`INSERT INTO xbox_accounts(id,user_id,xuid) VALUES(?,?,?) ON CONFLICT(user_id,xuid) DO UPDATE SET xuid=excluded.xuid RETURNING id`, uuid.NewString(), row.UserID, identity.xuid).Scan(ctx, &account)
		if err != nil {
			return err
		}
		if err = detach(ctx, tx, row.UserID); err != nil {
			return err
		}
		profile, err := json.Marshal(identity.Profile)
		if err != nil {
			return err
		}
		_, err = tx.NewRaw(`INSERT INTO xbox_connections(user_id,account_id,epoch,generation,refresh_cipher,profile) VALUES(?,?,?,1,?,?::jsonb)`, row.UserID, account, uuid.NewString(), encrypted, string(profile)).Exec(ctx)
		if err != nil {
			return err
		}
		return nil
	})
}
func detach(ctx context.Context, tx bun.Tx, user string) error {
	var epoch, account string
	err := tx.NewRaw(`DELETE FROM xbox_connections WHERE user_id=? RETURNING epoch,account_id`, user).Scan(ctx, &epoch, &account)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// The account snapshot is retained in xbox_titles. Remove only its live
	// projection from the collection, including on explicit account changes.
	_, err = tx.NewRaw(`WITH cleared AS (DELETE FROM progress_observations o USING user_game_platforms p,user_games g
	WHERE o.user_game_platform_id=p.id AND p.user_game_id=g.id AND g.user_id=? AND p.storefront='microsoft-store' AND o.source_account_id=?
	RETURNING o.user_game_platform_id AS id)
	UPDATE user_game_platforms p SET hours_played=m.hours_played,achievements_unlocked=m.achievements_unlocked,achievements_total=m.achievements_total
	FROM cleared LEFT JOIN progress_manual_overrides m ON m.user_game_platform_id=cleared.id WHERE p.id=cleared.id`, user, account).Exec(ctx)
	if err != nil {
		return err
	}
	_, err = tx.NewRaw(`UPDATE xbox_sync_runs SET status='cancelled',finished_at=now() WHERE epoch=? AND status='running'`, epoch).Exec(ctx)
	return err
}
func (b *Backend) Disconnect(ctx context.Context, user string) error {
	return b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewRaw(`DELETE FROM xbox_authorizations WHERE user_id=?`, user).Exec(ctx); err != nil {
			return err
		}
		return detach(ctx, tx, user)
	})
}
