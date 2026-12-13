package xboxnetwork

import (
	"net/url"
	"regexp"
	"strings"
)

var xboxImageKey = regexp.MustCompile(`^[A-Za-z0-9_-]{8,}(\.[A-Za-z0-9_-]{8,}){1,4}$`)

func validateImageKey(value string, counts map[string]int) string {
	// The documented community fixture carries an opaque key, never a URL.
	// Cover genuine URL shapes in the diagnostics without publishing the value.
	if embedded, err := url.Parse(value); err == nil && (embedded.IsAbs() || embedded.Host != "") {
		recordMedia(counts, "nested_type", "url")
		switch embedded.Scheme {
		case "http", "https":
			recordMedia(counts, "nested_scheme", embedded.Scheme)
		default:
			recordMedia(counts, "nested_scheme", "other")
		}
		recordMediaHost(counts, "nested_host", embedded.Hostname())
		if embedded.RawQuery != "" {
			recordMedia(counts, "nested_query", "present")
		}
		return "wrapper_nested_destination"
	}
	if strings.ContainsAny(value, "%+") {
		recordMedia(counts, "nested_type", "encoded_or_ambiguous")
		return "wrapper_encoding"
	}
	if len(value) < 64 || len(value) > 1024 || strings.HasPrefix(value, "eyJ") || !xboxImageKey.MatchString(value) {
		recordMedia(counts, "nested_type", "other")
		return "wrapper_key_shape"
	}
	// A key must be distinguishable from a bare routable hostname.
	opaque := strings.Contains(value, "_")
	for _, segment := range strings.Split(value, ".") {
		opaque = opaque || len(segment) > 63
	}
	if !opaque {
		recordMedia(counts, "nested_type", "ambiguous_host")
		return "wrapper_key_shape"
	}
	recordMedia(counts, "nested_type", "opaque_key")
	return ""
}
