package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/drzero42/nexorious/internal/services/retro"
	ra "github.com/drzero42/nexorious/internal/services/retroachievements"
	"github.com/riverqueue/river"
)

type AchievementsArgs struct {
	UserID string `json:"user_id"`
}

func (AchievementsArgs) Kind() string                 { return "retro_achievements_sync" }
func (AchievementsArgs) InsertOpts() river.InsertOpts { return retroInsertOpts() }

type AchievementsWorker struct {
	river.WorkerDefaults[AchievementsArgs]
	Service retro.Achievements
}

func (*AchievementsWorker) Timeout(*river.Job[AchievementsArgs]) time.Duration {
	return 30 * time.Minute
}
func (w *AchievementsWorker) Work(ctx context.Context, job *river.Job[AchievementsArgs]) error {
	user := job.Args.UserID
	id := fmt.Sprintf("ra-%d", job.ID)
	_, err := w.Service.DB.NewRaw(`INSERT INTO jobs(id,user_id,job_type,source,status,started_at)
 VALUES(?,?,'sync','retroachievements','processing',now()) ON CONFLICT(id) DO UPDATE SET status='processing',error_message=NULL,completed_at=NULL`, id, user).Exec(ctx)
	if err != nil {
		return errors.New("RetroAchievements job unavailable")
	}
	err = w.Service.Sync(ctx, user)
	status := "completed"
	message := ""
	var code *ra.HTTPError
	permanent := errors.Is(err, retro.ErrChanged) || errors.Is(err, ra.ErrAccount)
	var delay time.Duration
	if err != nil {
		status = "failed"
		message = "RetroAchievements sync failed"
		switch {
		case permanent:
			message = "Check RetroAchievements credentials and account"
		case errors.Is(err, ra.ErrPartial):
			message = ra.ErrPartial.Error()
		case errors.As(err, &code):
			message = code.Error()
			if code.Status == 429 || code.Status == 503 {
				// River snoozes do not consume regular attempts. Bound them too.
				var meta struct{ Snoozes int }
				if len(job.Metadata) > 0 && json.Unmarshal(job.Metadata, &meta) != nil || meta.Snoozes >= 3 {
					permanent = true
				} else {
					delay = max(time.Minute, code.RetryAfter)
					status = "pending"
				}
			}
		}
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, e := w.Service.DB.NewRaw(`UPDATE jobs SET status=?,error_message=NULLIF(?,''),completed_at=CASE WHEN ?='pending' THEN NULL ELSE now() END WHERE id=? AND user_id=?`, status, message, status, id, user).Exec(finish); e != nil {
		return errors.New("RetroAchievements job update failed")
	}
	if delay > 0 {
		return river.JobSnooze(delay)
	}
	if permanent {
		return river.JobCancel(errors.New(message))
	}
	if err != nil {
		return errors.New(message)
	}
	return nil
}
