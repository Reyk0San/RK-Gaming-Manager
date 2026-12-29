package tasks_test

import (
	"context"
	"testing"

	"github.com/drzero42/nexorious/internal/worker/tasks"
	"github.com/riverqueue/river"
)

func TestXboxRiverJobsAreIndependentAndUnique(t *testing.T) {
	client := riverClientWith(t, func(workers *river.Workers) {
		river.AddWorker(workers, &tasks.XboxWorker{})
		river.AddWorker(workers, &tasks.XboxAuthorizationWorker{})
	})
	for _, args := range []river.JobArgs{tasks.XboxTickArgs{}, tasks.XboxAuthorizationArgs{}} {
		first, err := client.Insert(context.Background(), args, nil)
		if err != nil || first.UniqueSkippedAsDuplicate {
			t.Fatal("initial job", err)
		}
		second, err := client.Insert(context.Background(), args, nil)
		if err != nil || !second.UniqueSkippedAsDuplicate || first.Job.ID != second.Job.ID || string(first.Job.EncodedArgs) != "{}" {
			t.Fatal("unexpected River payload or duplicate", err)
		}
	}
}
