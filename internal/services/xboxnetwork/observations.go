package xboxnetwork

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

type observation struct {
	ID             string     `json:"id"`
	SCID           string     `json:"scid"`
	Name           string     `json:"name"`
	Description    string     `json:"description,omitempty"`
	Unlocked       bool       `json:"unlocked"`
	Secret         bool       `json:"secret"`
	At             *time.Time `json:"unlocked_at,omitempty"`
	Points         *int       `json:"gamerscore,omitempty"`
	PointsKnown    bool       `json:"gamerscore_known,omitempty"`
	MediaReason    string     `json:"media_reason,omitempty"`
	MediaStatus    string     `json:"media_status"`
	RarityStatus   string     `json:"rarity_status"`
	ImageURL       string     `json:"image_url,omitempty"`
	RarityCategory string     `json:"rarity_category,omitempty"`
	Rarity         *float64   `json:"rarity,omitempty"`
}

func achievement(raw json.RawMessage, title string) (observation, bool) {
	var a struct {
		ID, ServiceConfigID, Name, Description, LockedDescription, ProgressState string
		TitleAssociations                                                        []struct{ ID json.Number }
		IsSecret                                                                 *bool
		Progression                                                              struct{ TimeUnlocked string }
		Rewards                                                                  []struct{ Type, Value string }
		Rarity, MediaAssets                                                      json.RawMessage
	}
	if json.Unmarshal(raw, &a) != nil || a.ID == "" || len(a.ID) > 128 || !clientIDPattern.MatchString(a.ServiceConfigID) || a.IsSecret == nil || a.Rewards == nil {
		return observation{}, false
	}
	if !slices.ContainsFunc(a.TitleAssociations, func(t struct{ ID json.Number }) bool { return t.ID.String() == title }) {
		return observation{}, false
	}
	o := observation{ID: a.ID, SCID: strings.ToLower(a.ServiceConfigID), Secret: *a.IsSecret, Name: a.Name, Description: a.LockedDescription}
	switch a.ProgressState {
	case "Achieved":
		o.Unlocked = true
		o.Description = a.Description
		if a.Progression.TimeUnlocked != "" {
			at, e := time.Parse(time.RFC3339, a.Progression.TimeUnlocked)
			if e == nil {
				o.At = &at
			}
		}
	case "InProgress", "NotStarted":
		if o.Secret {
			o.Name = "Secret achievement"
			o.Description = ""
		}
	default:
		return observation{}, false
	}
	points := 0
	for _, reward := range a.Rewards {
		if strings.EqualFold(reward.Type, "Gamerscore") {
			v, e := strconv.ParseUint(reward.Value, 10, 31)
			if e != nil || int64(v)+int64(points) > math.MaxInt32 {
				return observation{}, false
			}
			points += int(v)
			o.PointsKnown = true
		}
	}
	if o.PointsKnown {
		o.Points = &points
	}
	o.Rarity, o.RarityCategory, o.RarityStatus = achievementRarity(a.Rarity)
	media := inspectAchievementMedia(a.MediaAssets, o.Secret && !o.Unlocked, nil)
	o.ImageURL, o.MediaStatus, o.MediaReason = media.URL, media.Status, media.Reason
	return o, true
}
func (b *Backend) step(ctx context.Context, tx bun.Tx, c activeConnection, header string, w workItem) (int, string, time.Duration, error) {
	if w.Kind == "store" {
		return b.resolveStore(ctx, tx, c, w)
	}
	if w.Kind == "match" {
		return b.match(ctx, tx, c, w)
	}
	var scid *string
	if w.Kind == "minutes" {
		if err := tx.NewRaw(`SELECT CASE WHEN NOT t.scid_conflict AND NOT EXISTS (SELECT 1 FROM xbox_titles other WHERE other.account_id=t.account_id AND other.title_id<>t.title_id AND other.scid=t.scid) THEN t.scid END FROM xbox_titles t WHERE t.account_id=? AND t.title_id=?`, c.AccountID, w.TitleID).Scan(ctx, &scid); err != nil {
			return 0, "", 0, err
		}
		if scid == nil {
			if err := guard(ctx, tx, c); err != nil {
				return 0, "", 0, err
			}
			return 0, "missing_or_ambiguous_scid", 0, markStatus(ctx, tx, c, w, "unavailable")
		}
	}
	user := "/users/xuid(" + c.Xuid + ")/"
	q := url.Values{}
	var endpoint string
	switch w.Kind {
	case "history":
		endpoint = "https://titlehub.xboxlive.com" + user + "titles/titlehistory/decoration/achievement,image,scid"
		q.Set("maxItems", "25")
	case "titles":
		endpoint = "https://achievements.xboxlive.com" + user + "history/titles"
	case "detail":
		endpoint = "https://achievements.xboxlive.com" + user + "achievements"
		q.Set("titleId", w.TitleID)
		q.Set("maxItems", "100")
	case "minutes":
		endpoint = "https://userstats.xboxlive.com" + user + "scids/" + *scid + "/stats/MinutesPlayed"
	default:
		return 0, "invalid_work", 0, nil
	}
	if w.CursorValue != "" {
		q.Set("continuationToken", w.CursorValue)
	}
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	var raw json.RawMessage
	code, err := request(ctx, b.client, "GET", endpoint, "", nil, http.Header{"Authorization": {header}, "X-Xbl-Contract-Version": {"2"}, "Accept": {"application/json"}, "Accept-Language": {"en-US"}}, &raw)
	if e := guard(ctx, tx, c); e != nil {
		return 0, "", 0, e
	}
	if err != nil {
		reason := "transport_error"
		if code != 0 {
			reason = "http_" + strconv.Itoa(code)
		}
		var d diagnostic
		if errors.As(err, &d) {
			reason = d.Error()
		}
		var delay rateDelay
		errors.As(err, &delay)
		if w.Kind == "detail" || w.Kind == "minutes" {
			if e := markStatus(ctx, tx, c, w, reason); e != nil {
				return code, "", 0, e
			}
		}
		return code, reason, time.Duration(delay), nil
	}
	if w.Kind == "minutes" {
		seconds, status := parseMinutes(raw, c.Xuid, *scid)
		if _, err = tx.NewRaw(`UPDATE xbox_titles SET seconds=coalesce(?,seconds),last_attempt_at=now(),playtime_at=CASE WHEN ?::bigint IS NULL THEN playtime_at ELSE now() END,minutes_status=? WHERE account_id=? AND title_id=?`, seconds, seconds, status, c.AccountID, w.TitleID).Exec(ctx); err != nil {
			return code, "", 0, err
		}
		if strings.HasPrefix(status, "invalid_") {
			return code, status, 0, nil
		}
		if seconds != nil {
			if err = project(ctx, tx, c, w.TitleID); err != nil {
				return code, "", 0, err
			}
		}
		return code, "", 0, finishWork(ctx, tx, w, true)
	}
	var data struct {
		page
		Xuid string
	}
	if w.Kind == "detail" {
		if err := markStatus(ctx, tx, c, w, "partial"); err != nil {
			return code, "", 0, err
		}
	}
	if json.Unmarshal(raw, &data) != nil || (data.Xuid != "" && data.Xuid != c.Xuid) {
		return code, "inconsistent_page", 0, nil
	}
	entries := data.Titles
	if w.Kind == "detail" {
		entries = data.Achievements

	}
	if entries == nil {
		return code, "missing_list", 0, nil
	}
	var prior, cursors []string
	if err = json.Unmarshal(w.Seen, &prior); err != nil {
		return code, "", 0, err
	}
	if err = json.Unmarshal(w.CursorHistory, &cursors); err != nil {
		return code, "", 0, err
	}
	ids := make(map[string]bool, len(prior))
	for _, id := range prior {
		ids[id] = true
	}
	inconsistent := false
	for _, row := range entries {
		var id string
		if w.Kind == "detail" {
			o, ok := achievement(row, w.TitleID)
			if !ok {
				inconsistent = true
				continue
			}
			id = o.SCID + "/" + o.ID
			if !ids[id] {
				payload, marshalErr := json.Marshal(o)
				if marshalErr != nil {
					return code, "", 0, marshalErr
				}
				_, err = tx.NewRaw(`INSERT INTO xbox_achievement_stage(run_id,title_id,item_key,item) VALUES(?,?,?,?::jsonb) ON CONFLICT DO NOTHING`, w.RunID, w.TitleID, id, string(payload)).Exec(ctx)
			}
		} else {
			id, err = saveTitle(ctx, tx, c, w, row)
		}
		if err != nil {
			return code, "", 0, err
		}
		if id == "-" {
			continue
		}
		if id == "" || ids[id] {
			inconsistent = true
			continue
		}
		ids[id] = true
		prior = append(prior, id)
	}
	if inconsistent {
		return code, "inconsistent_rows", 0, nil
	}
	if data.PagingInfo == nil || (data.PagingInfo.TotalRecords == nil && data.PagingInfo.ContinuationToken == nil) {
		return code, "coverage_unknown", 0, nil
	}
	expected := data.PagingInfo.TotalRecords
	if expected == nil {
		expected = w.Expected
	} else if w.Expected != nil && *expected != *w.Expected {
		return code, "total_changed", 0, nil
	}
	var next string
	if t := data.PagingInfo.ContinuationToken; len(t) > 0 && json.Unmarshal(t, &next) != nil {
		return code, "invalid_cursor", 0, nil
	}
	if expected != nil && (*expected < len(prior) || next == "" && *expected != len(prior)) {
		return code, "inconsistent_total", 0, nil
	}
	if next != "" {
		if len(next) > 4096 || strings.TrimSpace(next) == "" || strings.ContainsAny(next, "\x00\r\n") || slices.Contains(cursors, next) {
			return code, "invalid_or_repeated_cursor", 0, nil
		}
		if len(cursors) >= 511 || len(prior) > 50000 {
			return code, "safety_limit", 0, nil
		}
		cursors = append(cursors, next)
		cs, marshalErr := json.Marshal(cursors)
		if marshalErr != nil {
			return code, "", 0, marshalErr
		}
		seen, marshalErr := json.Marshal(prior)
		if marshalErr != nil {
			return code, "", 0, marshalErr
		}
		_, err = tx.NewRaw(`UPDATE xbox_sync_work SET cursor_value=?,cursors=ARRAY(SELECT jsonb_array_elements_text(?::jsonb)),seen_ids=ARRAY(SELECT jsonb_array_elements_text(?::jsonb)),expected=?,due=now(),retries=0 WHERE run_id=? AND kind=? AND title_id=?`, next, string(cs), string(seen), expected, w.RunID, w.Kind, w.TitleID).Exec(ctx)
		return code, "", 0, err
	}
	if w.Kind == "detail" {
		order, marshalErr := json.Marshal(prior)
		if marshalErr != nil {
			return code, "", 0, marshalErr
		}
		_, err = tx.NewRaw(`UPDATE xbox_titles t SET achievements=s.items,earned=s.earned,possible=s.total,score=s.score,max_score=s.max_score,achievement_status='complete',achievements_at=now()
 FROM (SELECT coalesce(jsonb_agg(item ORDER BY provider.ord),'[]'::jsonb) items,count(*) FILTER(WHERE (item->>'unlocked')::boolean) earned,count(*) total,
 CASE WHEN count(*) FILTER(WHERE (item->>'unlocked')::boolean AND item->>'gamerscore' IS NULL)=0 THEN
 coalesce(sum((item->>'gamerscore')::integer) FILTER(WHERE (item->>'unlocked')::boolean),0) END score,
 CASE WHEN count(*) FILTER(WHERE item->>'gamerscore' IS NULL)=0 THEN coalesce(sum((item->>'gamerscore')::integer),0) END max_score
 FROM xbox_achievement_stage JOIN jsonb_array_elements_text(?::jsonb) WITH ORDINALITY AS provider(key,ord) ON provider.key=item_key
 WHERE run_id=? AND title_id=?) s WHERE t.account_id=? AND t.title_id=?`, string(order), w.RunID, w.TitleID, c.AccountID, w.TitleID).Exec(ctx)
		if err == nil {
			err = project(ctx, tx, c, w.TitleID)
		}
		if err != nil {
			return code, "", 0, err
		}
	}
	return code, "", 0, finishWork(ctx, tx, w, true)
}
func markStatus(ctx context.Context, tx bun.Tx, c activeConnection, w workItem, status string) error {
	col := "achievement_status"
	if w.Kind == "minutes" {
		col = "minutes_status"
	}
	_, err := tx.NewRaw("UPDATE xbox_titles SET "+col+"=?,last_attempt_at=now() WHERE account_id=? AND title_id=?", status, c.AccountID, w.TitleID).Exec(ctx)
	return err
}
func parseMinutes(raw json.RawMessage, xuid, scid string) (*int64, string) {
	var v struct {
		StatListsCollection []struct {
			Stats []struct {
				XUID, SCID, Name string
				Value            json.RawMessage
			}
		}
	}
	if json.Unmarshal(raw, &v) != nil || v.StatListsCollection == nil {
		return nil, "invalid_format"
	}
	var seconds *int64
	for _, list := range v.StatListsCollection {
		if list.Stats == nil {
			return nil, "invalid_format"
		}
		for _, stat := range list.Stats {
			if stat.Name == "MinutesPlayed" && (stat.XUID != xuid || !strings.EqualFold(stat.SCID, scid)) {
				return nil, "invalid_identity"
			}
			if stat.Name != "MinutesPlayed" {
				continue
			}
			var value string
			switch {
			case len(stat.Value) == 0 || string(stat.Value) == "null":
				return nil, "unavailable"
			case stat.Value[0] == '"':
				if json.Unmarshal(stat.Value, &value) != nil {
					return nil, "invalid_format"
				}
			case stat.Value[0] == '-' || stat.Value[0] >= '0' && stat.Value[0] <= '9':
				value = string(stat.Value)
			default:
				return nil, "invalid_format"
			}
			minutes, err := strconv.ParseInt(value, 10, 64)
			if errors.Is(err, strconv.ErrRange) || minutes > math.MaxInt64/60 {
				return nil, "invalid_range"
			}
			if err != nil {
				return nil, "invalid_conversion"
			}
			if minutes < 0 {
				return nil, "invalid_negative"
			}
			n := minutes * 60
			if seconds != nil && *seconds != n {
				return nil, "invalid_conflict"
			}
			seconds = &n
		}
	}
	if seconds == nil {
		return nil, "absent"
	}
	if *seconds == 0 {
		return seconds, "observed_zero"
	}
	return seconds, "observed"
}
func saveTitle(ctx context.Context, tx bun.Tx, c activeConnection, w workItem, raw json.RawMessage) (string, error) {
	var t struct {
		TitleID                                                     json.Number
		Name, Type, TitleType, ServiceConfigID, ProductID, Platform string
		ReleaseDate                                                 string
		Devices                                                     []string
		Detail                                                      struct{ Availabilities []struct{ ProductID string } }
	}
	if json.Unmarshal(raw, &t) != nil || !numericClaim.MatchString(t.TitleID.String()) || strings.TrimSpace(t.Name) == "" {
		return "", nil
	}
	id := t.TitleID.String()
	category := titleCategory(t.Type, t.TitleType, t.Name)
	var isNew bool
	if err := tx.NewRaw("SELECT NOT EXISTS(SELECT 1 FROM xbox_titles WHERE account_id=? AND title_id=?)", c.AccountID, id).Scan(ctx, &isNew); err != nil {
		return "", err
	}
	meta := map[string]string{}
	var availabilityIDs []string
	for _, a := range t.Detail.Availabilities {
		availabilityIDs = append(availabilityIDs, a.ProductID)
	}
	if product, conflict := explicitProduct(t.ProductID, availabilityIDs); conflict {
		meta["product_conflict"] = "true"
	} else if product != "" {
		meta["product_id"] = product
	}
	if year := releaseYear(t.ReleaseDate); year != "" {
		meta["release_year"] = year
	}
	metadata, marshalErr := json.Marshal(meta)
	if marshalErr != nil {
		return "", marshalErr
	}
	var external string
	err := tx.NewRaw(`INSERT INTO external_games(id,user_id,storefront,external_id,title,source_metadata) VALUES(?,?,'microsoft-store',?,?,?::jsonb)
 ON CONFLICT(user_id,storefront,external_id) DO UPDATE SET title=excluded.title,updated_at=now(),source_metadata=CASE WHEN (excluded.source_metadata->>'product_conflict')='true' OR (external_games.source_metadata->>'product_conflict')='true' OR (excluded.source_metadata->>'product_id' IS NOT NULL AND external_games.source_metadata->>'product_id'<>excluded.source_metadata->>'product_id') THEN (coalesce(external_games.source_metadata,'{}')-'product_id') || '{"product_conflict":"true"}'::jsonb ELSE coalesce(external_games.source_metadata,'{}')||excluded.source_metadata END RETURNING id`, uuid.NewString(), c.UserID, "xbox:"+c.AccountID+":"+id, t.Name, string(metadata)).Scan(ctx, &external)
	if err != nil {
		return "", err
	}
	rawDevices := []string{}
	for _, p := range append(t.Devices, t.Platform) {
		if p != "" && len(p) <= 128 && !slices.Contains(rawDevices, p) {
			rawDevices = append(rawDevices, p)
		}
	}
	devices, platformConflict := titlePlatforms(t.Name, rawDevices)
	rawPlatforms, marshalErr := json.Marshal(rawDevices)
	if marshalErr != nil {
		return "", marshalErr
	}
	platforms, marshalErr := json.Marshal(devices)
	if marshalErr != nil {
		return "", marshalErr
	}
	var scid *string
	if clientIDPattern.MatchString(t.ServiceConfigID) {
		v := strings.ToLower(t.ServiceConfigID)
		scid = &v
	}
	_, err = tx.NewRaw(`INSERT INTO xbox_titles(account_id,title_id,external_game_id,activity,achievement_title,scid,platforms,category,platform_conflict,raw_devices) VALUES(?,?,?,?,?,?,ARRAY(SELECT jsonb_array_elements_text(?::jsonb)),?,?,ARRAY(SELECT jsonb_array_elements_text(?::jsonb)))
 ON CONFLICT(account_id,title_id) DO UPDATE SET activity=xbox_titles.activity OR excluded.activity,achievement_title=xbox_titles.achievement_title OR excluded.achievement_title,
 scid_conflict=xbox_titles.scid_conflict OR (xbox_titles.scid IS NOT NULL AND excluded.scid IS NOT NULL AND xbox_titles.scid<>excluded.scid),scid=coalesce(xbox_titles.scid,excluded.scid),
 platform_conflict=xbox_titles.platform_conflict OR excluded.platform_conflict, category=CASE WHEN excluded.category='unknown' OR (excluded.category='game' AND xbox_titles.category IN ('demo','game_preview','application')) THEN xbox_titles.category ELSE excluded.category END,raw_devices=ARRAY(SELECT DISTINCT unnest(xbox_titles.raw_devices || excluded.raw_devices) ORDER BY 1),platforms=ARRAY(SELECT DISTINCT unnest(xbox_titles.platforms || excluded.platforms) ORDER BY 1)`, c.AccountID, id, external, w.Kind == "history", w.Kind == "titles", scid, string(platforms), category, platformConflict, string(rawPlatforms)).Exec(ctx)
	if err != nil {
		return "", err
	}
	if _, err = tx.NewRaw(`INSERT INTO xbox_sync_work(run_id,kind,title_id)
 SELECT ?,'match',t.title_id FROM xbox_titles t JOIN external_games e ON e.id=t.external_game_id
 WHERE t.account_id=? AND t.title_id=? AND e.resolved_igdb_id IS NULL AND t.manual_igdb_id IS NULL
 AND (t.match_key IS DISTINCT FROM `+matchKeySQL+` OR t.matched_at<=now()-interval '7 days') ON CONFLICT DO NOTHING`, w.RunID, c.AccountID, id).Exec(ctx); err != nil {
		return "", err
	}
	if _, err = tx.NewRaw(`INSERT INTO xbox_sync_work(run_id,kind,title_id)
 SELECT ?,'store',t.title_id FROM xbox_titles t JOIN external_games e ON e.id=t.external_game_id WHERE t.account_id=? AND t.title_id=?
 AND e.store_link IS NULL AND (e.source_metadata->>'product_id' IS NOT NULL OR (t.match_level='manual' AND e.resolved_igdb_id IS NOT NULL)) ON CONFLICT DO NOTHING`, w.RunID, c.AccountID, id).Exec(ctx); err != nil {
		return "", err
	}
	if scid != nil {
		if err = enqueue(ctx, tx, w.RunID, "minutes", id); err != nil {
			return "", err
		}
	}
	if w.Kind == "titles" {
		if err = enqueue(ctx, tx, w.RunID, "detail", id); err != nil {
			return "", err
		}
	}
	_, err = tx.NewRaw(`WITH fresh AS (INSERT INTO xbox_run_titles(run_id,title_id,is_new) VALUES(?,?,?) ON CONFLICT DO NOTHING RETURNING 1) UPDATE xbox_sync_runs SET titles_processed=titles_processed+(SELECT count(*) FROM fresh) WHERE id=?`, w.RunID, id, isNew, w.RunID).Exec(ctx)
	return id, err
}
func project(ctx context.Context, tx bun.Tx, c activeConnection, title string) error {
	var row struct {
		ExternalGameID   string
		Seconds          *int64
		Earned, Possible *int
		CollectedAt      *time.Time
	}
	if err := tx.NewRaw(`SELECT external_game_id,seconds,earned,possible,coalesce(playtime_at,achievements_at) collected_at FROM xbox_titles WHERE account_id=? AND title_id=?`, c.AccountID, title).Scan(ctx, &row); err != nil {
		return err
	}
	var hours *float64
	if row.Seconds != nil {
		h := float64(*row.Seconds) / 3600
		hours = &h
	}
	return usergame.ObserveLinkedTitle(ctx, tx, c.UserID, row.ExternalGameID, c.AccountID, hours, row.Earned, row.Possible, row.CollectedAt)
}
