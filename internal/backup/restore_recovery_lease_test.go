package backup

import (
	"context"
	"errors"
	"testing"
)

func TestBK02RecoveryInspectionRespectsOperationLease(t *testing.T) {
	dir := t.TempDir()
	first := NewService(nil, "", dir, t.TempDir(), "test")
	second := NewService(nil, "", dir, t.TempDir(), "test")
	release, err := first.acquireOperation()
	if err != nil {
		t.Fatal(err)
	}
	for _, svc := range []*Service{first, second} {
		report, err := svc.InspectRestoreRecovery(context.Background())
		if report.State != RecoveryBlocked || !errors.Is(err, ErrOperationInProgress) {
			t.Errorf("inspection bypassed active lease: state=%s error=%v", report.State, err)
		}
	}
	release()
	report, err := second.InspectRestoreRecovery(context.Background())
	if report.State != RecoveryInactive || err != nil {
		t.Fatalf("inspection failed after lease release: state=%s error=%v", report.State, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report, err = second.InspectRestoreRecovery(ctx)
	if report.State != RecoveryBlocked || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled inspection: state=%s error=%v", report.State, err)
	}
}
