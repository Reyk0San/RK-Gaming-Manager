package xboxnetwork

import (
	"encoding/json"
	"net/url"
	"path"
	"strconv"
	"strings"
)

type mediaResult struct {
	URL, Status, Reason string
}

func achievementMedia(raw json.RawMessage, hidden bool) (string, string) {
	result := inspectAchievementMedia(raw, hidden, nil)
	return result.URL, result.Status
}

func inspectAchievementMedia(raw json.RawMessage, hidden bool, counts map[string]int) mediaResult {
	result := mediaResult{Status: "absent"}
	if len(raw) == 0 || string(raw) == "null" {
		return result
	}
	var assets []json.RawMessage
	if json.Unmarshal(raw, &assets) != nil {
		recordMedia(counts, "reason", "invalid_media_array")
		return mediaResult{Status: "unrecognized", Reason: "invalid_media_array"}
	}
	for _, entry := range assets {
		var asset struct{ Type, URL string }
		if json.Unmarshal(entry, &asset) != nil {
			recordMedia(counts, "type", "invalid")
			if result.Status == "absent" {
				result = mediaResult{Status: "unrecognized", Reason: "invalid_media_entry"}
			}
			continue
		}
		mediaType := strings.ToLower(asset.Type)
		switch mediaType {
		case "icon", "art", "image", "background", "thumbnail", "video":
		default:
			mediaType = "other"
		}
		recordMedia(counts, "type", mediaType)
		normalized, reason := inspectAchievementURL(asset.URL, counts)
		if mediaType != "icon" {
			recordMedia(counts, "reason", "unsupported_media_type")
			if result.Status == "absent" {
				result = mediaResult{Status: "unrecognized", Reason: "unsupported_media_type"}
			}
			continue
		}
		if reason != "" {
			recordMedia(counts, "reason", reason)
			if result.Status != "accepted" && result.Status != "withheld" {
				result = mediaResult{Status: "rejected", Reason: reason}
			}
			continue
		}
		if hidden {
			recordMedia(counts, "asset", "withheld")
			result = mediaResult{Status: "withheld"}
		} else {
			recordMedia(counts, "asset", "accepted")
			if result.URL == "" {
				result = mediaResult{URL: normalized, Status: "accepted"}
			}
		}
	}
	return result
}

func recordMedia(counts map[string]int, dimension, value string) {
	if counts != nil {
		counts["media_"+dimension+"_"+value]++
	}
}

func inspectAchievementURL(value string, counts map[string]int) (string, string) {
	if len(value) > 2048 {
		return "", "url_too_long"
	}
	if value == "" {
		return "", "missing_url"
	}
	uri, err := url.Parse(value)
	if err != nil {
		return "", "invalid_url"
	}
	scheme := uri.Scheme
	switch scheme {
	case "http", "https", "":
	default:
		scheme = "other"
	}
	if scheme == "" {
		scheme = "none"
	}
	recordMedia(counts, "scheme", scheme)
	host := strings.ToLower(uri.Hostname())
	// Fixed vocabulary only. A provider-controlled host or parameter name can
	// itself carry credentials or private identifiers.
	switch host {
	case "images-eds-ssl.xboxlive.com", "images-eds.xboxlive.com", "dlassets-ssl.xboxlive.com",
		"store-images.s-microsoft.com", "store-images.microsoft.com", "media.xboxlive.com", "achievement-images.xboxlive.com",
		"xboxlive.com", "xbox.com", "www.xbox.com", "microsoft.com", "www.microsoft.com":
		recordMedia(counts, "host", host)
	case "":
		recordMedia(counts, "host", "none")
	default:
		switch {
		case strings.HasSuffix(host, ".xboxlive.com"):
			recordMedia(counts, "host", "other_xboxlive")
		case strings.HasSuffix(host, ".xbox.com"):
			recordMedia(counts, "host", "other_xbox")
		case strings.HasSuffix(host, ".microsoft.com"):
			recordMedia(counts, "host", "other_microsoft")
		default:
			recordMedia(counts, "host", "other")
		}
	}
	query, queryErr := url.ParseQuery(uri.RawQuery)
	unexpected := false
	for key := range query {
		switch key {
		case "w", "h", "width", "height", "format", "quality", "mode", "url", "background", "q", "s", "fit", "crop", "c", "m":
			recordMedia(counts, "key", key)
		default:
			recordMedia(counts, "key", "other")
		}
		unexpected = unexpected || (key != "w" && key != "h")
	}
	switch {
	case uri.Scheme == "":
		return "", "relative_url"
	case uri.Scheme != "https":
		return "", "non_https"
	case uri.User != nil:
		return "", "userinfo"
	case uri.Fragment != "" || strings.Contains(value, "#"):
		return "", "fragment"
	case host == "":
		return "", "missing_host"
	case uri.Port() != "" || !strings.EqualFold(host, uri.Host):
		return "", "port"
	}
	switch host {
	case "images-eds-ssl.xboxlive.com", "images-eds.xboxlive.com", "dlassets-ssl.xboxlive.com":
	default:
		return "", "domain"
	}
	escaped := strings.ToLower(uri.EscapedPath())
	if uri.Path == "" || uri.Path == "/" || strings.ContainsAny(uri.Path, "\\\x00\r\n\t") || strings.Contains(uri.Path, "//") ||
		path.Clean(uri.Path) != uri.Path || strings.Contains(escaped, "%2f") || strings.Contains(escaped, "%5c") {
		return "", "invalid_path"
	}
	if queryErr != nil {
		return "", "invalid_query"
	}
	if unexpected {
		return "", "query_key"
	}
	for _, values := range query {
		if len(values) != 1 {
			return "", "query_duplicate"
		}
		size, err := strconv.Atoi(values[0])
		if err != nil || size < 1 || size > 4096 || strconv.Itoa(size) != values[0] {
			return "", "query_value"
		}
	}
	uri.RawQuery = query.Encode()
	uri.ForceQuery = false
	return uri.String(), ""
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
