package xboxnetwork

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// All authenticated URLs are built from fixed origins and validated identifiers.
// A continuation is an opaque query value and can never select an origin.
type probes struct {
	ctx     context.Context
	client  *http.Client
	report  Report
	auth    string
	stopped bool
}

func (p *probes) get(name, endpoint, version string, dst any) bool {
	if p.stopped || p.ctx.Err() != nil {
		return false
	}
	headers := http.Header{}
	if version != "" {
		headers.Set("Authorization", p.auth)
		headers.Set("x-xbl-contract-version", version)
	}
	code, err := request(p.ctx, p.client, "GET", endpoint, "", nil, headers, dst)
	if err != nil {
		p.report.failure(name, code, err)
		p.stopped = code == 401 || code == 429
		return false
	}
	return true
}

type page struct {
	Titles       []json.RawMessage
	Achievements []json.RawMessage
	PagingInfo   struct {
		ContinuationToken string
		TotalRecords      *int
	}
}

func (p *probes) pages(name, pagination, endpoint string, query url.Values, achievements bool) ([]json.RawMessage, bool) {
	var rows []json.RawMessage
	seen := map[string]bool{}
	for n := 1; n <= 3; n++ {
		var data page
		if !p.get(name, endpoint+"?"+query.Encode(), "2", &data) {
			return rows, false
		}
		entries := data.Titles
		if achievements {
			entries = data.Achievements
		}
		if entries == nil {
			p.report.record(name, 200, "ERROR", "list missing")
			return rows, false
		}
		rows = append(rows, entries...)
		next := data.PagingInfo.ContinuationToken
		if next == "" {
			incomplete := data.PagingInfo.TotalRecords != nil && *data.PagingInfo.TotalRecords != len(rows)
			if name == "history" && len(entries) >= 25 && data.PagingInfo.TotalRecords == nil {
				incomplete = true
			}
			if incomplete {
				p.report.record(name, 200, "PARTIAL", "coverage unknown")
			} else {
				p.report.record(name, 200, "PASS", "valid list returned")
			}
			if pagination != "" {
				switch {
				case incomplete:
					p.report.record(pagination, 200, "PARTIAL", "coverage unknown")
				case n > 1:
					p.report.record(pagination, 200, "PASS", "followed continuation")
				default:
					p.report.record(pagination, 200, "NOT TESTED", "no continuation offered")
				}
			}
			return rows, !incomplete
		}
		if seen[next] || len(next) > 4096 || n == 3 {
			p.report.record(name, 200, "PARTIAL", "continuation limit or repeated cursor")
			if pagination != "" {
				p.report.record(pagination, 200, "PARTIAL", "continuation incomplete")
			}
			return rows, false
		}
		seen[next] = true
		query.Set("continuationToken", next)
	}
	return rows, false
}

type title struct {
	TitleID         string
	ServiceConfigID string
	Devices         []string
	Type            string
	ProductID       string
	Detail          struct{ Availabilities []struct{ ProductID string } }
}

func probeTitles(ctx context.Context, client *http.Client, r Report, xuid, auth string) {
	p := probes{ctx: ctx, client: client, report: r, auth: auth}
	user := "/users/xuid(" + xuid + ")/"
	history, _ := p.pages("history", "history_pagination", "https://titlehub.xboxlive.com"+user+"titles/titlehistory/decoration/detail,scid", url.Values{"maxItems": {"25"}}, false)
	counts := map[string]int{"rows": len(history)}
	var candidates []title
	var product string
	for _, row := range history {
		var t title
		if json.Unmarshal(row, &t) != nil || !numericClaim.MatchString(t.TitleID) {
			r.record("history", 200, "PARTIAL", "invalid title identity")
			continue
		}
		counts["title_ids"]++
		if !strings.EqualFold(t.Type, "game") {
			continue
		}
		counts["games"]++
		for _, device := range t.Devices {
			switch device {
			case "XboxOne", "XboxSeries", "Xbox360", "Win32", "WindowsOneCore":
				counts["device_"+device]++
			}
		}
		if len(t.Devices) > 0 {
			counts["with_devices"]++
		}
		if clientIDPattern.MatchString(t.ServiceConfigID) {
			counts["with_scid"]++
			candidates = append(candidates, t)
		}
		if !productID.MatchString(t.ProductID) {
			for _, a := range t.Detail.Availabilities {
				if productID.MatchString(a.ProductID) {
					t.ProductID = a.ProductID
					break
				}
			}
		}
		if productID.MatchString(t.ProductID) {
			product = t.ProductID
			counts["with_product_id"]++
		}
	}
	result := r["history"]
	if result.HTTP == 200 {
		result.Counts = counts
		for feature, key := range map[string]string{"title_ids": "title_ids", "product_ids": "with_product_id", "scids": "with_scid", "platforms": "with_devices"} {
			recordPresence(r, feature, counts[key], len(history))
		}
	}
	r["history"] = result
	base := "https://achievements.xboxlive.com" + user
	titles, _ := p.pages("achievement_titles", "", base+"history/titles", url.Values{}, false)
	result = r["achievement_titles"]
	if result.HTTP == 200 {
		result.Counts = map[string]int{"rows": len(titles)}
	}
	r["achievement_titles"] = result
	var titleID string
	for _, row := range titles {
		var t struct{ TitleID json.Number }
		if json.Unmarshal(row, &t) == nil && numericClaim.MatchString(t.TitleID.String()) {
			titleID = t.TitleID.String()
			break
		}
	}
	if len(titles) > 0 && titleID == "" && result.HTTP == 200 {
		r.record("achievement_titles", 200, "PARTIAL", "no usable title IDs")
	}
	if titleID == "" && len(candidates) > 0 {
		titleID = candidates[0].TitleID
	}
	if titleID != "" {
		rows, complete := p.pages("achievements", "achievement_pagination", base+"achievements", url.Values{"titleId": {titleID}, "maxItems": {"25"}}, true)
		if len(rows) > 0 {
			summarizeAchievements(r, rows, titleID, complete)
		}
	}
	seen := map[string]bool{}
	for _, t := range candidates {
		if seen[t.ServiceConfigID] {
			continue
		}
		seen[t.ServiceConfigID] = true
		p.minutes("statistics_"+strconv.Itoa(len(seen)), xuid, t.ServiceConfigID)
		if len(seen) == 2 {
			break
		}
	}
	if product != "" {
		if _, ok := StoreURL(product); ok {
			r.record("store_link", 0, "PASS", "valid Product ID resolved locally")
		}
		var catalog struct{ Products []struct{ ProductID string } }
		endpoint := "https://displaycatalog.mp.microsoft.com/v7.0/products?bigIds=" + product + "&market=FR&languages=fr-FR"
		if p.get("store_fr", endpoint, "", &catalog) {
			status, detail := "UNAVAILABLE", "product absent in requested market"
			if catalog.Products == nil {
				status, detail = "ERROR", "products list missing"
			}
			for _, item := range catalog.Products {
				if strings.EqualFold(product, item.ProductID) {
					if _, ok := StoreURL(product); ok {
						status, detail = "PASS", "FR catalogue match and Store link"
					}
				}
			}
			r.record("store_fr", 200, status, detail)
		}
	}
}

func summarizeAchievements(r Report, rows []json.RawMessage, titleID string, complete bool) {
	counts := map[string]int{"rows": len(rows)}
	seen := map[string]bool{}
	valid := true
	for _, row := range rows {
		var a struct {
			ID, ServiceConfigID, ProgressState string
			TitleAssociations                  []struct{ ID json.Number }
			IsSecret                           *bool
			Progression                        struct{ TimeUnlocked string }
			Rarity                             struct{ CurrentPercentage *float64 }
			Rewards                            []struct{ Type, Value string }
		}
		if json.Unmarshal(row, &a) != nil {
			valid = false
			continue
		}
		matched := false
		for _, t := range a.TitleAssociations {
			if t.ID.String() == titleID {
				matched = true
			}
		}
		key := a.ServiceConfigID + "/" + a.ID
		if !matched || a.ID == "" || !clientIDPattern.MatchString(a.ServiceConfigID) || seen[key] {
			valid = false
			continue
		}
		seen[key] = true
		switch a.ProgressState {
		case "Achieved":
			counts["unlocked"]++
			if _, err := time.Parse(time.RFC3339, a.Progression.TimeUnlocked); err == nil {
				counts["with_unlock_date"]++
			}
		case "NotStarted", "InProgress":
			counts["locked"]++
		default:
			valid = false
		}
		if a.IsSecret != nil {
			counts["with_secret_flag"]++
		}
		if a.IsSecret != nil && *a.IsSecret {
			counts["secret"]++
		}
		if v := a.Rarity.CurrentPercentage; v != nil && *v >= 0 && *v <= 100 {
			counts["with_rarity"]++
		}
		for _, reward := range a.Rewards {
			if strings.EqualFold(reward.Type, "Gamerscore") {
				points, e := strconv.ParseUint(reward.Value, 10, 31)
				if e != nil {
					valid = false
					continue
				}
				counts["score_rewards"]++
				counts["observed_possible_points"] += int(points)
				if a.ProgressState == "Achieved" {
					counts["observed_earned_points"] += int(points)
				}
			}
		}
	}
	recordPresence(r, "achievement_states", counts["unlocked"]+counts["locked"], len(rows))
	recordPresence(r, "unlock_dates", counts["with_unlock_date"], counts["unlocked"])
	recordPresence(r, "achievement_score", counts["score_rewards"], len(rows))
	recordPresence(r, "achievement_rarity", counts["with_rarity"], len(rows))
	recordPresence(r, "secret_flags", counts["with_secret_flag"], len(rows))
	result := r["achievements"]
	if complete && !valid {
		result.Status = "PARTIAL"
		result.Diagnostic = "unknown or inconsistent achievement fields"
	}
	result.Counts = counts
	r["achievements"] = result
}

func (p *probes) minutes(name, xuid, scid string) {
	var stats struct {
		StatListsCollection []struct {
			Stats []struct{ XUID, SCID, Name, Value string }
		}
	}
	if !p.get(name, "https://userstats.xboxlive.com/users/xuid("+xuid+")/scids/"+scid+"/stats/MinutesPlayed", "2", &stats) {
		return
	}
	if stats.StatListsCollection == nil {
		p.report.record(name, 200, "PARTIAL", "statistic collection missing")
		return
	}
	for _, list := range stats.StatListsCollection {
		for _, stat := range list.Stats {
			if stat.XUID != xuid || !strings.EqualFold(stat.SCID, scid) || stat.Name != "MinutesPlayed" {
				continue
			}
			v, err := strconv.ParseUint(stat.Value, 10, 63)
			if err != nil {
				p.report.record(name, 200, "PARTIAL", "invalid minutes")
				return
			}
			detail := "positive minute count"
			if v == 0 {
				detail = "explicit zero minutes"
			}
			p.report.record(name, 200, "PASS", detail)
			return
		}
	}
	p.report.record(name, 200, "UNAVAILABLE", "no matching MinutesPlayed statistic")
}

// Field checks describe only the observed rows; the parent list reports coverage.
func recordPresence(r Report, name string, present, total int) {
	switch {
	case total == 0:
		r.record(name, 200, "NOT TESTED", "no applicable rows")
	case present == 0:
		r.record(name, 200, "UNAVAILABLE", "field not observed")
	case present < total:
		r.record(name, 200, "PARTIAL", "field present on some rows")
	default:
		r.record(name, 200, "PASS", "field present on sampled rows")
	}
}
