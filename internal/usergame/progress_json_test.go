package usergame

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProgressJSONCompatibility(t *testing.T) {
	for _, key := range []string{"ObservedAt", "observed_at"} {
		var state ProgressState
		if err := json.Unmarshal([]byte(`{"manual":{"hours_played":0},"observed":{"hours_played":null},"SourceAccountID":"private","SourceCredentialTag":"private","`+key+`":"2026-01-02T03:04:05Z"}`), &state); err != nil {
			t.Fatal(err)
		}
		if state.ObservedAt == nil || state.Manual.HoursPlayed == nil || *state.Manual.HoursPlayed != 0 || state.Observed.HoursPlayed != nil {
			t.Fatal(state)
		}
		data, err := json.Marshal(state)
		if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "ObservedAt") || !strings.Contains(string(data), `"observed_at":"2026-01-02T03:04:05Z"`) {
			t.Fatal(string(data), err)
		}
	}
}
