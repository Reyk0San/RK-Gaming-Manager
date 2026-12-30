package romm

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
