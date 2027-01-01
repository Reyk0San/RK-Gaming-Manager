// Package romm reads the RomM 5.5 API. Only retain fields used by RK.
package romm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	ErrConfig    = errors.New("invalid RomM configuration")
	ErrPartial   = errors.New("incomplete RomM response")
	ErrTransport = errors.New("RomM unreachable")
)

type HTTPError int

func (e HTTPError) Error() string { return fmt.Sprintf("RomM HTTP %d", int(e)) }

type Client struct {
	base, token string
	http        *http.Client
}

// base is supplied by the administrator, never by a sync request.
func ValidBase(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	return true
}

func New(base, token string) (*Client, error) {
	if !ValidBase(base) || !strings.HasPrefix(token, "rmm_") || len(token) <= 4 || strings.ContainsAny(token, " \r\n\t") {
		return nil, ErrConfig
	}
	return &Client{base: strings.TrimRight(base, "/") + "/api", token: token, http: &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return ErrConfig
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.http.Do(req) // #nosec G704 -- fixed API paths on the administrator-configured server; redirects disabled.
	if err != nil {
		return ErrTransport
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			return ErrPartial
		}
		return HTTPError(res.StatusCode)
	}
	const maxPage = 32 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxPage+1))
	if err != nil || len(data) > maxPage || json.Unmarshal(data, out) != nil {
		return ErrPartial
	}
	return nil
}

func (c *Client) Identity(ctx context.Context) (int, error) {
	var me struct{ ID int }
	if err := c.get(ctx, "/users/me", &me); err != nil {
		return 0, err
	}
	if me.ID <= 0 {
		return 0, ErrPartial
	}
	return me.ID, nil
}

type Platform struct {
	ID   int
	Slug string
	IGDB int `json:"igdb_id"`
	RA   int `json:"ra_id"`
}
type ROM struct {
	ID                 int
	Platform           int `json:"platform_id"`
	Name               string
	File               string `json:"fs_name"`
	IGDB               int    `json:"igdb_id"`
	RA                 int    `json:"ra_id"`
	Hash               string `json:"ra_hash"`
	Regions, Languages []string
	Revision, Version  string
	User               *Progress `json:"rom_user"`
}
type Progress struct {
	UserID int `json:"user_id"`
	ROMID  int `json:"rom_id"`
	// nil = omitted, "null" = explicit null. RomM uses completion 0 for unset.
	LastPlayed json.RawMessage `json:"last_played,omitempty"`
	Completion json.RawMessage `json:"completion,omitempty"`
	Status     json.RawMessage `json:"status,omitempty"`
}
type Collection struct {
	ID    int
	Name  string
	Owner int   `json:"user_id"`
	ROMs  []int `json:"rom_ids"`
}
type Session struct {
	ID           int
	UserID       int             `json:"user_id"`
	ROM          *int            `json:"rom_id"`
	Device       *string         `json:"device_id"`
	Start        time.Time       `json:"start_time"`
	End          time.Time       `json:"end_time"`
	Duration     json.RawMessage `json:"duration_ms"`
	Milliseconds int64           `json:"-"`
	Updated      time.Time       `json:"updated_at"`
}

// RomM 5.5.2 can serialize session timestamps without an offset. Its
// play_sessions_handler and utils.datetime.to_utc interpret these as UTC.
type sessionTimestamp time.Time

func (t *sessionTimestamp) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		parsed, err = time.ParseInLocation("2006-01-02T15:04:05", value, time.UTC)
		if err != nil {
			return ErrPartial
		}
	}
	*t = sessionTimestamp(parsed)
	return nil
}

func (s *Session) UnmarshalJSON(data []byte) error {
	type fields Session
	return json.Unmarshal(data, &struct {
		*fields
		Start   *sessionTimestamp `json:"start_time"`
		End     *sessionTimestamp `json:"end_time"`
		Updated *sessionTimestamp `json:"updated_at"`
	}{
		fields:  (*fields)(s),
		Start:   (*sessionTimestamp)(&s.Start),
		End:     (*sessionTimestamp)(&s.End),
		Updated: (*sessionTimestamp)(&s.Updated),
	})
}

type Snapshot struct {
	Platforms         []Platform
	ROMs              []ROM
	Collections       []Collection
	Sessions          []Session
	SessionsAvailable bool
}

const pageSize = 250

func (c *Client) Read(ctx context.Context, account int) (Snapshot, error) {
	var s Snapshot
	id, err := c.Identity(ctx)
	if err != nil {
		return s, err
	}
	if id != account {
		return s, ErrConfig
	}
	if err = c.get(ctx, "/platforms", &s.Platforms); err != nil {
		return s, err
	}
	if s.Platforms == nil {
		return s, ErrPartial
	}
	platforms := make(map[int]bool)
	for _, p := range s.Platforms {
		if p.ID <= 0 || p.Slug == "" || platforms[p.ID] {
			return s, ErrPartial
		}
		platforms[p.ID] = true
	}
	if err = c.readROMs(ctx, &s, account); err != nil {
		return Snapshot{}, err
	}
	for _, r := range s.ROMs {
		if !platforms[r.Platform] {
			return Snapshot{}, ErrPartial
		}
	}
	if err = c.get(ctx, "/collections", &s.Collections); err != nil {
		return Snapshot{}, err
	}
	if s.Collections == nil {
		return Snapshot{}, ErrPartial
	}
	for _, v := range s.Collections {
		if v.ID <= 0 || v.ROMs == nil || v.Owner <= 0 {
			return Snapshot{}, ErrPartial
		}
	}
	err = c.readSessions(ctx, &s, account)
	if errors.Is(err, HTTPError(403)) || errors.Is(err, HTTPError(404)) {
		s.Sessions = nil
		return s, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	s.SessionsAvailable = true
	return s, nil
}

func (c *Client) readROMs(ctx context.Context, s *Snapshot, account int) error {
	seen := map[int]bool{}
	total := -1
	for {
		var page struct {
			Items         []ROM
			Total, Offset *int
		}
		path := fmt.Sprintf("/roms?group_by_meta_id=false&with_char_index=false&with_rom_id_index=false&with_provider_metadata=false&with_total=true&limit=%d&offset=%d", pageSize, len(s.ROMs))
		if err := c.get(ctx, path, &page); err != nil {
			return err
		}
		if page.Items == nil || page.Total == nil || page.Offset == nil || *page.Offset != len(s.ROMs) || (total >= 0 && total != *page.Total) {
			return ErrPartial
		}
		total = *page.Total
		for _, r := range page.Items {
			if r.ID <= 0 || seen[r.ID] || r.Platform <= 0 || (r.Name == "" && r.File == "") {
				return ErrPartial
			}
			seen[r.ID] = true
			if u := r.User; u != nil {
				if u.UserID == -1 && u.ROMID == -1 {
					r.User = nil
				} else if u.UserID != account || u.ROMID != r.ID {
					return ErrPartial
				}
			}
			s.ROMs = append(s.ROMs, r)
		}
		if len(s.ROMs) == total {
			return nil
		}
		if len(page.Items) == 0 || len(s.ROMs) > total {
			return ErrPartial
		}
	}
}

func (c *Client) readSessions(ctx context.Context, s *Snapshot, account int) error {
	seen := map[int]bool{}
	for {
		var page []Session
		path := fmt.Sprintf("/play-sessions?limit=%d&offset=%d", pageSize, len(s.Sessions))
		if err := c.get(ctx, path, &page); err != nil {
			return err
		}
		if page == nil {
			return ErrPartial
		}
		for i := range page {
			v := &page[i]
			if v.ID <= 0 || seen[v.ID] || v.UserID != account || v.Start.IsZero() || !v.End.After(v.Start) || v.Updated.IsZero() {
				return ErrPartial
			}
			// A measured zero is valid. Missing and null both violate the
			// required RomM field, so neither may replace a known duration.
			if v.Duration == nil {
				return fmt.Errorf("%w: duration_ms omitted", ErrPartial)
			}
			if string(v.Duration) == "null" {
				return fmt.Errorf("%w: duration_ms null", ErrPartial)
			}
			if json.Unmarshal(v.Duration, &v.Milliseconds) != nil || v.Milliseconds < 0 {
				return ErrPartial
			}
			seen[v.ID] = true
		}
		s.Sessions = append(s.Sessions, page...)
		if len(page) < pageSize {
			return nil
		}
	}
}
