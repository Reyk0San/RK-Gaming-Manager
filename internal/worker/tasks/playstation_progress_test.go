package tasks_test

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/db/models"
	"github.com/drzero42/nexorious/internal/services/playstationprogress"
	"github.com/drzero42/nexorious/internal/services/playstationstore"
	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/drzero42/nexorious/internal/worker/tasks"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
)

func TestPlayStationObservationsThroughWorkers(t *testing.T) {
	truncateAllTables(t)
	ctx := context.Background()
	userID, foreignID, configID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	insertTestUser(t, testDB, userID)
	insertTestUser(t, testDB, foreignID)
	const gameID = 772001
	credentials := "encrypted-test-connection"
	if _, err := testDB.NewRaw(`INSERT INTO user_sync_configs(id,user_id,storefront,frequency,storefront_credentials)
		VALUES (?,?,'playstation-store','daily',?), (?,?,'playstation-store','manual',?)`,
		configID, userID, credentials, uuid.NewString(), foreignID, credentials).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.NewRaw(`INSERT INTO games(id,title) VALUES (?, 'PS fixture')`, gameID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	const ps4, ps5 = "playstation-4", "playstation-5"
	at := time.Now().UTC().Truncate(time.Microsecond)
	baseSet := []playstationprogress.Set{{ID: "NPWR00001_00", Name: "PS4 set", Trophies: []playstationprogress.Trophy{{ID: 0, Category: "platinum", Earned: true, EarnedAt: &at}}}}
	writer := tasks.UserGameWorker{DB: testDB}
	run := func(seconds *int64, sets []playstationprogress.Set, at time.Time) {
		t.Helper()
		snapshot := &playstationprogress.Snapshot{PlaytimeSeconds: seconds, Sets: sets}
		if seconds != nil {
			snapshot.PlaytimeAt = &at
		}
		if sets != nil {
			snapshot.TrophiesAt = &at
		}
		adapter := &fakeStorefrontAdapter{batches: [][]tasks.ExternalGameEntry{{
			{ExternalID: "CUSA00001_00", Title: "PS fixture", Platforms: []string{ps4}, OwnershipStatus: "owned", PlayStationProgress: snapshot},
			{ExternalID: "PPSA00001_00", Title: "PS fixture", Platforms: []string{ps5}, OwnershipStatus: "owned", PlayStationProgress: &playstationprogress.Snapshot{}},
		}}}
		dispatch := tasks.DispatchSyncWorker{DB: testDB, Adapter: adapterFactory(adapter)}
		job := uuid.NewString()
		if _, err := testDB.NewRaw(`INSERT INTO jobs(id,user_id,job_type,source,status,priority,total_items)
			VALUES (?,?,'sync','playstation-store','pending','low',0)`, job, userID).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if err := dispatch.Work(ctx, &river.Job[tasks.DispatchSyncArgs]{Args: tasks.DispatchSyncArgs{JobID: job, UserID: userID, Storefront: "playstation-store"}}); err != nil {
			t.Fatal(err)
		}
		// Pin the resolution selected by IGDB so variants exercise one game with
		// two distinct platform associations through the normal write worker.
		if _, err := testDB.NewRaw(`UPDATE external_games SET resolved_igdb_id=? WHERE user_id=?`, gameID, userID).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		var items []string
		if err := testDB.NewRaw(`SELECT id FROM job_items WHERE job_id=?`, job).Scan(ctx, &items); err != nil || len(items) != 2 {
			t.Fatalf("expected two version-specific job items, got %d: %v", len(items), err)
		}
		for _, item := range items {
			if err := writer.Work(ctx, &river.Job[tasks.UserGameArgs]{Args: tasks.UserGameArgs{JobItemID: item}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	seconds := int64(3723)
	run(&seconds, baseSet, at)
	var game, platform, external string
	if err := testDB.NewRaw(`SELECT p.user_game_id,p.id,p.external_game_id FROM user_game_platforms p
		JOIN user_games ug ON ug.id=p.user_game_id WHERE ug.user_id=? AND p.platform=?`, userID, ps4).Scan(ctx, &game, &platform, &external); err != nil {
		t.Fatal(err)
	}
	load := func() *playstationprogress.Snapshot {
		t.Helper()
		result, _, err := playstationprogress.LoadCurrent(ctx, testDB, userID, external, ps4, true)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if snapshot := load(); snapshot.PlaytimeSeconds == nil || *snapshot.PlaytimeSeconds != seconds || len(snapshot.Sets) != 1 {
		t.Fatal("snapshot lost source precision or trophy set")
	}
	if _, _, err := playstationprogress.LoadCurrent(ctx, testDB, foreignID, external, ps4, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-user snapshot visible: %v", err)
	}
	var zero float64
	update := usergame.UpdatePlatformParams{UserID: userID, UserGameID: game, PlatformID: platform,
		Fields: usergame.PlatformInput{HoursPlayed: &zero}}
	if err := usergame.UpdatePlatform(ctx, testDB, update); err != nil {
		t.Fatal(err)
	}
	more := int64(7200)
	run(&more, nil, at.Add(time.Hour))
	lower := int64(3600)
	lowerAt := at.Add(90 * time.Minute)
	run(&lower, nil, lowerAt)
	if snapshot := load(); *snapshot.PlaytimeSeconds != more || !snapshot.PlaytimeAt.Equal(lowerAt) {
		t.Fatal("later lower duration regressed the total or did not advance observation time")
	}
	run(nil, nil, at.Add(2*time.Hour))
	if snapshot := load(); *snapshot.PlaytimeSeconds != more || !snapshot.TrophiesAt.Equal(at) || len(snapshot.Sets) != 1 {
		t.Fatal("missing values overwrote observations")
	}
	// A partial read can publish a complete sibling set without replacing
	// the earlier earned state or that set's observation date.
	siblingAt := at.Add(3 * time.Hour)
	run(nil, []playstationprogress.Set{{ID: "NPWR00003_00", Name: "Valid sibling"}}, siblingAt)
	snapshot := load()
	if len(snapshot.Sets) != 2 || len(snapshot.Sets[0].Trophies) != 1 ||
		!snapshot.Sets[0].Trophies[0].Earned || snapshot.Sets[0].Trophies[0].EarnedAt == nil ||
		!snapshot.Sets[0].Trophies[0].EarnedAt.Equal(at) || snapshot.Sets[0].ObservedAt == nil || !snapshot.Sets[0].ObservedAt.Equal(at) {
		t.Fatal("partial trophy update changed the prior earned observation")
	}
	var effective float64
	if err := testDB.NewRaw(`SELECT hours_played FROM user_game_platforms WHERE id=?`, platform).Scan(ctx, &effective); err != nil || effective != 0 {
		t.Fatalf("manual zero lost: %v (%v)", effective, err)
	}
	update.Fields = usergame.PlatformInput{ClearHoursOverride: true}
	if err := usergame.UpdatePlatform(ctx, testDB, update); err != nil {
		t.Fatal(err)
	}
	if err := testDB.NewRaw(`SELECT hours_played FROM user_game_platforms WHERE id=?`, platform).Scan(ctx, &effective); err != nil || math.Abs(effective-2) > 0.0001 {
		t.Fatalf("automatic tracking did not restore: %v (%v)", effective, err)
	}
	var other struct {
		Count int
		Known int
	}
	if err := testDB.NewRaw(`SELECT COUNT(*) AS count, COUNT(hours_played) AS known
		FROM user_game_platforms WHERE user_game_id=? AND platform=?`, game, ps5).Scan(ctx, &other); err != nil || other.Count != 1 || other.Known != 0 {
		t.Fatalf("duplicate or manufactured PS5 playtime: %+v (%v)", other, err)
	}

	// Two in-flight observations must converge on the latest successful one.
	for _, queue := range []struct {
		store     string
		wantQueue string
	}{{"steam", ""}, {"playstation-store", tasks.QueuePlayStationSync}} {
		if got := (tasks.DispatchSyncArgs{Storefront: queue.store}).InsertOpts().Queue; got != queue.wantQueue {
			t.Fatalf("unexpected dispatch queue for %s: %q", queue.store, got)
		}
	}
	results := make(chan error, 2)
	for _, hours := range []int{3, 4} {
		go func() {
			playtime := int64(hours * 3600)
			observedAt := at.Add(time.Duration(hours) * time.Hour)
			results <- playstationprogress.Save(ctx, testDB, userID, configID, external, ps4, &credentials,
				playstationprogress.Snapshot{PlaytimeSeconds: &playtime, PlaytimeAt: &observedAt})
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if snapshot := load(); *snapshot.PlaytimeSeconds != 14400 || !snapshot.TrophiesAt.Equal(siblingAt) {
		t.Fatal("parallel durations replaced newer or unrelated observations")
	}

	if _, err := testDB.NewRaw(`UPDATE user_sync_configs SET storefront_credentials='reconnected' WHERE id=?`, configID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := playstationprogress.Save(ctx, testDB, userID, configID, external, ps4, &credentials,
		playstationprogress.Snapshot{PlaytimeSeconds: &seconds, PlaytimeAt: &at}); err == nil {
		t.Fatal("old connection was allowed to write")
	}
	if _, _, err := playstationprogress.LoadCurrent(ctx, testDB, userID, external, ps4, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old connection snapshot visible: %v", err)
	}
}

type psnConnectionChangeAdapter func(func([]tasks.ExternalGameEntry) error) error

func (a psnConnectionChangeAdapter) GetLibrary(_ context.Context, _ int, publish func([]tasks.ExternalGameEntry) error) error {
	return a(publish)
}

func TestPlayStationDispatchAbortsAfterConnectionChange(t *testing.T) {
	for _, outcome := range []string{"batch", "empty-library", "credentials-error"} {
		t.Run(outcome, func(t *testing.T) {
			truncateAllTables(t)
			ctx := context.Background()
			userID, configID, jobID := uuid.NewString(), uuid.NewString(), uuid.NewString()
			insertTestUser(t, testDB, userID)
			for _, row := range []struct {
				sql  string
				args []any
			}{
				{`INSERT INTO user_sync_configs(id,user_id,storefront,frequency,storefront_credentials) VALUES (?,?,'playstation-store','manual','old-connection')`, []any{configID, userID}},
				{`INSERT INTO jobs(id,user_id,job_type,source,status,priority,total_items) VALUES (?,?,'sync','playstation-store','pending','low',0)`, []any{jobID, userID}},
				{`INSERT INTO external_games(id,user_id,storefront,external_id,title,is_available) VALUES ('keep-psn',?,'playstation-store','PPSA-old','Keep',true)`, []any{userID}},
			} {
				if _, err := testDB.NewRaw(row.sql, row.args...).Exec(ctx); err != nil {
					t.Fatal(err)
				}
			}
			adapter := psnConnectionChangeAdapter(func(publish func([]tasks.ExternalGameEntry) error) error {
				if _, err := testDB.NewRaw(`UPDATE user_sync_configs SET storefront_credentials='new-connection' WHERE id=?`, configID).Exec(ctx); err != nil {
					t.Fatal(err)
				}
				switch outcome {
				case "batch":
					return publish([]tasks.ExternalGameEntry{{ExternalID: "PPSA-stale", Title: "Stale title", Platforms: []string{"playstation-5"}}})
				case "credentials-error":
					return tasks.ErrCredentials
				default:
					return nil
				}
			})
			worker := tasks.DispatchSyncWorker{DB: testDB, Adapter: adapterFactory(adapter)}
			if err := worker.Work(ctx, &river.Job[tasks.DispatchSyncArgs]{Args: tasks.DispatchSyncArgs{JobID: jobID, UserID: userID, Storefront: "playstation-store"}}); err != nil {
				t.Fatal(err)
			}
			var status string
			var available, credentialError bool
			var count int
			if err := testDB.NewRaw(`SELECT j.status,e.is_available,c.credentials_error,
				(SELECT count(*) FROM external_games WHERE user_id=j.user_id)
				FROM jobs j JOIN external_games e ON e.user_id=j.user_id JOIN user_sync_configs c ON c.user_id=j.user_id
				WHERE j.id=? AND e.id='keep-psn'`, jobID).Scan(ctx, &status, &available, &credentialError, &count); err != nil {
				t.Fatal(err)
			}
			if status != "failed" || !available || credentialError || count != 1 {
				t.Fatalf("stale dispatch published changes: %s %v %v %d", status, available, credentialError, count)
			}
		})
	}
}

func TestPlayStationPartialSyncCountsSkippedOnce(t *testing.T) {
	truncateAllTables(t)
	ctx := context.Background()
	userID, configID, jobID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	insertTestUser(t, testDB, userID)
	const store = "playstation-store"
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO user_sync_configs(id,user_id,storefront,frequency,storefront_credentials) VALUES (?,?,'playstation-store','daily','encrypted')`, []any{configID, userID}},
		{`INSERT INTO jobs(id,user_id,job_type,source,status,priority,total_items) VALUES (?,?,'sync','playstation-store','pending','low',0)`, []any{jobID, userID}},
	} {
		if _, err := testDB.NewRaw(query.sql, query.args...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	seedExternalGameSL(t, userID, store, "PPSA00000_00", nil)
	if _, err := testDB.NewRaw(`UPDATE external_games SET is_skipped=true WHERE user_id=?`, userID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	adapter := psnConnectionChangeAdapter(func(publish func([]tasks.ExternalGameEntry) error) error {
		entry := tasks.ExternalGameEntry{ExternalID: "PPSA00000_00", Title: "Skipped fixture", Platforms: []string{"playstation-5"}, OwnershipStatus: "owned"}
		if err := publish([]tasks.ExternalGameEntry{entry, entry}); err != nil {
			return err
		}
		return &playstationstore.SyncIssues{Trophies: true}
	})
	worker := tasks.DispatchSyncWorker{DB: testDB, Adapter: adapterFactory(adapter)}
	if err := worker.Work(ctx, &river.Job[tasks.DispatchSyncArgs]{Args: tasks.DispatchSyncArgs{JobID: jobID, UserID: userID, Storefront: store}}); err != nil {
		t.Fatal(err)
	}
	var job models.Job
	if err := testDB.NewSelect().Model(&job).Where("id = ?", jobID).Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if job.Status != "completed" || job.TotalItems != 1 || job.ErrorMessage == nil || !strings.Contains(*job.ErrorMessage, "Trophies") {
		t.Fatalf("partial run did not retain diagnostic and total: %+v", job)
	}
	var items []models.JobItem
	if err := testDB.NewSelect().Model(&items).Where("job_id = ?", jobID).Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Status != "skipped" || items[0].ErrorMessage == nil {
		t.Fatalf("missing skip outcome: %+v", items)
	}
	var changes int
	if err := testDB.NewRaw(`SELECT count(*) FROM changes WHERE job_id=? AND change_type='skipped'`, jobID).Scan(ctx, &changes); err != nil || changes != 1 {
		t.Fatalf("expected one skip change, got %d: %v", changes, err)
	}
}

func TestPlayStationStoreLinksFollowTypedSyncOutcome(t *testing.T) {
	for _, tc := range []struct {
		name      string
		outcome   error
		wantQueue int
	}{
		{"complete", nil, 1},
		{"partial-trophies", &playstationstore.SyncIssues{Trophies: true}, 1},
		{"partial-playtime", &playstationstore.SyncIssues{Playtime: true}, 1},
		{"rate-limited", &playstationstore.SyncIssues{Trophies: true, RateLimited: true}, 0},
		{"auth-failure", tasks.ErrCredentials, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncateAllTables(t)
			ctx := context.Background()
			userID, jobID := uuid.NewString(), uuid.NewString()
			insertTestUser(t, testDB, userID)
			if _, err := testDB.NewRaw(`INSERT INTO user_sync_configs(id,user_id,storefront,frequency,storefront_credentials)
				VALUES (?,?,'playstation-store','daily','encrypted')`, uuid.NewString(), userID).Exec(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := testDB.NewRaw(`INSERT INTO jobs(id,user_id,job_type,source,status,priority,total_items)
				VALUES (?,?,'sync','playstation-store','pending','low',0)`, jobID, userID).Exec(ctx); err != nil {
				t.Fatal(err)
			}
			adapter := psnConnectionChangeAdapter(func(func([]tasks.ExternalGameEntry) error) error { return tc.outcome })
			worker := tasks.DispatchSyncWorker{DB: testDB, Adapter: adapterFactory(adapter), RiverClient: newTestRiverClient(t)}
			if err := worker.Work(ctx, &river.Job[tasks.DispatchSyncArgs]{Args: tasks.DispatchSyncArgs{JobID: jobID, UserID: userID, Storefront: "playstation-store"}}); err != nil {
				t.Fatal(err)
			}
			var queued int
			if err := testDB.NewRaw(`SELECT count(*) FROM river_job WHERE kind = ? AND args->>'user_id' = ? AND args->>'storefront' = 'playstation-store'`,
				(tasks.StoreLinkRefreshDispatchArgs{}).Kind(), userID).Scan(ctx, &queued); err != nil || queued != tc.wantQueue {
				t.Fatalf("got %d queued link refreshes, want %d (%v)", queued, tc.wantQueue, err)
			}
		})
	}
}
