package playstationstore

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/drzero42/nexorious/internal/services/playstationprogress"
)

type psnTrophySet struct {
	ID        string         `json:"npCommunicationId"`
	Service   string         `json:"npServiceName"`
	Name      string         `json:"trophyTitleName"`
	Platforms string         `json:"trophyTitlePlatform"`
	Percent   *int           `json:"progress"`
	Hidden    bool           `json:"hiddenFlag"`
	Defined   map[string]int `json:"definedTrophies"`
}

type psnGroup struct {
	ID   string `json:"trophyGroupId"`
	Name string `json:"trophyGroupName"`
}

type psnTrophyDefinition struct {
	ID       *int   `json:"trophyId"`
	Group    string `json:"trophyGroupId"`
	Category string `json:"trophyType"`
	Hidden   bool   `json:"trophyHidden"`
	Name     string `json:"trophyName"`
	Detail   string `json:"trophyDetail"`
	Icon     string `json:"trophyIconUrl"`
}

type psnTrophyEarning struct {
	ID         *int   `json:"trophyId"`
	Hidden     bool   `json:"trophyHidden"`
	Earned     *bool  `json:"earned"`
	Date       string `json:"earnedDateTime"`
	GlobalRate string `json:"trophyEarnedRate"`
	Rarity     *int   `json:"trophyRare"`
}

type trophyPage[T any] struct {
	Items   []T    `json:"trophies"`
	Version string `json:"trophySetVersion"`
	Next    *int   `json:"nextOffset"`
	Total   *int   `json:"totalItemCount"`
}

func collectTrophyPages[T any](ctx context.Context, c *Client, tokens *session, path, service string) ([]T, string, error) {
	var items []T
	var version string
	var total int
	for offset := 0; ; {
		values := url.Values{"npServiceName": {service}, "limit": {"100"}, "offset": {strconv.Itoa(offset)}}
		var page trophyPage[T]
		err := c.withSession(ctx, tokens, func(ctx context.Context, access string) error {
			return c.get(ctx, c.gamelistURL+path+"?"+values.Encode(), access, &page)
		})
		if err != nil {
			return nil, "", err
		}
		if page.Items == nil || page.Total == nil || *page.Total < 0 ||
			(offset != 0 && (version != page.Version || total != *page.Total)) {
			return nil, "", errors.New("incomplete PSN trophy page")
		}
		version, total = page.Version, *page.Total
		items = append(items, page.Items...)
		if page.Next == nil || *page.Next == 0 {
			if len(items) != total {
				return nil, "", errors.New("incomplete PSN trophy set")
			}
			return items, version, nil
		}
		if *page.Next != offset+len(page.Items) || *page.Next <= offset || *page.Next > 10000 {
			return nil, "", errors.New("invalid PSN trophy pagination")
		}
		offset = *page.Next
	}
}

// One unsupported or unknown title can invalidate a bulk lookup. Retry only
// these rejections individually, preserving discovered sets for other titles.
func (c *Client) lookupTrophySets(ctx context.Context, tokens *session, ids []string) (map[string][]psnTrophySet, error) {
	refs, err := c.requestTrophySets(ctx, tokens, ids)
	if !errors.Is(err, responseStatus(http.StatusNotFound)) && !errors.Is(err, responseStatus(http.StatusBadRequest)) {
		return refs, err
	}
	if len(ids) == 1 {
		return nil, err
	}
	refs = make(map[string][]psnTrophySet)
	var firstErr error
	for _, id := range ids {
		single, err := c.requestTrophySets(ctx, tokens, []string{id})
		switch {
		case err == nil:
			if sets, ok := single[id]; ok {
				refs[id] = sets
			}
		case errors.Is(err, ErrInvalidNPSSOToken), IsRateLimited(err), ctx.Err() != nil:
			return refs, err
		case firstErr == nil:
			firstErr = err
		}
	}
	return refs, firstErr
}

func (c *Client) requestTrophySets(ctx context.Context, tokens *session, ids []string) (map[string][]psnTrophySet, error) {
	var body struct {
		Titles []struct {
			ID   string         `json:"npTitleId"`
			Sets []psnTrophySet `json:"trophyTitles"`
		} `json:"titles"`
	}
	query := url.Values{"npTitleIds": {strings.Join(ids, ",")}}
	err := c.withSession(ctx, tokens, func(ctx context.Context, access string) error {
		return c.get(ctx, c.gamelistURL+"/api/trophy/v1/users/me/titles/trophyTitles?"+query.Encode(), access, &body)
	})
	if err != nil {
		return nil, err
	}
	if body.Titles == nil {
		return nil, errors.New("PSN title discovery response has no titles field")
	}
	result := make(map[string][]psnTrophySet, len(body.Titles))
	requested := make(map[string]bool, len(ids))
	for _, id := range ids {
		requested[id] = true
	}
	for _, title := range body.Titles {
		if _, exists := result[title.ID]; exists || !requested[title.ID] || title.Sets == nil {
			return nil, errors.New("PSN title discovery has invalid or duplicate identifiers")
		}
		result[title.ID] = title.Sets
	}
	if len(result) != len(requested) {
		return result, errors.New("PSN title discovery omitted requested titles")
	}
	return result, nil
}

func (c *Client) fetchTrophySet(ctx context.Context, tokens *session, set psnTrophySet, platform string) (playstationprogress.Set, error) {
	const base = "/api/trophy/v1"
	path := "/npCommunicationIds/" + url.PathEscape(set.ID) + "/trophyGroups"
	definitions, version, err := collectTrophyPages[psnTrophyDefinition](ctx, c, tokens, base+path+"/all/trophies", set.Service)
	if err != nil {
		return playstationprogress.Set{}, err
	}
	earnings, earningsVersion, err := collectTrophyPages[psnTrophyEarning](ctx, c, tokens, base+"/users/me"+path+"/all/trophies", set.Service)
	if err != nil {
		return playstationprogress.Set{}, err
	}
	if len(definitions) == 0 {
		return playstationprogress.Set{}, errors.New("PSN trophy definitions unavailable")
	}
	if version != "" && earningsVersion != "" && version != earningsVersion {
		return playstationprogress.Set{}, errors.New("PSN trophy set changed during sync")
	}
	var groups struct {
		Items    []psnGroup `json:"trophyGroups"`
		Version  string     `json:"trophySetVersion"`
		Platform string     `json:"trophyTitlePlatform"`
	}
	err = c.withSession(ctx, tokens, func(ctx context.Context, access string) error {
		return c.get(ctx, c.gamelistURL+base+path+"?npServiceName="+set.Service, access, &groups)
	})
	if err != nil {
		return playstationprogress.Set{}, err
	}
	if groups.Platform != "" && !hasTrophyPlatform(groups.Platform, platform) {
		return playstationprogress.Set{}, errors.New("PSN trophy group console differs from the owned title")
	}
	if len(groups.Items) == 0 || (version != "" && groups.Version != "" && version != groups.Version) {
		return playstationprogress.Set{}, errors.New("PSN trophy groups unavailable")
	}
	byID := make(map[int]psnTrophyEarning, len(earnings))
	for _, item := range earnings {
		// Sony's payload does not establish an earned state when the field is
		// absent. Reject the set so a partial response cannot relock trophies.
		if item.ID == nil || byID[*item.ID].ID != nil || item.Earned == nil || (item.Date != "" && !*item.Earned) {
			return playstationprogress.Set{}, errors.New("incomplete PSN trophy earning")
		}
		byID[*item.ID] = item
	}
	result := playstationprogress.Set{ID: set.ID, Name: set.Name, OfficialPercent: set.Percent,
		Groups: make([]playstationprogress.Group, 0, len(groups.Items)), Trophies: make([]playstationprogress.Trophy, 0, len(definitions))}
	if set.Percent != nil && (*set.Percent < 0 || *set.Percent > 100) {
		result.OfficialPercent = nil
	}
	groupIDs := make(map[string]bool, len(groups.Items))
	for _, group := range groups.Items {
		if group.ID == "" || groupIDs[group.ID] {
			return playstationprogress.Set{}, errors.New("invalid PSN trophy group")
		}
		result.Groups = append(result.Groups, playstationprogress.Group{ID: group.ID, Name: group.Name})
		groupIDs[group.ID] = true
	}
	counts := make(map[string]int)
	for _, def := range definitions {
		if def.ID == nil {
			return playstationprogress.Set{}, errors.New("missing PSN trophy id")
		}
		earning, ok := byID[*def.ID]
		if !ok {
			return playstationprogress.Set{}, errors.New("PSN trophy earning missing")
		}
		delete(byID, *def.ID)
		if def.Group == "" && len(groups.Items) == 1 {
			def.Group = groups.Items[0].ID
		}
		if !groupIDs[def.Group] {
			return playstationprogress.Set{}, errors.New("PSN trophy group missing")
		}
		trophy := playstationprogress.Trophy{ID: *def.ID, Group: def.Group, Category: def.Category,
			Hidden: def.Hidden || earning.Hidden, Earned: *earning.Earned}
		if !trophy.Hidden || trophy.Earned {
			trophy.Name, trophy.Description, trophy.Icon = def.Name, def.Detail, def.Icon
			trophy.Rarity = earning.Rarity
			if rate, err := strconv.ParseFloat(earning.GlobalRate, 64); err == nil && rate >= 0 && rate <= 100 {
				trophy.GlobalRate = &rate
			}
		}
		if trophy.Earned && earning.Date != "" {
			date, err := time.Parse(time.RFC3339, earning.Date)
			if err != nil {
				return playstationprogress.Set{}, errors.New("invalid PSN trophy earning date")
			}
			trophy.EarnedAt = &date
		}
		counts[trophy.Category]++
		result.Trophies = append(result.Trophies, trophy)
	}
	if len(byID) != 0 {
		return playstationprogress.Set{}, errors.New("PSN trophy definitions incomplete")
	}
	for _, grade := range []string{"bronze", "silver", "gold", "platinum"} {
		if expected, known := set.Defined[grade]; known && counts[grade] != expected {
			return playstationprogress.Set{}, errors.New("PSN trophy counts disagree with definitions")
		}
	}
	return result, nil
}

func (c *Client) trophySetsForGame(ctx context.Context, tokens *session, titleID, platform string, refs []psnTrophySet) ([]playstationprogress.Set, error) {
	platformName, service := "PS4", "trophy"
	if platform == "playstation-5" {
		platformName, service = "PS5", "trophy2"
	}
	// The title-specific response can omit trophyTitlePlatform. Require the
	// exact purchased CUSA/PPSA identity and matching service in that case.
	expectedPrefix := "CUSA"
	if platformName == "PS5" {
		expectedPrefix = "PPSA"
	}
	var result []playstationprogress.Set
	var visible []psnTrophySet
	seen := make(map[string]bool)
	for _, ref := range refs {
		if ref.ID == "" || ref.Service != service {
			continue
		}
		if ref.Platforms != "" {
			if !hasTrophyPlatform(ref.Platforms, platformName) {
				continue
			}
		} else if !strings.HasPrefix(titleID, expectedPrefix) {
			continue
		}
		if seen[ref.ID] {
			return nil, errors.New("duplicate PSN trophy set")
		}
		seen[ref.ID] = true
		if ref.Hidden {
			// Record only the explicit removal. Omitted sibling sets are kept.
			result = append(result, playstationprogress.Set{ID: ref.ID, Hidden: true})
		} else {
			visible = append(visible, ref)
		}
	}
	if len(seen) == 0 {
		return nil, errors.New("PSN trophy discovery returned no compatible set")
	}
	var firstErr error
	for _, ref := range visible {
		set, err := c.fetchTrophySet(ctx, tokens, ref, platformName)
		switch {
		case err == nil:
			result = append(result, set)
		case ctx.Err() != nil, errors.Is(err, ErrInvalidNPSSOToken), IsRateLimited(err):
			return result, err
		case firstErr == nil:
			firstErr = err
		}
	}
	return result, firstErr
}

func hasTrophyPlatform(platforms, expected string) bool {
	for _, name := range strings.Split(platforms, ",") {
		if strings.EqualFold(strings.TrimSpace(name), expected) {
			return true
		}
	}
	return false
}
