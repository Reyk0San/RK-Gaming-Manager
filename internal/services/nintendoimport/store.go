package nintendoimport

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

type Revision struct {
	ID          int64       `json:"id,omitempty"`
	Observation Observation `json:"observation"`
	State       string      `json:"state"`
	CSV         bool        `json:"from_csv"`
	JSON        bool        `json:"from_json"`
	Outcome     string      `json:"outcome,omitempty"`
}

type Record struct {
	ID      string `json:"id,omitempty"`
	Profile string `json:"profile_key"`
	Identity
	IGDB       int        `json:"igdb_id,omitempty"`
	PlatformID string     `json:"platform_id,omitempty"`
	Manual     *float64   `json:"manual_hours"`
	Effective  *float64   `json:"effective_hours"`
	Revisions  []Revision `json:"revisions"`
}

// Load the history in one snapshot. Neither profile keys nor game IDs are
// sufficient ownership checks, even for an authenticated request.
func History(ctx context.Context, db bun.IDB, user, profile, platform string) ([]Record, error) {
	var rows []struct {
		ID, Profile, IdentityData, PlatformID, Payload, State string
		IGDB                                                  int
		Manual, Effective                                     *float64
		RevisionID                                            int64
		FromCSV, FromJSON                                     bool
	}
	err := db.NewRaw(`SELECT a.id::text AS id,a.profile_key AS profile,a.identity_data::text,
 coalesce(a.igdb_id,0) AS igdb,coalesce(p.id,'') AS platform_id,
 m.hours_played AS manual,p.hours_played AS effective,
 o.id AS revision_id,o.payload::text,o.state,o.from_csv,o.from_json
 FROM nintendo_activities a JOIN nintendo_observations o ON o.activity_id=a.id
 LEFT JOIN user_game_platforms p ON p.id=a.platform_id
 AND EXISTS(SELECT 1 FROM user_games g WHERE g.id=p.user_game_id AND g.user_id=a.user_id)
 LEFT JOIN progress_manual_overrides m ON m.user_game_platform_id=p.id
 WHERE a.user_id=? AND (?='' OR a.profile_key=?) AND (?='' OR p.id=?)
 ORDER BY a.profile_key,a.activity_key,o.id`, user, profile, profile, platform, platform).Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := []Record{}
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].ID != r.ID {
			rec := Record{ID: r.ID, Profile: r.Profile, IGDB: r.IGDB, PlatformID: r.PlatformID, Manual: r.Manual, Effective: r.Effective}
			if err = json.Unmarshal([]byte(r.IdentityData), &rec.Identity); err != nil {
				return nil, err
			}
			out = append(out, rec)
		}
		v := Revision{ID: r.RevisionID, State: r.State, CSV: r.FromCSV, JSON: r.FromJSON}
		if err = json.Unmarshal([]byte(r.Payload), &v.Observation); err != nil {
			return nil, err
		}
		rec := &out[len(out)-1]
		rec.Revisions = append(rec.Revisions, v)
	}
	return out, nil
}

// Never order conflicting exports by upload time. A known historical revision
// is a duplicate even if a newer value has since become active.
func classify(previous []Revision, o Observation, csv bool) Revision {
	next := Revision{Observation: o, CSV: csv, JSON: !csv, State: "active", Outcome: "new"}
	for _, v := range previous {
		old := v.Observation
		if old.Day != o.Day {
			continue
		}
		if reflect.DeepEqual(old, o) {
			v.CSV = v.CSV || csv
			v.JSON = v.JSON || !csv
			v.Outcome = "unchanged"
			return v
		}
		if v.State != "active" {
			continue
		}
		next.Outcome = "conflict"
		if old.Updated != "" && o.Updated != "" && old.Zone == o.Zone {
			cmp := strings.Compare(o.Updated, old.Updated)
			if cmp == 0 && old.Clock != "" && o.Clock != "" {
				cmp = strings.Compare(o.Clock, old.Clock)
			}
			if cmp > 0 {
				next.Outcome = "updated"
			} else if cmp < 0 {
				next.Outcome = "stale"
			}
		}
		if next.Outcome != "updated" {
			next.State = next.Outcome
		}
	}
	return next
}

func saveRevision(ctx context.Context, tx bun.Tx, id string, v Revision) error {
	if v.Outcome == "unchanged" {
		_, err := tx.NewRaw(`UPDATE nintendo_observations SET from_csv=?,from_json=? WHERE id=? AND (from_csv<>? OR from_json<>?)`, v.CSV, v.JSON, v.ID, v.CSV, v.JSON).Exec(ctx)
		return err
	}
	if v.Outcome == "updated" {
		if _, err := tx.NewRaw(`UPDATE nintendo_observations SET state='superseded' WHERE activity_id=? AND slot=? AND state='active'`, id, v.Observation.Day).Exec(ctx); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(v.Observation)
	if err != nil {
		return err
	}
	_, err = tx.NewRaw(`INSERT INTO nintendo_observations(activity_id,slot,payload,state,from_csv,from_json)
 VALUES(?,?,?::jsonb,?,?,?)`, id, v.Observation.Day, string(payload), v.State, v.CSV, v.JSON).Exec(ctx)
	return err
}

func saveRecord(ctx context.Context, tx bun.Tx, user string, r *Record) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
		data, err := json.Marshal(r.Identity)
		if err != nil {
			return err
		}
		_, err = tx.NewRaw(`INSERT INTO nintendo_activities(id,user_id,profile_key,activity_key,identity_data)
 VALUES(?,?,?,?,?::jsonb)`, r.ID, user, r.Profile, r.Key, string(data)).Exec(ctx)
		if err != nil {
			return err
		}
	}
	for _, v := range r.Revisions {
		if err := saveRevision(ctx, tx, r.ID, v); err != nil {
			return err
		}
	}
	return nil
}
