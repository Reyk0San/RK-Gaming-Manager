package xboxnetwork

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

func achievementMedia(raw json.RawMessage, hidden bool) (string, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", "absent"
	}
	var assets []json.RawMessage
	if json.Unmarshal(raw, &assets) != nil {
		return "", "unrecognized"
	}
	if len(assets) == 0 {
		return "", "absent"
	}
	status := "unrecognized"
	for _, entry := range assets {
		var asset struct{ Type, URL string }
		if json.Unmarshal(entry, &asset) != nil || !strings.EqualFold(asset.Type, "Icon") {
			continue
		}
		image := officialAchievementURL(asset.URL)
		if image == "" {
			status = "rejected"
			continue
		}
		if hidden {
			return "", "withheld"
		}
		return image, "accepted"
	}
	return "", status
}

func officialAchievementURL(value string) string {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Path == "" || len(value) > 2048 {
		return ""
	}
	switch strings.ToLower(u.Host) {
	case "images-eds-ssl.xboxlive.com", "images-eds.xboxlive.com", "dlassets-ssl.xboxlive.com":
	default:
		return ""
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ""
	}
	for key, values := range query {
		if (key != "w" && key != "h") || len(values) != 1 {
			return ""
		}
		n, err := strconv.Atoi(values[0])
		if err != nil || n < 1 || n > 4096 {
			return ""
		}
	}
	u.RawQuery = query.Encode()
	u.ForceQuery = false
	return u.String()
}

func achievementRarity(raw json.RawMessage) (*float64, string, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, "", "absent"
	}
	var r struct {
		CurrentPercentage *float64
		CurrentCategory   string
	}
	if json.Unmarshal(raw, &r) != nil {
		return nil, "", "unrecognized"
	}
	category := strings.ToLower(r.CurrentCategory)
	switch category {
	case "common", "rare":
	default:
		category = ""
	}
	if r.CurrentPercentage != nil && *r.CurrentPercentage >= 0 && *r.CurrentPercentage <= 100 {
		return r.CurrentPercentage, category, "measured"
	}
	if category != "" {
		return nil, category, "category_only"
	}
	return nil, "", "unrecognized"
}
