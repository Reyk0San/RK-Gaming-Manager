package xboxnetwork

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/uptrace/bun"
)

type ConnectionState struct {
	Configured     bool            `json:"configured"`
	Connected      bool            `json:"connected"`
	ReauthRequired bool            `json:"reauth_required"`
	Profile        json.RawMessage `json:"profile,omitempty"`
}

func (b *Backend) State(ctx context.Context, user string) (ConnectionState, error) {
	s := ConnectionState{Configured: b.Enabled()}
	var profile string
	err := b.db.NewRaw(`SELECT refresh_cipher IS NOT NULL,refresh_cipher IS NULL,profile FROM xbox_connections WHERE user_id=?`, user).Scan(ctx, &s.Connected, &s.ReauthRequired, &profile)
	if err == nil {
		s.Profile = json.RawMessage(profile)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return s, err
}

type RunView struct {
	ID                string          `json:"id"`
	Execution         string          `json:"execution"`
	Status            string          `json:"status"`
	StartedAt         time.Time       `json:"started_at"`
	FinishedAt        *time.Time      `json:"finished_at"`
	CatalogRequests   int             `json:"catalog_requests"`
	Requests          int             `json:"requests"`
	TitlesProcessed   int             `json:"titles_processed"`
	Issues            json.RawMessage `json:"issues"`
	Summary           json.RawMessage `json:"summary"`
	RecoverableErrors int             `json:"recoverable_errors"`
	Pending           int             `json:"pending"`
}

func (b *Backend) Runs(ctx context.Context, user string) ([]RunView, error) {
	rows := []RunView{}
	err := b.db.NewRaw(`SELECT r.id,r.status,CASE WHEN r.status='cancelled' THEN 'cancelled' WHEN r.issues->>'credentials'='reauth_required' THEN 'reauth_required' WHEN r.status='running' THEN 'running' WHEN r.summary IS NOT NULL OR r.status='complete' THEN 'finished' WHEN r.status='failed' OR r.issues->>'service' IS NOT NULL THEN 'stopped' ELSE 'unknown' END execution,r.started_at,r.finished_at,r.requests,r.catalog_requests,r.titles_processed,r.issues,r.summary,r.recoverable_errors,(SELECT count(*) FROM xbox_sync_work w WHERE w.run_id=r.id AND r.status='running' AND NOT done) pending FROM xbox_sync_runs r JOIN xbox_connections c ON c.account_id=r.account_id WHERE c.user_id=? ORDER BY r.started_at DESC LIMIT 20`, user).Scan(ctx, &rows)
	return rows, err
}

type TitleView struct {
	Cover              *string         `json:"cover_art_url"`
	MatchedName        *string         `json:"matched_name"`
	CollectionLinked   bool            `json:"collection_linked"`
	InCollection       bool            `json:"in_collection"`
	ExistingPlatforms  json.RawMessage `json:"existing_platforms"`
	ImportPlatforms    []string        `json:"import_platforms"`
	ImportDiagnostic   string          `json:"import_diagnostic,omitempty"`
	CatalogPlatformIDs string          `bun:"catalog_platform_ids" json:"-"`
	Reported           []string        `bun:"reported,array" json:"-"`
	Blocked            []string        `bun:"blocked,array" json:"-"`
	ID                 string          `json:"title_id"`
	External           string          `json:"external_game_id"`
	Name               string          `json:"name"`
	IGDB               *int            `json:"matched_igdb_id"`
	Activity           bool            `json:"from_activity"`
	AchievementTitle   bool            `json:"from_achievements"`
	Ownership          string          `json:"commercial_ownership"`
	StoreDiagnostic    string          `json:"store_diagnostic"`
	StoreCheckedAt     *time.Time      `json:"store_checked_at"`
	PlatformConflict   bool            `json:"platform_conflict"`
	CollectionPlatform *string         `json:"collection_platform"`
	ProjectedAt        *time.Time      `json:"projected_at"`
	ManualUpdatedAt    *time.Time      `json:"manual_updated_at"`
	VerifiedStoreURL   *string         `json:"verified_store_url"`
	StoreURL           *string         `json:"store_url"`
	Category           string          `json:"category"`
	RawDevices         json.RawMessage `json:"raw_devices"`
	MatchDiagnostic    *string         `json:"match_diagnostic"`
	MatchLevel         string          `json:"match_level"`
	Candidates         json.RawMessage `json:"match_candidates"`
	SyncEnabled        *bool           `json:"sync_from_source"`
	Platforms          json.RawMessage `json:"reported_platforms"`
	ManualHours        *float64        `json:"manual_hours"`
	EffectiveHours     *float64        `json:"effective_hours"`
	LastAttemptAt      *time.Time      `json:"last_attempt_at"`
	PlaytimeAt         *time.Time      `json:"playtime_at"`
	AchievementsAt     *time.Time      `json:"achievements_at"`
	Seconds            *int64          `json:"observed_seconds"`
	MinutesDiagnostic  *string         `json:"minutes_diagnostic"`
	MinutesStatus      *string         `json:"minutes_status"`
	AchievementStatus  *string         `json:"achievement_status"`
	Earned             *int            `json:"unlocked"`
	Possible           *int            `json:"total"`
	Score              *int            `json:"earned_gamerscore"`
	MaxScore           *int            `json:"possible_gamerscore"`
	Percent            *float64        `json:"percent"`

	MetadataNeedsEnrichment bool `json:"metadata_needs_enrichment"`
}

const titleSelect = `SELECT t.title_id AS id,e.id AS external,e.title AS name,coalesce(t.manual_igdb_id,e.resolved_igdb_id) AS igdb,t.activity,t.achievement_title,'unknown' AS ownership,CASE WHEN e.store_link ~ '^[A-Za-z0-9]{12}$' THEN 'https://www.xbox.com/fr-FR/games/store/-/' || upper(e.store_link) END store_url,
CASE WHEN e.store_link ~ '^[A-Za-z0-9]{12}$' THEN coalesce(t.store_diagnostic,'existing_link')
 WHEN e.source_metadata->>'product_conflict'='true' THEN 'ambiguous_product_ids'
 WHEN t.platform_conflict THEN 'platform_conflict'
 WHEN e.source_metadata->>'product_id' IS NULL THEN CASE WHEN t.store_checked_product LIKE 'igdb:%' AND e.resolved_igdb_id IS NOT NULL THEN coalesce(t.store_diagnostic,'missing_product_id') ELSE 'missing_product_id' END
 WHEN t.store_checked_product IS DISTINCT FROM e.source_metadata->>'product_id' THEN 'not_checked'
 ELSE coalesce(t.store_diagnostic,'not_checked') END store_diagnostic,t.store_checked_at,t.platform_conflict,
 linked.collection_platform,linked.projected_at,linked.manual_updated_at,t.category,to_json(t.raw_devices) AS raw_devices,CASE WHEN t.manual_igdb_id IS NOT NULL OR (e.resolved_igdb_id IS NOT NULL AND t.match_level<>'certain') THEN 'manual' ELSE t.match_level END match_level,
 CASE WHEN t.manual_igdb_id IS NOT NULL AND e.resolved_igdb_id IS NULL THEN 'manual_metadata_missing'
 WHEN t.manual_igdb_id IS NOT NULL AND t.manual_igdb_id<>e.resolved_igdb_id THEN 'manual_reference_conflict'
 WHEN t.match_level='manual' AND t.manual_igdb_id IS NULL AND e.resolved_igdb_id IS NULL THEN 'manual_history_missing' END match_diagnostic,
  (SELECT COALESCE(jsonb_agg(CASE WHEN NULLIF(g.cover_art_url,'') IS NOT NULL AND
       (g.cover_art_url LIKE '/static/cover_art/%' OR NULLIF(candidate.item->>'cover_art_url','') IS NULL)
     THEN candidate.item || jsonb_build_object('cover_art_url',g.cover_art_url) ELSE candidate.item END ORDER BY candidate.ord),'[]')
   FROM jsonb_array_elements(t.candidates) WITH ORDINALITY AS candidate(item,ord)
   LEFT JOIN games g ON g.id=CASE WHEN (candidate.item->>'id') ~ '^[0-9]{1,10}$' THEN (candidate.item->>'id')::bigint END) AS candidates,
  linked.sync_enabled,to_json(t.platforms) AS platforms,linked.manual_hours,linked.effective_hours,t.last_attempt_at,t.playtime_at,t.achievements_at,t.seconds,CASE WHEN t.minutes_status='observed_zero' THEN 'observed' WHEN left(t.minutes_status,8)='invalid_' THEN 'invalid' ELSE t.minutes_status END minutes_status,coalesce(t.minutes_status,CASE WHEN t.scid IS NULL OR t.scid_conflict THEN 'unavailable' END) minutes_diagnostic,t.achievement_status,t.earned,t.possible,t.score,t.max_score,100.0*t.earned/nullif(t.possible,0) AS percent,
  CASE WHEN t.store_diagnostic='verified_fr' AND t.store_checked_at IS NOT NULL AND NOT t.platform_conflict
   AND e.store_link ~ '^[A-Za-z0-9]{12}$' AND coalesce(e.source_metadata->>'product_conflict','')<>'true'
   AND ((t.store_checked_product=e.store_link AND e.source_metadata->>'product_id'=e.store_link)
    OR (e.source_metadata->>'product_id' IS NULL AND t.store_checked_product=
     'igdb:'||e.resolved_igdb_id||':'||t.category||':'||t.platforms::text||':'||e.title||':'||coalesce(e.source_metadata->>'release_year','')))
   THEN 'https://www.xbox.com/fr-FR/games/store/-/' || upper(e.store_link) END verified_store_url,
  catalog.cover_art_url AS cover,catalog.title AS matched_name,
  catalog.id IS NOT NULL AND (NULLIF(btrim(catalog.igdb_slug),'') IS NULL OR NULLIF(btrim(catalog.description),'') IS NULL
    OR COALESCE(catalog.cover_art_url,'') NOT LIKE '/static/cover_art/%') AS metadata_needs_enrichment,
  EXISTS(SELECT 1 FROM user_game_platforms p JOIN user_games g ON g.id=p.user_game_id
   WHERE g.user_id=c.user_id AND p.external_game_id=e.id AND p.storefront='microsoft-store') AS collection_linked,
  library.id IS NOT NULL AS in_collection,
  coalesce((SELECT jsonb_agg(p.platform ORDER BY p.platform) FROM user_game_platforms p
   WHERE p.user_game_id=library.id AND p.storefront='microsoft-store' AND (p.external_game_id IS NULL OR p.external_game_id=e.id)), '[]') AS existing_platforms,
  coalesce(catalog.igdb_platform_ids,'') AS catalog_platform_ids,t.platforms AS reported,
  ARRAY(SELECT existing.platform FROM user_game_platforms existing WHERE existing.user_game_id=library.id
    AND existing.storefront='microsoft-store' AND existing.external_game_id<>e.id) AS blocked
FROM xbox_titles t JOIN xbox_connections c ON c.account_id=t.account_id JOIN external_games e ON e.id=t.external_game_id AND e.user_id=c.user_id
LEFT JOIN games catalog ON catalog.id=e.resolved_igdb_id AND (t.manual_igdb_id IS NULL OR catalog.id=t.manual_igdb_id)
LEFT JOIN user_games library ON library.game_id=catalog.id AND library.user_id=c.user_id
LEFT JOIN LATERAL (SELECT max(p.platform) collection_platform,max(o.projected_at) projected_at,max(m.updated_at) FILTER(WHERE m.hours_played IS NOT NULL) manual_updated_at,bool_and(p.sync_from_source) sync_enabled,max(m.hours_played) manual_hours,max(p.hours_played) effective_hours FROM user_game_platforms p
JOIN user_games g ON g.id=p.user_game_id AND g.user_id=c.user_id LEFT JOIN progress_manual_overrides m ON m.user_game_platform_id=p.id
LEFT JOIN progress_observations o ON o.user_game_platform_id=p.id AND o.source_account_id=c.account_id::text
WHERE p.external_game_id=e.id AND p.storefront='microsoft-store' HAVING count(*)=1) linked ON true WHERE c.user_id=?`

// setImportPlatforms is shared by the read API and by Import under its title
// and connection locks. Storage formats never enter the API response.
func (v *TitleView) setImportPlatforms() {
	v.ImportPlatforms = []string{}
	v.ImportDiagnostic = ""
	switch {
	case v.PlatformConflict:
		v.ImportDiagnostic = "provider_platform_conflict"
		return
	case v.IGDB == nil || v.MatchDiagnostic != nil || (v.MatchLevel != "manual" && v.MatchLevel != "certain"):
		v.ImportDiagnostic = "match_not_confirmed"
		return
	case v.CollectionLinked && v.CollectionPlatform == nil:
		v.ImportDiagnostic = "multiple_collection_links"
		return
	}
	ids, err := igdb.DecodePlatformIDs(v.CatalogPlatformIDs)
	if err != nil {
		v.ImportDiagnostic = "invalid_platform_metadata"
		return
	}
	if len(ids) == 0 {
		v.ImportDiagnostic = "missing_platform_metadata"
		return
	}
	blocked := false
	for _, platform := range v.Reported {
		if !slices.Contains(ids, discoveryPlatformIDs[platform]) {
			continue
		}
		if slices.Contains(v.Blocked, platform) {
			blocked = true
			continue
		}
		if v.CollectionPlatform == nil || platform == *v.CollectionPlatform {
			v.ImportPlatforms = append(v.ImportPlatforms, platform)
		}
	}
	slices.Sort(v.ImportPlatforms)
	v.ImportPlatforms = slices.Compact(v.ImportPlatforms)
	if len(v.ImportPlatforms) > 0 {
		return
	}
	if blocked {
		v.ImportDiagnostic = "platform_linked_to_another_title"
		return
	}
	v.ImportDiagnostic = "incompatible_platform"
}

func (b *Backend) Titles(ctx context.Context, user string, offset, limit int, category, level string) ([]TitleView, error) {
	rows := []TitleView{}
	err := b.db.NewRaw(titleSelect+" AND (?='' OR t.category=?) AND (?='' OR (e.resolved_igdb_id IS NULL AND t.manual_igdb_id IS NULL AND t.match_level=?)) ORDER BY e.title,t.title_id LIMIT ? OFFSET ?", user, category, category, level, level, limit, offset).Scan(ctx, &rows)
	for i := range rows {
		rows[i].setImportPlatforms()
	}
	return rows, err
}
func (b *Backend) Title(ctx context.Context, user, id string) (TitleView, error) {
	var v TitleView
	err := b.db.NewRaw(titleSelect+" AND t.title_id=?", user, id).Scan(ctx, &v)
	if err == nil {
		v.setImportPlatforms()
	}
	return v, err
}

// MetadataTarget authorizes a catalog refresh against the current Xbox account
// and its confirmed title. A refresh never mutates the Xbox account or mapping.
func (b *Backend) MetadataTarget(ctx context.Context, user, title, epoch string) (int, bool, error) {
	var v TitleView
	err := b.db.NewRaw(titleSelect+" AND t.title_id=? AND c.refresh_cipher IS NOT NULL AND (?='' OR c.epoch::text=?)", user, title, epoch, epoch).Scan(ctx, &v)
	if err != nil {
		return 0, false, err
	}
	if v.IGDB == nil || v.MatchDiagnostic != nil || (v.MatchLevel != "manual" && v.MatchLevel != "certain") {
		return 0, false, ErrInvalidSelection
	}
	return *v.IGDB, v.MetadataNeedsEnrichment, nil
}

func (b *Backend) Achievements(ctx context.Context, user, id string, offset, limit int) (json.RawMessage, error) {
	var value string
	err := b.db.NewRaw(`SELECT jsonb_build_object('coverage',t.achievement_status,'snapshot_available',t.achievements IS NOT NULL,'metadata_diagnostics',jsonb_build_object(
 'endpoint',CASE WHEN t.achievement_status IN ('complete','partial') THEN t.achievement_status
 WHEN t.achievement_status IS NOT NULL THEN 'unavailable' END,
 'media',(SELECT jsonb_object_agg(status,n) FROM (SELECT coalesce(item->>'media_status','unmeasured') status,count(*) n FROM jsonb_array_elements(t.achievements) item GROUP BY 1) m),
 'media_reasons',(SELECT jsonb_object_agg(reason,n) FROM (SELECT item->>'media_reason' reason,count(*) n FROM jsonb_array_elements(t.achievements) item WHERE item->>'media_reason' IS NOT NULL GROUP BY 1) m),
 'rarity',(SELECT jsonb_object_agg(status,n) FROM (SELECT coalesce(item->>'rarity_status','unmeasured') status,count(*) n FROM jsonb_array_elements(t.achievements) item GROUP BY 1) r)),
 'items',coalesce((SELECT jsonb_agg((CASE WHEN p.item->>'secret'='true' AND p.item->>'unlocked'='false' THEN
   (p.item - 'name' - 'description' - 'image_url' - 'unlocked_at' - 'rarity' - 'rarity_category') || '{"name":"Secret achievement"}'::jsonb
  ELSE p.item END - 'media_status' - 'media_reason' - 'rarity_status' - 'gamerscore_known') ORDER BY p.n) FROM (SELECT item,n FROM jsonb_array_elements(t.achievements) WITH ORDINALITY AS a(item,n) ORDER BY n LIMIT ? OFFSET ?) p),'[]')) FROM xbox_titles t JOIN xbox_connections c ON c.account_id=t.account_id WHERE c.user_id=? AND t.title_id=?`, limit, offset, user, id).Scan(ctx, &value)
	return json.RawMessage(value), err
}
func (b *Backend) Link(ctx context.Context, user, title, platform string, enabled *bool) error {
	return b.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var c activeConnection
		if err := tx.NewRaw(`SELECT account_id,user_id FROM xbox_connections WHERE user_id=? FOR SHARE`, user).Scan(ctx, &c); err != nil {
			return err
		}
		var external string
		if err := tx.NewRaw(`SELECT external_game_id FROM xbox_titles WHERE account_id=? AND title_id=? FOR UPDATE`, c.AccountID, title).Scan(ctx, &external); err != nil {
			return err
		}
		return linkPlatform(ctx, tx, c, title, external, platform, enabled)
	})
}

func linkPlatform(ctx context.Context, tx bun.Tx, c activeConnection, title, external, platform string, enabled *bool) error {
	user := c.UserID
	var game int
	if err := tx.NewRaw(`SELECT g.game_id FROM user_games g JOIN user_game_platforms p ON p.user_game_id=g.id
	   WHERE g.user_id=? AND p.id=? AND p.storefront='microsoft-store' FOR UPDATE OF g`, user, platform).Scan(ctx, &game); err != nil {
		return err
	}
	var linkedID string
	if err := tx.NewRaw(`UPDATE user_game_platforms p SET external_game_id=?,sync_from_source=coalesce(?,p.sync_from_source)
	   FROM user_games g WHERE g.id=p.user_game_id AND g.user_id=? AND p.id=? AND p.storefront='microsoft-store'
	    AND (p.external_game_id IS NULL OR p.external_game_id=?) RETURNING p.id`, external, enabled, user, platform, external).Scan(ctx, &linkedID); err != nil {
		return err
	}
	var matched string
	if err := tx.NewRaw(`UPDATE external_games SET resolved_igdb_id=? WHERE id=? AND user_id=? AND (resolved_igdb_id IS NULL OR resolved_igdb_id=?) RETURNING id`, game, external, user, game).Scan(ctx, &matched); err != nil {
		return err
	}
	if err := tx.NewRaw("UPDATE xbox_titles SET match_level='manual',manual_igdb_id=? WHERE account_id=? AND title_id=? AND (manual_igdb_id IS NULL OR manual_igdb_id=?) RETURNING title_id", game, c.AccountID, title, game).Scan(ctx, &matched); err != nil {
		return err
	}
	return project(ctx, tx, c, title)
}
