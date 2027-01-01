package tasks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/drzero42/nexorious/internal/services/retro"
	"github.com/drzero42/nexorious/internal/services/romm"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type RomMArgs struct {
	UserID string `json:"user_id"`
}

func (RomMArgs) Kind() string                 { return "romm_sync" }
func (RomMArgs) InsertOpts() river.InsertOpts { return retroInsertOpts() }

func retroInsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{
			// Both retro imports update the same account projections.
			ExcludeKind: true,
			ByArgs:      true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
				rivertype.JobStateRetryable, rivertype.JobStateScheduled,
			},
		},
	}
}

type RomMWorker struct {
	river.WorkerDefaults[RomMArgs]
	Service         retro.Service
	EnqueueMetadata func(context.Context, MetadataFetchArgs) error
}

func (*RomMWorker) Timeout(*river.Job[RomMArgs]) time.Duration { return 30 * time.Minute }
func (w *RomMWorker) Work(ctx context.Context, job *river.Job[RomMArgs]) error {
	user := job.Args.UserID
	id := fmt.Sprintf("romm-%d", job.ID)
	_, err := w.Service.DB.NewRaw(`INSERT INTO jobs(id,user_id,job_type,source,status,started_at)
 VALUES(?,?,'sync','romm','processing',now()) ON CONFLICT(id) DO UPDATE SET status='processing',error_message=NULL,completed_at=NULL`, id, user).Exec(ctx)
	if err != nil {
		return errors.New("RomM job unavailable")
	}
	err = w.Service.Sync(ctx, user)
	if err == nil && w.EnqueueMetadata != nil && w.Service.Catalog != nil && w.Service.Catalog.Configured() {
		err = w.queueMissing(ctx, user)
	}
	status := "completed"
	message := ""
	var code romm.HTTPError
	permanent := errors.Is(err, retro.ErrChanged) || errors.Is(err, romm.ErrConfig) || errors.Is(err, romm.HTTPError(401)) || errors.Is(err, romm.HTTPError(403))
	if err != nil {
		status = "failed"
		message = "RomM sync failed"
		if errors.As(err, &code) {
			message = code.Error()
		}
		if permanent {
			message = "Check RomM account and permissions"
		}
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, e := w.Service.DB.NewRaw("UPDATE jobs SET status=?,error_message=NULLIF(?,''),completed_at=now() WHERE id=? AND user_id=?", status, message, id, user).Exec(finish); e != nil {
		return errors.New("RomM job update failed")
	}
	if permanent {
		return river.JobCancel(errors.New(message))
	}
	if err != nil {
		return errors.New(message)
	}
	return nil
}
