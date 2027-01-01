package romm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRomM552Session(t *testing.T) {
	body, err := os.ReadFile("testdata/play-sessions-5.5.2.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []Session
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatal("missing session")
	}
	s := rows[0]
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	if !s.Start.Equal(start) || !s.End.Equal(start.Add(time.Hour)) || !s.Updated.Equal(start.Add(time.Hour+2*time.Second)) || string(s.Duration) != "1800000" {
		t.Fatal("session timestamps or measured duration changed")
	}
}

func TestSessionTimeFormats(t *testing.T) {
	for _, value := range []string{"2026-01-01T10:00:00.123", "2026-01-01T10:00:00.123Z", "2026-01-01T11:00:00.123+01:00"} {
		var s Session
		err := json.Unmarshal([]byte(fmt.Sprintf(`{"start_time":%q}`, value)), &s)
		if err != nil || !s.Start.Equal(time.Date(2026, 1, 1, 10, 0, 0, 123000000, time.UTC)) {
			t.Errorf("wrong instant for %s", value)
		}
	}
	for _, value := range []string{"", "2026-02-30T10:00:00", "2026-01-01", "2026-01-01T10:00:00+", "not-a-date"} {
		var s Session
		if json.Unmarshal([]byte(fmt.Sprintf(`{"updated_at":%q}`, value)), &s) == nil {
			t.Errorf("accepted %q", value)
		}
	}
}

func TestSessionPages(t *testing.T) {
	const row = `{"id":%d,"user_id":7,"rom_id":2,"start_time":"2026-01-02T10:00:00Z","end_time":"2026-01-02T11:00:00Z","updated_at":"2026-01-02T11:00:00Z"%s}`
	for _, tc := range []struct{ field, reason string }{
		{"", "omitted"}, {`,"duration_ms":null`, "null"}, {`,"duration_ms":0`, ""},
	} {
		t.Run("duration_"+tc.reason, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Query().Get("offset") {
				case "0":
					rows := make([]string, pageSize)
					for i := range rows {
						rows[i] = fmt.Sprintf(row, i+1, `,"duration_ms":1000`)
					}
					fmt.Fprintf(w, "[%s]", strings.Join(rows, ","))
				case "250":
					fmt.Fprintf(w, "["+row+"]", 251, tc.field)
				default:
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			c, err := New(srv.URL, "rmm_"+uuid.NewString())
			if err != nil {
				t.Fatal(err)
			}
			var s Snapshot
			err = c.readSessions(t.Context(), &s, 7)
			if tc.reason != "" {
				if !errors.Is(err, ErrPartial) || !strings.Contains(err.Error(), tc.reason) {
					t.Fatal(err)
				}
			} else if err != nil || len(s.Sessions) != 251 || s.Sessions[250].Milliseconds != 0 {
				t.Fatal("session pagination", err)
			}
		})
	}
}

func TestRead(t *testing.T) {
	token := "rmm_" + uuid.NewString()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("wrong request")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/users/me":
			fmt.Fprint(w, `{"id":7}`)
		case "/api/platforms":
			fmt.Fprint(w, `[{"id":8,"slug":"snes","igdb_id":19}]`)
		case "/api/roms":
			if r.URL.Query().Get("group_by_meta_id") != "false" {
				t.Error("grouped")
			}
			switch r.URL.Query().Get("offset") {
			case "0":
				fmt.Fprint(w, `{"offset":0,"total":2,"items":[{"id":1,"platform_id":8,"fs_name":"A","rom_user":{"user_id":7,"rom_id":1,"last_played":null,"completion":0}}]}`)
			case "1":
				fmt.Fprint(w, `{"offset":1,"total":2,"items":[{"id":2,"platform_id":8,"name":"B","ra_id":44,"ra_hash":"abc"}]}`)
			default:
				w.WriteHeader(400)
			}
		case "/api/collections":
			fmt.Fprint(w, `[{"id":3,"name":"Favorites","user_id":7,"rom_ids":[1,2]}]`)
		case "/api/play-sessions":
			w.WriteHeader(403)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c, err := New(srv.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.Read(t.Context(), 7)
	if err != nil || len(s.ROMs) != 2 || s.ROMs[1].RA != 44 || s.SessionsAvailable || len(s.Collections) != 1 {
		t.Fatal("unexpected snapshot", err)
	}
	u := s.ROMs[0].User
	if string(u.Completion) != "0" || string(u.LastPlayed) != "null" || u.Status != nil {
		t.Fatal("lost field presence")
	}
	if _, err = c.Read(t.Context(), 8); !errors.Is(err, ErrConfig) {
		t.Fatal("account change accepted")
	}
}

func TestErrors(t *testing.T) {
	for _, base := range []string{"", "ftp://invalid", "https://user@invalid", "https://invalid?param=1", "https://invalid/#fragment"} {
		if _, err := New(base, "rmm_"+uuid.NewString()); !errors.Is(err, ErrConfig) {
			t.Error("invalid origin accepted")
		}
	}
	for _, code := range []int{200, 206, 302, 401, 403, 429, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "/other")
				w.WriteHeader(code)
				fmt.Fprint(w, "invalid")
			}))
			defer srv.Close()
			c, err := New(srv.URL, "rmm_"+uuid.NewString())
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Identity(t.Context())
			var want error = HTTPError(code)
			if code < 300 {
				want = ErrPartial
			}
			if !errors.Is(err, want) {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err = c.Identity(ctx); !errors.Is(err, ErrTransport) {
				t.Fatal(err)
			}
		})
	}
}
