package xboxnetwork

import (
	"slices"
	"strings"
)

func platformSlug(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "xboxone", "durango":
		return "xbox-one"
	case "scarlett", "xboxseries", "xboxseriesx", "xboxseriess":
		return "xbox-series"
	case "pc", "win32", "windowsonecore", "windows", "windows10":
		return "pc-windows"
	}
	return ""
}

func titlePlatforms(name string, raw []string) ([]string, bool) {
	platforms := []string{}
	for _, device := range raw {
		slug := platformSlug(device)
		if slug != "" && !slices.Contains(platforms, slug) {
			platforms = append(platforms, slug)
		}
	}
	name = normalizedName(name)
	switch {
	case strings.HasSuffix(name, "nintendo switch"):
		return platforms, len(platforms) > 0
	case strings.HasSuffix(name, "for windows 10"), strings.HasSuffix(name, "for windows"):
		return platforms, slices.ContainsFunc(platforms, func(slug string) bool { return slug != "pc-windows" })
	default:
		return platforms, false
	}
}
