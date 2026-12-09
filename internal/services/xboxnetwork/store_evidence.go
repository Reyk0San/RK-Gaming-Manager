package xboxnetwork

import (
	"encoding/json"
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
	AlternateIDs                        []catalogAlternateID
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
			Markets    []string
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

type catalogAlternateID struct {
	IDType string
	Value  json.RawMessage
}

func (id catalogAlternateID) titleID() string {
	var title string
	if json.Unmarshal(id.Value, &title) != nil {
		title = string(id.Value)
	}
	if !numericClaim.MatchString(title) {
		return ""
	}
	return title
}

func (product catalogProduct) conflictsWithTitle(titleID string) bool {
	return slices.ContainsFunc(product.AlternateIDs, func(id catalogAlternateID) bool {
		return strings.EqualFold(id.IDType, "XboxTitleId") && id.titleID() != titleID
	})
}

func (product catalogProduct) identityDiagnostic(titleID string) string {
	if len(product.AlternateIDs) == 0 {
		return "catalog_alternate_ids_missing"
	}
	hasTitleID := false
	for _, id := range product.AlternateIDs {
		if !strings.EqualFold(id.IDType, "XboxTitleId") {
			continue
		}
		actual := id.titleID()
		if actual == "" {
			return "catalog_xbox_title_id_malformed"
		}
		if actual != titleID {
			return "catalog_identity_conflict"
		}
		hasTitleID = true
	}
	if !hasTitleID {
		return "catalog_xbox_title_id_missing"
	}
	return ""
}

func (product catalogProduct) validateReference(evidence storeEvidence) string {
	if diagnostic := product.identityDiagnostic(evidence.TitleID); diagnostic != "" {
		return diagnostic
	}
	if product.ProductKind == "" || product.ProductType == "" || product.Properties.IsDemo == nil {
		return "catalog_product_type_missing"
	}
	if product.ProductKind != "Game" || product.ProductType != "Game" || *product.Properties.IsDemo ||
		(evidence.Category != "game" && evidence.Category != "unknown") {
		return "catalog_edition_conflict"
	}
	hasName, marketName := false, false
	for _, localized := range product.LocalizedProperties {
		if slices.Contains(localized.Markets, "FR") && strings.TrimSpace(localized.ProductTitle) != "" {
			marketName = true
			hasName = hasName || normalizedName(localized.ProductTitle) == normalizedName(evidence.Name)
		}
	}
	if !marketName {
		return "catalog_fr_title_missing"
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
	if len(product.DisplaySkuAvailabilities) == 0 {
		return "catalog_sku_missing"
	}
	available := map[string]bool{}
	baseSKU, qualifiedSKU := false, false
	for _, sku := range product.DisplaySkuAvailabilities {
		p := sku.Sku.Properties
		if p.IsBundle == nil || p.IsTrial == nil {
			continue
		}
		qualifiedSKU = true
		if *p.IsBundle || *p.IsTrial {
			continue
		}
		baseSKU = true
		for _, availability := range sku.Availabilities {
			if !slices.Contains(availability.Markets, "FR") {
				continue
			}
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
	if !qualifiedSKU {
		return "catalog_sku_flags_missing"
	}
	if !baseSKU {
		return "catalog_edition_conflict"
	}
	if len(evidence.Platforms) == 0 || len(available) == 0 {
		return "catalog_platform_evidence_missing"
	}
	if slices.ContainsFunc(evidence.Platforms, func(p string) bool { return !available[p] }) {
		return "catalog_platform_conflict"
	}
	return "verified_fr"
}
