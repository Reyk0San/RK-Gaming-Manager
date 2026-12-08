package xboxnetwork

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var xboxStorePath = regexp.MustCompile(`^/(?:[a-zA-Z]{2}-[a-zA-Z]{2}/)?games/store/[^/]+/([A-Za-z0-9]{12})/?$`)
var microsoftStorePath = regexp.MustCompile(`^/(?:[a-zA-Z]{2}-[a-zA-Z]{2}/)?(?:store/productId|apps/detail)/([A-Za-z0-9]{12})/?$`)

func referenceProduct(links []string) (string, string) {
	var ids []string
	for _, link := range links {
		uri, err := url.Parse(link)
		if err != nil || uri.Scheme != "https" || uri.User != nil || uri.RawQuery != "" || uri.Fragment != "" {
			continue
		}
		var parts []string
		switch strings.ToLower(uri.Host) {
		case "www.xbox.com", "xbox.com":
			parts = xboxStorePath.FindStringSubmatch(uri.Path)
		case "www.microsoft.com", "microsoft.com", "apps.microsoft.com":
			parts = microsoftStorePath.FindStringSubmatch(uri.Path)
		}
		if len(parts) == 2 {
			id := strings.ToUpper(parts[1])
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	switch len(ids) {
	case 0:
		return "", "missing_product_id"
	case 1:
		return ids[0], "external_reference"
	default:
		return "", "ambiguous_store_candidates"
	}
}

type catalogProduct struct {
	ProductID, ProductType, ProductKind string
	AlternateIDs                        []struct{ IDType, Value string }
	LocalizedProperties                 []struct {
		ProductTitle string
		Markets      []string
	}
	MarketProperties []struct {
		OriginalReleaseDate string
		Markets             []string
	}
	Properties struct {
		IsDemo                   *bool
		XboxConsoleGenCompatible []string
	}
	DisplaySkuAvailabilities []struct {
		Sku struct {
			Properties struct{ IsBundle, IsTrial *bool }
		}
		Availabilities []struct {
			Conditions struct {
				ClientConditions struct {
					AllowedPlatforms []struct{ PlatformName string }
				}
			}
		}
	}
}

type storeEvidence struct {
	TitleID, Name, Year, Category string
	Platforms                     []string
}

func (product catalogProduct) conflictsWithTitle(titleID string) bool {
	return slices.ContainsFunc(product.AlternateIDs, func(id struct{ IDType, Value string }) bool {
		return strings.EqualFold(id.IDType, "XboxTitleId") && id.Value != titleID
	})
}

func (product catalogProduct) validateReference(evidence storeEvidence) string {
	hasTitleID := false
	for _, id := range product.AlternateIDs {
		if strings.EqualFold(id.IDType, "XboxTitleId") {
			if id.Value != evidence.TitleID {
				return "catalog_identity_conflict"
			}
			hasTitleID = true
		}
	}
	if !hasTitleID {
		return "store_candidate_unconfirmed"
	}
	if product.ProductKind != "Game" || product.ProductType != "Game" || product.Properties.IsDemo == nil || *product.Properties.IsDemo ||
		(evidence.Category != "game" && evidence.Category != "unknown") {
		return "catalog_edition_conflict"
	}
	hasName := false
	for _, localized := range product.LocalizedProperties {
		if slices.Contains(localized.Markets, "FR") && normalizedName(localized.ProductTitle) == normalizedName(evidence.Name) {
			hasName = true
		}
	}
	if !hasName {
		return "catalog_edition_conflict"
	}
	market := false
	for _, m := range product.MarketProperties {
		if !slices.Contains(m.Markets, "FR") {
			continue
		}
		market = true
		if year := releaseYear(m.OriginalReleaseDate); year != "" && evidence.Year != "" && year != evidence.Year {
			return "catalog_edition_conflict"
		}
	}
	if !market {
		return "product_not_in_fr_catalogue"
	}
	available := map[string]bool{}
	baseSKU := false
	for _, sku := range product.DisplaySkuAvailabilities {
		p := sku.Sku.Properties
		if p.IsBundle == nil || p.IsTrial == nil || *p.IsBundle || *p.IsTrial {
			continue
		}
		baseSKU = true
		for _, availability := range sku.Availabilities {
			for _, platform := range availability.Conditions.ClientConditions.AllowedPlatforms {
				switch platform.PlatformName {
				case "Windows.Desktop":
					available["pc-windows"] = true
				case "Windows.Xbox":
					available["xbox-one"] = slices.Contains(product.Properties.XboxConsoleGenCompatible, "ConsoleGen8")
					available["xbox-series"] = slices.Contains(product.Properties.XboxConsoleGenCompatible, "ConsoleGen9")
				}
			}
		}
	}
	if !baseSKU {
		return "catalog_edition_conflict"
	}
	if len(evidence.Platforms) == 0 || slices.ContainsFunc(evidence.Platforms, func(p string) bool { return !available[p] }) {
		return "catalog_platform_conflict"
	}
	return "verified_fr"
}
