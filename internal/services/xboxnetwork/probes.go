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
	headers.Set("Accept", "application/json")
	headers.Set("Accept-Language", "en-US")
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
	PagingInfo   *struct {
		ContinuationToken json.RawMessage
		TotalRecords      *int
	}
}

func (p *probes) pages(name, pagination, endpoint string, query url.Values, achievements bool) ([]json.RawMessage, bool) {
	var rows []json.RawMessage
	seen, identities := map[string]bool{}, map[string]bool{}
	issue := ""
	var total *int
	finish := func(reason string) ([]json.RawMessage, bool) {
		status := "PASS"
		if reason != "pagination complete" {
			status = "PARTIAL"
		}
		p.report.record(name, 200, status, reason)
		if pagination != "" {
			p.report.record(pagination, 200, status, reason)
		}
		return rows, status == "PASS"
	}
	for n := 1; n <= 3; n++ {
		var data page
		if !p.get(name, endpoint+"?"+query.Encode(), "2", &data) {
			if result := p.report[name]; pagination != "" && result.Status != "NOT TESTED" {
				p.report[pagination] = result
			}
			return rows, false
		}
		entries := data.Titles
		if achievements {
			entries = data.Achievements
		}
		if entries == nil {
			return finish("inconsistent page")
		}
		for _, raw := range entries {
			var key struct {
				TitleID             json.Number
				ID, ServiceConfigID string
			}
			if json.Unmarshal(raw, &key) != nil {
				issue = "inconsistent page"
				continue
			}
			id := key.TitleID.String()
			if achievements {
				if key.ID == "" || !clientIDPattern.MatchString(key.ServiceConfigID) {
					issue = "inconsistent page"
					continue
				}
				id = strings.ToLower(key.ServiceConfigID) + "/" + key.ID
			} else if !numericClaim.MatchString(id) {
				issue = "inconsistent page"
				continue
			}
			if identities[id] {
				issue = "duplicate rows"
				continue
			}
			identities[id] = true
			rows = append(rows, raw)
		}
		if data.PagingInfo == nil {
			if issue != "" {
				return finish(issue)
			}
			return finish("coverage unknown without paging metadata")
		}
		if t := data.PagingInfo.TotalRecords; t != nil {
			if *t < len(rows) || (total != nil && *t != *total) {
				issue = "inconsistent page"
			}
			total = t
		}
		var next string
		token := data.PagingInfo.ContinuationToken
		if len(token) != 0 && (json.Unmarshal(token, &next) != nil || len(next) > 4096 || strings.IndexFunc(next, func(r rune) bool { return r < 32 || r == 127 }) >= 0 || (next != "" && strings.TrimSpace(next) == "")) {
			return finish("invalid cursor")
		}
		if next == "" {
			if total != nil && *total != len(rows) {
				return finish("inconsistent page")
			}
			if name == "history" && len(entries) >= 25 && total == nil {
				return finish("coverage unknown at history request limit")
			}
			if issue != "" {
				return finish(issue)
			}
			return finish("pagination complete")
		}
		if seen[next] {
			return finish("repeated cursor")
		}
		if n == 3 {
			return finish("qualification page limit")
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
	history, _ := p.pages("history", "history_pagination", "https://titlehub.xboxlive.com"+user+"titles/titlehistory/decoration/achievement,image,scid", url.Values{"maxItems": {"25"}}, false)
	counts := map[string]int{"rows": len(history)}
	var candidates []title
	products := map[string]string{}
	var productOrder []string
	observeProduct := func(id, product string) {
		if !productID.MatchString(product) {
			return
		}
		product = strings.ToUpper(product)
		previous, exists := products[id]
		if !exists {
			products[id] = product
			productOrder = append(productOrder, id)
		} else if previous != product {
			products[id] = ""
		}
	}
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
			case "Durango", "XboxOne", "XboxSeries", "XboxSeriesX", "XboxSeriesS", "Scarlett", "Xbox360", "Win32", "WindowsOneCore":
				counts["device_"+device]++
			}
		}
		if hasXboxPlatform(t.Devices) {
			counts["with_devices"]++
		}
		if clientIDPattern.MatchString(t.ServiceConfigID) {
			counts["with_scid"]++
			candidates = append(candidates, t)
		}
		var availabilityIDs []string
		for _, a := range t.Detail.Availabilities {
			availabilityIDs = append(availabilityIDs, a.ProductID)
		}
		if product, conflict := explicitProduct(t.ProductID, availabilityIDs); conflict {
			counts["product_conflicts"]++
			products[t.TitleID] = ""
		} else if product != "" {
			observeProduct(t.TitleID, product)
			counts["with_product_id"]++
		}
	}
	result := r["history"]
	if result.HTTP == 200 || len(history) > 0 {
		result.Counts = counts
		for feature, key := range map[string]string{"title_ids": "title_ids", "product_ids": "with_product_id", "scids": "with_scid", "platforms": "with_devices"} {
			recordPresence(r, feature, counts[key], len(history))
		}
	}
	r["history"] = result
	base := "https://achievements.xboxlive.com" + user
	titles, _ := p.pages("achievement_titles", "", base+"history/titles", url.Values{}, false)
	result = r["achievement_titles"]
	if result.HTTP == 200 || len(titles) > 0 {
		result.Counts = map[string]int{"rows": len(titles)}
	}
	r["achievement_titles"] = result
	selected := map[string]bool{}
	var titleID string
	for _, row := range titles {
		var t struct {
			TitleID                              json.Number
			ServiceConfigID, Platform, ProductID string
		}
		if json.Unmarshal(row, &t) == nil && numericClaim.MatchString(t.TitleID.String()) {
			if titleID == "" {
				titleID = t.TitleID.String()
			}
			if clientIDPattern.MatchString(t.ServiceConfigID) {
				candidates = append(candidates, title{TitleID: t.TitleID.String(), ServiceConfigID: t.ServiceConfigID})
			}
			observeProduct(t.TitleID.String(), t.ProductID)
			if r["title_ids"].Status != "PASS" {
				r.record("title_ids", 200, "PASS", "explicit achievement title ID observed")
			}
			if xboxPlatform(t.Platform) {
				r["achievement_titles"].Counts["device_"+t.Platform]++
				if r["platforms"].Status != "PASS" {
					r.record("platforms", 200, "PASS", "explicit Xbox platform observed")
				}
			}
		}
	}
	if len(titles) > 0 && titleID == "" && result.HTTP == 200 {
		r.record("achievement_titles", 200, "PARTIAL", "no usable title IDs")
	}
	if titleID == "" && len(candidates) > 0 {
		titleID = candidates[0].TitleID
	}
	if requested, _ := ctx.Value(qualificationTitleKey{}).(string); requested != "" {
		titleID = requested
	}
	if titleID != "" {
		selected[titleID] = true
		rows, complete := p.pages("achievements", "achievement_pagination", base+"achievements", url.Values{"titleId": {titleID}, "maxItems": {"100"}}, true)
		if len(rows) > 0 {
			summarizeAchievements(r, rows, titleID, complete)
		}
	}
	// Only probe unambiguous title/SCID pairs explicitly supplied by a service.
	scids, owners := map[string]string{}, map[string]string{}
	for _, t := range candidates {
		scid := strings.ToLower(t.ServiceConfigID)
		if prior, ok := scids[t.TitleID]; !ok || prior == scid {
			scids[t.TitleID] = scid
		} else {
			scids[t.TitleID] = ""
		}
		if prior, ok := owners[scid]; !ok || prior == t.TitleID {
			owners[scid] = t.TitleID
		} else {
			owners[scid] = ""
		}
	}
	sampled := 0
	for _, t := range candidates {
		scid := strings.ToLower(t.ServiceConfigID)
		if scids[t.TitleID] != scid || owners[scid] != t.TitleID || (len(selected) == 2 && !selected[t.TitleID]) {
			continue
		}
		selected[t.TitleID] = true
		delete(scids, t.TitleID)
		sampled++
		r.record("scids", 200, "PASS", "explicit title and SCID pair observed")
		p.minutes("statistics_"+strconv.Itoa(sampled), xuid, scid)
		if sampled == 2 || p.stopped {
			break
		}
	}
	for _, id := range productOrder {
		product := products[id]
		if product == "" || (len(selected) == 2 && !selected[id]) {
			continue
		}
		r.record("product_ids", 200, "PASS", "explicit Product ID observed")
		var catalog struct{ Products []struct{ ProductID string } }
		endpoint := "https://displaycatalog.mp.microsoft.com/v7.0/products?bigIds=" + product + "&market=FR&languages=fr-FR"
		if p.get("store_fr", endpoint, "", &catalog) {
			status, detail := "UNAVAILABLE", "product absent in requested market"
			if catalog.Products == nil {
				status, detail = "ERROR", "products list missing"
			}
			for _, item := range catalog.Products {
				if strings.EqualFold(product, item.ProductID) {
					status, detail = "PASS", "explicit FR catalogue product match"
				}
			}
			r.record("store_fr", 200, status, detail)
		}
		if !p.stopped && p.ctx.Err() == nil {
			// A public HEAD checks the localized link independently of the catalogue.
			req, requestErr := http.NewRequestWithContext(p.ctx, http.MethodHead, "https://www.xbox.com/fr-FR/games/store/-/"+product, nil)
			if requestErr != nil {
				p.report.failure("store_link", 0, diagnostic("transport_error"))
				break
			}
			resp, code, err := send(p.client, req)
			if err != nil {
				p.report.failure("store_link", code, err)
			} else {
				if closeErr := resp.Body.Close(); closeErr != nil {
					p.report.failure("store_link", code, diagnostic("transport_error"))
					break
				}
				switch code {
				case 200:
					r.record("store_link", code, "PASS", "French Store link reachable")
				case 405:
					r.record("store_link", code, "PARTIAL", "Store link HEAD unsupported")
				default:
					r.failure("store_link", code, nil)
				}
			}
		}
		break
	}
}

func xboxPlatform(device string) bool {
	switch device {
	case "Durango", "XboxOne", "XboxSeries", "XboxSeriesX", "XboxSeriesS", "Scarlett":
		return true
	}
	return false
}

func hasXboxPlatform(devices []string) bool {
	for _, d := range devices {
		if xboxPlatform(d) {
			return true
		}
	}
	return false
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
			Rarity, MediaAssets                json.RawMessage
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
		media := inspectAchievementMedia(a.MediaAssets, a.IsSecret == nil || *a.IsSecret && a.ProgressState != "Achieved", counts)
		counts["media_"+media.Status]++
		percentage, _, rarity := achievementRarity(a.Rarity)
		counts["rarity_"+rarity]++
		if percentage != nil {
			if *percentage == 0 {
				counts["rarity_zero"]++
			}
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
