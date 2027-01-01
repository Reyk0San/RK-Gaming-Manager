// Package retroachievements reads the public RetroAchievements Web API v1.
package retroachievements

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/drzero42/nexorious/internal/ratelimit"
)

const Origin = "https://retroachievements.org"

var (
	ErrAccount = errors.New("invalid RetroAchievements credentials or account")
	ErrPartial = errors.New("incomplete RetroAchievements response")
	ErrNetwork = errors.New("RetroAchievements unavailable")
)

type HTTPError struct {
	Status     int
	RetryAfter time.Duration
}

func (e *HTTPError) Error() string { return fmt.Sprintf("RetroAchievements HTTP %d", e.Status) }

type Client struct {
	limit     ratelimit.Limiter
	http      *http.Client
	userAgent string
}

func New(limit ratelimit.Limiter, transport http.RoundTripper, version string) *Client {
	return &Client{limit: limit, userAgent: "RK-Gaming-Manager/" + version, http: &http.Client{
		Timeout: 25 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func retryAfter(value string) time.Duration {
	if n, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(n) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return max(0, time.Until(date))
	}
	return 0
}

// Web API keys travel in the query. Never return the URL, response text,
// transport error or a request with the secret to the caller.
func (c *Client) get(ctx context.Context, key, method string, q url.Values, out any) error {
	if strings.TrimSpace(key) == "" {
		return ErrAccount
	}
	if err := c.limit.Wait(ctx); err != nil {
		return ErrNetwork
	}
	q.Set("y", key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Origin+"/API/API_Get"+method+".php?"+q.Encode(), nil)
	if err != nil {
		return ErrAccount
	}
	req.Header.Set("User-Agent", c.userAgent)
	res, err := c.http.Do(req) // #nosec G704 -- fixed HTTPS origin and internal endpoint names; no redirects.
	if err != nil {
		return ErrNetwork
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 401, 403:
		return ErrAccount
	case 200:
	default:
		return &HTTPError{Status: res.StatusCode, RetryAfter: retryAfter(res.Header.Get("Retry-After"))}
	}
	const bound = 16 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, bound+1))
	if err != nil || len(body) > bound || json.Unmarshal(body, out) != nil {
		return ErrPartial
	}
	return nil
}

type Profile struct {
	ID                               int64
	ULID, User                       string
	TotalPoints, TotalSoftcorePoints *int64
}

func (c *Client) Profile(ctx context.Context, key, user string) (Profile, error) {
	var p Profile
	if strings.TrimSpace(user) == "" || len(user) > 100 {
		return p, ErrAccount
	}
	err := c.get(ctx, key, "UserProfile", url.Values{"u": {user}}, &p)
	if err != nil {
		return p, err
	}
	if p.ID <= 0 || p.ULID == "" || p.User == "" || (!strings.EqualFold(p.ULID, user) && !strings.EqualFold(p.User, user)) {
		return Profile{}, ErrAccount
	}
	return p, nil
}

// Timestamp accepts the two formats returned by RAWeb. Legacy dates are UTC.
type Timestamp struct{ time.Time }

func (t *Timestamp) UnmarshalJSON(data []byte) error {
	var value string
	if json.Unmarshal(data, &value) != nil {
		return ErrPartial
	}
	instant, err := time.Parse(time.RFC3339, value)
	if err != nil {
		instant, err = time.Parse(time.DateTime, value)
	}
	if err != nil || instant.IsZero() {
		return ErrPartial
	}
	t.Time = instant.UTC()
	return nil
}

type Summary struct {
	GameID, ConsoleID                                   int
	MaxPossible, NumAwarded, NumAwardedHardcore         *int
	HighestAwardKind                                    *string
	MostRecentAwardedDate, HighestAwardDate, LastPlayed *Timestamp
}
type page struct {
	Total, Count *int
	Results      []Summary
}

func (c *Client) Index(ctx context.Context, key, ulid string) (map[int]Summary, error) {
	games := make(map[int]Summary)
	q := url.Values{"u": {ulid}, "c": {"500"}}
	total := -1
	for {
		q.Set("o", strconv.Itoa(len(games)))
		var p page
		if err := c.get(ctx, key, "UserCompletionProgress", q, &p); err != nil {
			return nil, err
		}
		if p.Total == nil || p.Count == nil || p.Results == nil || *p.Count != len(p.Results) || (total >= 0 && total != *p.Total) {
			return nil, ErrPartial
		}
		total = *p.Total
		for _, g := range p.Results {
			if g.GameID <= 0 || g.ConsoleID <= 0 || games[g.GameID].GameID != 0 {
				return nil, ErrPartial
			}
			games[g.GameID] = g
		}
		if len(games) == total {
			break
		}
		if *p.Count == 0 || len(games) > total {
			return nil, ErrPartial
		}
	}
	// Played games with no unlocks can be absent from completion progress.
	q.Set("c", "50")
	seen := map[int]bool{}
	for {
		q.Set("o", strconv.Itoa(len(seen)))
		var rows []Summary
		if err := c.get(ctx, key, "UserRecentlyPlayedGames", q, &rows); err != nil {
			return nil, err
		}
		if rows == nil {
			return nil, ErrPartial
		}
		for _, r := range rows {
			g, ok := games[r.GameID]
			if r.GameID <= 0 || r.ConsoleID <= 0 || seen[r.GameID] || (ok && g.ConsoleID != r.ConsoleID) {
				return nil, ErrPartial
			}
			if !ok {
				g = r
			}
			g.LastPlayed = r.LastPlayed
			games[r.GameID] = g
			seen[r.GameID] = true
		}
		if len(rows) < 50 {
			return games, nil
		}
	}
}

type Achievement struct {
	ID                             int
	Title, Description, BadgeName  string
	Points                         *int
	DateEarned, DateEarnedHardcore *Timestamp
}

type Game struct {
	PlaytimeState                                               string `json:"-"`
	ParentGameID                                                *int
	ID, ConsoleID                                               int
	Title, ConsoleName, ImageIcon                               string
	NumAchievements, NumAwardedToUser, NumAwardedToUserHardcore *int
	UserCompletion, UserCompletionHardcore                      *string
	UserTotalPlaytime                                           *int64
	HighestAwardKind                                            *string
	HighestAwardDate                                            *Timestamp
	Achievements                                                map[string]Achievement
}

func (g *Game) UnmarshalJSON(data []byte) error {
	type fields Game
	var response struct {
		fields
		Duration json.RawMessage `json:"UserTotalPlaytime"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return ErrPartial
	}
	*g = Game(response.fields)
	switch string(response.Duration) {
	case "":
		g.PlaytimeState = "absent"
	case "null":
		g.PlaytimeState = "null"
	default:
		if json.Unmarshal(response.Duration, &g.UserTotalPlaytime) != nil {
			return ErrPartial
		}
		g.PlaytimeState = "reported"
		if *g.UserTotalPlaytime == 0 {
			g.PlaytimeState = "zero"
		}
	}
	return nil
}

func (c *Client) Game(ctx context.Context, key, ulid string, summary Summary) (Game, error) {
	var g Game
	q := url.Values{"u": {ulid}, "g": {strconv.Itoa(summary.GameID)}, "a": {"1"}}
	if err := c.get(ctx, key, "GameInfoAndUserProgress", q, &g); err != nil {
		return g, err
	}
	if g.ID != summary.GameID || g.ConsoleID != summary.ConsoleID || g.Title == "" || g.ConsoleName == "" ||
		g.NumAchievements == nil || g.NumAwardedToUser == nil || g.NumAwardedToUserHardcore == nil ||
		g.Achievements == nil || len(g.Achievements) != *g.NumAchievements || (g.UserTotalPlaytime != nil && *g.UserTotalPlaytime < 0) {
		return Game{}, ErrPartial
	}
	earned, hard := 0, 0
	for id, a := range g.Achievements {
		if a.ID <= 0 || strconv.Itoa(a.ID) != id || a.Title == "" || a.Points == nil || *a.Points < 0 {
			return Game{}, ErrPartial
		}
		if a.DateEarned != nil || a.DateEarnedHardcore != nil {
			earned++
		}
		if a.DateEarnedHardcore != nil {
			hard++
		}
	}
	if earned != *g.NumAwardedToUser || hard != *g.NumAwardedToUserHardcore {
		return Game{}, ErrPartial
	}
	// A stale detail response must not be cached under a newer summary.
	if (summary.NumAwarded != nil && *summary.NumAwarded > earned) ||
		(summary.NumAwardedHardcore != nil && *summary.NumAwardedHardcore > hard) {
		return Game{}, ErrPartial
	}
	return g, nil
}

func (c *Client) Hashes(ctx context.Context, key string, game int) ([]string, error) {
	var data struct{ Results []struct{ MD5 string } }
	if err := c.get(ctx, key, "GameHashes", url.Values{"i": {strconv.Itoa(game)}}, &data); err != nil {
		return nil, err
	}
	if data.Results == nil {
		return nil, ErrPartial
	}
	var hashes []string
	for _, v := range data.Results {
		if v.MD5 == "" {
			return nil, ErrPartial
		}
		hashes = append(hashes, strings.ToLower(v.MD5))
	}
	return hashes, nil
}
