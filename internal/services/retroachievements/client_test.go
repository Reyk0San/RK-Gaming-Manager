package retroachievements

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/ratelimit"
	"github.com/google/uuid"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func fixture(t *testing.T, reply func(*http.Request) (int, string)) (*Client, string) {
	t.Helper()
	secret := uuid.NewString()
	c := New(ratelimit.NewLocal(1000, 10), roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" || req.URL.Host != "retroachievements.org" || req.URL.Scheme != "https" || req.URL.Query().Get("y") != secret {
			t.Error("wrong request")
		}
		code, body := reply(req)
		if code == 0 {
			return nil, errors.New(secret)
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Retry-After": {"17"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}), "6.7.0-qual.c2")
	return c, secret
}

func TestProfileRETINC07(t *testing.T) {
	body, err := os.ReadFile("testdata/ret-inc-07.json")
	if err != nil {
		t.Fatal(err)
	}
	c, key := fixture(t, func(r *http.Request) (int, string) {
		if r.URL.Path != "/API/API_GetUserProfile.php" || r.URL.Query().Get("u") != "player" {
			t.Fatal("unexpected profile request")
		}
		// Replay the two observed outcomes without sending credentials to a server.
		if r.UserAgent() != "RK-Gaming-Manager/6.7.0-qual.c2" {
			return http.StatusForbidden, ""
		}
		return http.StatusOK, string(body)
	})
	p, err := c.Profile(t.Context(), key, "player")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != 42 || p.User != "player" || p.ULID == "" || p.TotalPoints == nil || *p.TotalPoints != 120 ||
		p.TotalSoftcorePoints == nil || *p.TotalSoftcorePoints != 30 {
		t.Fatal("unexpected profile")
	}
}

func TestProfileFailures(t *testing.T) {
	for _, code := range []int{0, 200, 302, 401, 403, 429, 503} {
		c, key := fixture(t, func(r *http.Request) (int, string) { return code, r.URL.Query().Get("y") })
		_, err := c.Profile(t.Context(), key, "player")
		if err == nil || strings.Contains(err.Error(), key) {
			t.Fatal("unsafe or missing error")
		}
		if (code == 401 || code == 403) && !errors.Is(err, ErrAccount) {
			t.Fatal(err)
		}
		var status *HTTPError
		if code == 429 && (!errors.As(err, &status) || status.RetryAfter != 17*time.Second) {
			t.Fatal("retry delay lost")
		}
	}
}

func TestIndex(t *testing.T) {
	c, key := fixture(t, func(r *http.Request) (int, string) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/API/API_GetUserCompletionProgress.php":
			if q.Get("c") != "500" {
				t.Error("completion limit")
			}
			switch q.Get("o") {
			case "0":
				return 200, `{"Count":1,"Total":2,"Results":[{"GameID":1,"ConsoleID":2}]}`
			case "1":
				return 200, `{"Count":1,"Total":2,"Results":[{"GameID":2,"ConsoleID":2}]}`
			}
		case "/API/API_GetUserRecentlyPlayedGames.php":
			if q.Get("c") != "50" {
				t.Error("recent limit")
			}
			switch q.Get("o") {
			case "0":
				rows := make([]string, 50)
				for i := range rows {
					rows[i] = fmt.Sprintf(`{"GameID":%d,"ConsoleID":2,"LastPlayed":"2025-01-02 03:04:05"}`, i+2)
				}
				return 200, "[" + strings.Join(rows, ",") + "]"
			case "50":
				return 200, `[]`
			}
		}
		return 400, ""
	})
	games, err := c.Index(t.Context(), key, "player")
	if err != nil || len(games) != 51 || games[2].LastPlayed == nil || games[1].LastPlayed != nil {
		t.Fatal("page merge", err)
	}
}

func TestPartial(t *testing.T) {
	c, key := fixture(t, func(r *http.Request) (int, string) {
		if r.URL.Query().Get("g") != "" {
			return 200, `{"ID":1,"ConsoleID":1,"Title":"A","ConsoleName":"S","NumAchievements":1,"NumAwardedToUser":1,"NumAwardedToUserHardcore":0,"Achievements":{}}`
		}
		return 200, `{"Count":1,"Total":2,"Results":[{"GameID":1,"ConsoleID":1}]}`
	})
	if _, err := c.Index(t.Context(), key, "player"); !errors.Is(err, ErrPartial) {
		t.Fatal("repeated page")
	}
	if _, err := c.Game(t.Context(), key, "player", Summary{GameID: 1, ConsoleID: 1}); !errors.Is(err, ErrPartial) {
		t.Fatal("missing achievement")
	}
}

func TestHighestAwards(t *testing.T) {
	for _, kind := range []string{"mastered", "completed"} {
		hard, extra := 0, ""
		if kind == "mastered" {
			hard = 1
			extra = `,"DateEarnedHardcore":"2025-01-02 00:01:02"`
		}
		c, key := fixture(t, func(r *http.Request) (int, string) {
			return 200, fmt.Sprintf(`{"ID":1,"ConsoleID":2,"Title":"A","ConsoleName":"S","NumAchievements":1,
 "NumAwardedToUser":1,"NumAwardedToUserHardcore":%d,"HighestAwardKind":%q,"HighestAwardDate":"2025-01-02T00:01:02Z",
 "UserTotalPlaytime":0,"Achievements":{"10":{"ID":10,"Title":"Win","Points":50,"DateEarned":"2025-01-02 00:01:02"%s}}}`, hard, kind, extra)
		})
		g, err := c.Game(t.Context(), key, "player", Summary{GameID: 1, ConsoleID: 2})
		if err != nil || g.HighestAwardKind == nil || *g.HighestAwardKind != kind || g.HighestAwardDate == nil || g.UserTotalPlaytime == nil || *g.UserTotalPlaytime != 0 {
			t.Fatal(kind, err)
		}
	}
}
