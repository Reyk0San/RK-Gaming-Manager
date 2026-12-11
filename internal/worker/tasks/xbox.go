package tasks

import (
	"context"
	"errors"
	"time"

	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type XboxTickArgs struct{}

func (XboxTickArgs) Kind() string { return "xbox_tick" }

type XboxWorker struct {
	river.WorkerDefaults[XboxTickArgs]
	Backend *xboxnetwork.Backend
}

func (*XboxWorker) Timeout(*river.Job[XboxTickArgs]) time.Duration { return 4 * time.Minute }
func (w *XboxWorker) Work(ctx context.Context, _ *river.Job[XboxTickArgs]) error {
	if err := w.Backend.SyncBatch(ctx); err != nil {
		return errors.New("Xbox background operation failed")
	}
	return nil
}

type XboxAuthorizationArgs struct{}

func (XboxAuthorizationArgs) Kind() string { return "xbox_authorization" }

type XboxAuthorizationWorker struct {
	river.WorkerDefaults[XboxAuthorizationArgs]
	Backend *xboxnetwork.Backend
}

func (*XboxAuthorizationWorker) Timeout(*river.Job[XboxAuthorizationArgs]) time.Duration {
	return 100 * time.Second
}
func (w *XboxAuthorizationWorker) Work(ctx context.Context, _ *river.Job[XboxAuthorizationArgs]) error {
	if err := w.Backend.PollAuthorization(ctx); err != nil {
		return errors.New("Xbox authorization poll failed")
	}
	return nil
}
func xboxInsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 2, UniqueOpts: river.UniqueOpts{ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}
func (XboxAuthorizationArgs) InsertOpts() river.InsertOpts { return xboxInsertOpts() }
func (XboxTickArgs) InsertOpts() river.InsertOpts          { return xboxInsertOpts() }
