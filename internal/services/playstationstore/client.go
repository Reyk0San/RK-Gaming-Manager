package playstationstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/drzero42/nexorious/internal/services/playstationprogress"
)

// PSNAccountInfo is the psn-local type — does NOT import the api package.
type PSNAccountInfo struct {
	OnlineID  string
	AccountID string
}

// ErrInvalidNPSSOToken is returned when authentication with the NPSSO token fails.
var ErrInvalidNPSSOToken = errors.New("invalid npsso token")

// ErrPSNGraphQLSchemaChanged is returned when the GraphQL purchases endpoint
// response is missing data.purchasedTitlesRetrieve, indicating the persisted
// query hash is no longer valid and requires a code update.
var ErrPSNGraphQLSchemaChanged = errors.New("psn graphql schema changed")

type Client struct {
	httpClient      *http.Client
	authURL         string
	profileURL      string
	gamelistURL     string
	graphqlURL      string
	graphqlPageSize int
	limiter         *rate.Limiter
	handoffs        *sessionHandoffs
	scope           sessionScope
	// authFn overrides authentication; used in tests only.
	authFn func(ctx context.Context, npssoToken string) (string, error)
}

// NewClient creates a new PSN client with production defaults.
func NewClient() *Client {
	return &Client{
		// Credential-bearing requests bypass the logging/tracing transport.
		httpClient:      &http.Client{Timeout: 30 * time.Second},
		authURL:         "https://ca.account.sony.com/api/authz/v3/oauth",
		profileURL:      "https://us-prof.np.community.playstation.net/userProfile/v1/users/me/profile2?fields=onlineId,npId",
		gamelistURL:     "https://m.np.playstation.com",
		graphqlURL:      "https://web.np.playstation.com",
		graphqlPageSize: 200,
		// 5 req/sec, matching internal/services/steam/client.go.
		// docs/sync.md § PSN requires a conservative request delay
		// between pages; PSN has no published rate ceiling.
		limiter:  rate.NewLimiter(rate.Every(200*time.Millisecond), 1),
		handoffs: &sessionHandoffs{entries: make(map[sessionScope]sessionHandoff)},
	}
}

// GetAccountInfo authenticates with PSN using the given NPSSO token and returns
// account information for the authenticated user.
// Returns ErrInvalidNPSSOToken if authentication fails.
func (c *Client) GetAccountInfo(ctx context.Context, npssoToken string) (*PSNAccountInfo, error) {
	tokens, err := c.startSession(ctx, npssoToken)
	if err != nil {
		return nil, err
	}
	var body struct {
		Profile struct {
			OnlineID  string `json:"onlineId"`
			AccountID string `json:"npId"`
		} `json:"profile"`
	}
	if err := c.withSession(ctx, &tokens, func(ctx context.Context, access string) error {
		return c.get(ctx, c.profileURL, access, &body)
	}); err != nil {
		if errors.Is(err, ErrInvalidNPSSOToken) {
			return nil, err
		}
		// Sony can restrict profile visibility on an otherwise valid login.
		return &PSNAccountInfo{}, nil
	}
	return &PSNAccountInfo{OnlineID: body.Profile.OnlineID, AccountID: body.Profile.AccountID}, nil
}

type playHistoryResponse struct {
	Titles []struct {
		TitleID      string `json:"titleId"`
		Name         string `json:"name"`
		Category     string `json:"category"`
		Service      string `json:"service"`
		PlayDuration string `json:"playDuration"`
	} `json:"titles"`
	NextOffset     int `json:"nextOffset"`
	TotalItemCount int `json:"totalItemCount"`
}

func (c *Client) fetchPlayHistory(ctx context.Context, accessToken string) (map[string]ExternalGameEntry, error) {
	const limit = 200
	result := make(map[string]ExternalGameEntry)

	for offset := 0; ; offset += limit {
		u := fmt.Sprintf(
			"%s/api/gamelist/v2/users/me/titles?categories=ps4_game,ps5_native_game&limit=%d&offset=%d",
			c.gamelistURL, limit, offset,
		)
		var body playHistoryResponse
		if err := c.get(ctx, u, accessToken, &body); err != nil {
			return nil, fmt.Errorf("psn: gamelist: %w", err)
		}

		if body.Titles == nil {
			return nil, errors.New("PSN play history missing titles")
		}
		for _, t := range body.Titles {
			var rawPlatform string
			switch t.Category {
			case "ps4_game":
				rawPlatform = "playstation-4"
			case "ps5_native_game":
				rawPlatform = "playstation-5"
			default:
				continue
			}

			// Play history contributes playtime only; ownership / subscription
			// classification comes entirely from the owned endpoint (issue #753).
			result[t.TitleID] = ExternalGameEntry{
				ExternalID:      t.TitleID,
				Title:           t.Name,
				Platforms:       []string{rawPlatform},
				PlaytimeHours:   parseDurationFractionalHours(t.PlayDuration),
				PlaytimeSeconds: parseDurationSeconds(t.PlayDuration),
			}
		}

		slog.DebugContext(ctx, "psn: play history page fetched",
			"offset", offset, "page_count", len(body.Titles), "total", body.TotalItemCount, "running_total", len(result))

		if offset+limit >= body.TotalItemCount {
			break
		}
	}

	return result, nil
}

type purchasedGamesResponse struct {
	Errors []json.RawMessage `json:"errors"`
	Data   struct {
		PurchasedTitlesRetrieve *struct {
			Games []struct {
				TitleID             string `json:"titleId"`
				Name                string `json:"name"`
				Platform            string `json:"platform"`
				SubscriptionService string `json:"subscriptionService"`
			} `json:"games"`
		} `json:"purchasedTitlesRetrieve"`
	} `json:"data"`
}

const graphqlHash = "827a423f6a8ddca4107ac01395af2ec0eafd8396fc7fa204aaf9b7ed2eefa168"

func (c *Client) fetchPurchasedGames(ctx context.Context, accessToken string) (map[string]ExternalGameEntry, error) {
	size := c.graphqlPageSize
	result := make(map[string]ExternalGameEntry)

	for start := 0; ; start += size {
		variables := fmt.Sprintf(`{"platform":["ps4","ps5"],"size":%d,"start":%d,"sortBy":"ACTIVE_DATE","sortDirection":"desc"}`, size, start)
		extensions := fmt.Sprintf(`{"persistedQuery":{"version":1,"sha256Hash":"%s"}}`, graphqlHash)

		u := fmt.Sprintf(
			"%s/api/graphql/v1/op?operationName=getPurchasedGameList&variables=%s&extensions=%s",
			c.graphqlURL,
			url.QueryEscape(variables),
			url.QueryEscape(extensions),
		)
		var body purchasedGamesResponse
		if err := c.get(ctx, u, accessToken, &body); err != nil {
			return nil, fmt.Errorf("psn: graphql: %w", err)
		}

		if len(body.Errors) > 0 || body.Data.PurchasedTitlesRetrieve == nil || body.Data.PurchasedTitlesRetrieve.Games == nil {
			return nil, ErrPSNGraphQLSchemaChanged
		}

		games := body.Data.PurchasedTitlesRetrieve.Games
		for _, g := range games {
			var rawPlatform string
			switch g.Platform {
			case "PS4":
				rawPlatform = "playstation-4"
			case "PS5":
				rawPlatform = "playstation-5"
			default:
				continue
			}

			isSub := g.SubscriptionService == "PS_PLUS"
			ownership := "owned"
			if isSub {
				ownership = "subscription"
			}

			result[g.TitleID] = ExternalGameEntry{
				ExternalID:      g.TitleID,
				Title:           g.Name,
				Platforms:       []string{rawPlatform},
				PlaytimeHours:   0,
				OwnershipStatus: ownership,
				IsSubscription:  isSub,
			}
		}

		slog.DebugContext(ctx, "psn: purchased games page fetched",
			"start", start, "page_count", len(games), "running_total", len(result))

		if len(games) < size {
			break
		}
	}

	return result, nil
}

// ExternalGameEntry is a normalised game entry from PSN.
type ExternalGameEntry struct {
	ExternalID      string
	Title           string
	Platforms       []string // single element per entry; PSN creates one ExternalGame per title ID
	PlaytimeHours   float64
	PlaytimeSeconds *int64
	Progress        *playstationprogress.Snapshot
	OwnershipStatus string
	IsSubscription  bool
}

// applyPlaytimeToOwned returns the user's library using the owned (purchased)
// endpoint as the single source of truth. Library membership and ownership /
// subscription classification come entirely from owned. Play history is
// consulted only to enrich playtime for titles already in the owned set; any
// play-history entry whose title is not owned is ignored entirely (no playtime,
// no classification, not added). Owned titles without a history result have no measured playtime.
func applyPlaytimeToOwned(owned, played map[string]ExternalGameEntry) []ExternalGameEntry {
	all := make([]ExternalGameEntry, 0, len(owned))
	for id, e := range owned {
		if p, ok := played[id]; ok {
			if len(e.Platforms) == 1 && len(p.Platforms) == 1 && e.Platforms[0] != p.Platforms[0] {
				all = append(all, e)
				continue
			}
			e.PlaytimeHours = p.PlaytimeHours
			e.PlaytimeSeconds = p.PlaytimeSeconds
		}
		all = append(all, e)
	}
	return all
}

type conceptSummary struct {
	ID json.Number `json:"id"`
}

func (c *Client) ResolveConceptID(ctx context.Context, accessToken, titleID string) (string, error) {
	endpoint := fmt.Sprintf("%s/api/catalog/v2/titles/%s/concepts", c.gamelistURL, url.PathEscape(titleID))
	var concepts []conceptSummary
	if err := c.get(ctx, endpoint, accessToken, &concepts); err != nil {
		if errors.Is(err, responseStatus(http.StatusNotFound)) {
			return "", nil
		}
		return "", fmt.Errorf("psn: concepts: %w", err)
	}
	if len(concepts) == 0 {
		return "", nil
	}
	if id := concepts[0].ID.String(); id != "" {
		return id, nil
	}
	return "", errors.New("psn: concepts response missing id")
}

// GetLibrary fetches the user's PSN game library. The owned/purchased endpoint
// (GraphQL) is the single source of truth for library membership and ownership /
// subscription classification; play history (gamelist/v2) is used only to enrich
// playtime for titles already owned. Played-but-not-owned titles are dropped.
// onBatch is called for each page of batchSize entries and may return an error to abort.
func (c *Client) GetLibrary(ctx context.Context, npssoToken string, batchSize int, onBatch func([]ExternalGameEntry) error) error {
	if batchSize <= 0 {
		return errors.New("invalid PSN batch size")
	}
	observedAt := time.Now().UTC()
	tokens, err := c.startSession(ctx, npssoToken)
	if err != nil {
		return err
	}

	var issues SyncIssues
	var purchased, played map[string]ExternalGameEntry
	if err := c.withSession(ctx, &tokens, func(ctx context.Context, access string) error {
		purchased, err = c.fetchPurchasedGames(ctx, access)
		return err
	}); err != nil {
		return err
	}
	if err := c.withSession(ctx, &tokens, func(ctx context.Context, access string) error {
		played, err = c.fetchPlayHistory(ctx, access)
		return err
	}); err != nil {
		if ctx.Err() != nil || errors.Is(err, ErrInvalidNPSSOToken) {
			return err
		}
		// Ownership remains usable when history is unavailable.
		issues.Playtime = true
		issues.RateLimited = IsRateLimited(err)
		slog.WarnContext(ctx, "PSN play history unavailable", "error", err)
	}

	// ── Owned set is authoritative; play history only enriches playtime ───
	all := applyPlaytimeToOwned(purchased, played)
	slog.DebugContext(ctx, "psn: library fetch complete", "total_titles", len(all))

	// Only exact purchased title IDs are used for trophy lookup. A played or
	// trophy-bearing title is never itself evidence of ownership.
	slices.SortFunc(all, func(a, b ExternalGameEntry) int { return strings.Compare(a.ExternalID, b.ExternalID) })
	trophiesLimited := issues.RateLimited
	issues.Trophies = trophiesLimited && len(all) > 0
	for i := 0; i < len(all); i += batchSize {
		batch := all[i:min(i+batchSize, len(all))]
		for j := 0; j < len(batch); j += 5 {
			chunk := batch[j:min(j+5, len(batch))]
			ids := make([]string, 0, len(chunk))
			for _, entry := range chunk {
				ids = append(ids, entry.ExternalID)
			}
			var refs map[string][]psnTrophySet
			if len(ids) != 0 && !trophiesLimited {
				refs, err = c.lookupTrophySets(ctx, &tokens, ids)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if errors.Is(err, ErrInvalidNPSSOToken) {
					return err
				}
				if err != nil {
					trophiesLimited = IsRateLimited(err)
					issues.RateLimited = issues.RateLimited || trophiesLimited
					issues.Trophies = true
					slog.WarnContext(ctx, "PSN trophy title lookup incomplete", "error", err)
				}
			}
			for k := range chunk {
				entry := &chunk[k]
				snapshot := &playstationprogress.Snapshot{PlaytimeSeconds: entry.PlaytimeSeconds}
				if entry.PlaytimeSeconds != nil {
					snapshot.PlaytimeAt = &observedAt
				}
				if !trophiesLimited && len(refs[entry.ExternalID]) > 0 {
					sets, err := c.trophySetsForGame(ctx, &tokens, entry.ExternalID, entry.Platforms[0], refs[entry.ExternalID])
					if ctx.Err() != nil {
						return ctx.Err()
					}
					if errors.Is(err, ErrInvalidNPSSOToken) {
						return err
					}
					if err != nil {
						trophiesLimited = IsRateLimited(err)
						issues.RateLimited = issues.RateLimited || trophiesLimited
						issues.Trophies = true
						slog.WarnContext(ctx, "PSN trophy snapshot incomplete", "error", err)
					}
					if sets != nil {
						snapshot.Sets, snapshot.TrophiesAt = sets, &observedAt
					}
				}
				entry.Progress = snapshot
			}
		}
		if err := onBatch(batch); err != nil {
			return err
		}
	}
	if !issues.RateLimited {
		c.offerConceptSession(tokens)
	}
	if issues.Playtime || issues.Trophies {
		return &issues
	}
	return nil
}
