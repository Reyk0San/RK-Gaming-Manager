// Package xboxnetwork handles Xbox Network identifiers and Microsoft Store links.
package xboxnetwork

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/uptrace/bun"
)

// Modern Microsoft Store Product IDs (Big IDs) contain twelve alphanumeric
// characters. Title IDs and SCIDs belong to separate identifier namespaces.
var productID = regexp.MustCompile("^[A-Za-z0-9]{12}$")

func StoreURL(id string) (string, bool) {
	if !productID.MatchString(id) {
		return "", false
	}
	return "https://www.xbox.com/fr-FR/games/store/-/" + strings.ToUpper(id), true
}

type StoreResolver struct{ client *http.Client }

func (r StoreResolver) Resolve(ctx context.Context, externalID string, metadata map[string]string) (string, error) {
	if metadata["product_conflict"] == "true" {
		return "", nil
	}
	product, status, _, err := r.lookupProduct(ctx, metadata["product_id"])
	if status != "verified_fr" {
		return "", err
	}
	if parts := strings.Split(externalID, ":"); len(parts) == 3 && parts[0] == "xbox" && product.conflictsWithTitle(parts[2]) {
		return "", nil
	}
	return strings.ToUpper(product.ProductID), nil
}

func (r StoreResolver) lookupProduct(ctx context.Context, id string) (catalogProduct, string, int, error) {
	if !productID.MatchString(id) {
		return catalogProduct{}, "missing_product_id", 0, nil
	}
	client := r.client
	if client == nil {
		client = secureClient()
	}
	id = strings.ToUpper(id)
	var catalog struct{ Products []catalogProduct }
	code, err := request(ctx, client, "GET", "https://displaycatalog.mp.microsoft.com/v7.0/products?bigIds="+id+"&market=FR&languages=fr-FR", "", nil, nil, &catalog)
	if err != nil {
		if code == http.StatusTooManyRequests {
			return catalogProduct{}, "catalog_rate_limited", code, err
		}
		if code == http.StatusOK {
			return catalogProduct{}, "catalog_format", code, err
		}
		if code == 0 {
			return catalogProduct{}, "transport_error", code, err
		}
		return catalogProduct{}, "catalog_http_" + strconv.Itoa(code), code, err
	}
	if catalog.Products == nil {
		return catalogProduct{}, "catalog_format", code, nil
	}
	for _, p := range catalog.Products {
		if strings.EqualFold(p.ProductID, id) {
			return p, "verified_fr", code, nil
		}
	}
	return catalogProduct{}, "product_not_in_fr_catalogue", code, nil
}

// Select a product only when all explicit IDs on the same title agree.
func explicitProduct(direct string, available []string) (string, bool) {
	id := ""
	for _, v := range append([]string{direct}, available...) {
		if !productID.MatchString(v) {
			continue
		}
		v = strings.ToUpper(v)
		if id != "" && id != v {
			return "", true
		}
		id = v
	}
	return id, false
}

func (b *Backend) resolveStore(ctx context.Context, tx bun.Tx, c activeConnection, w workItem) (int, string, time.Duration, error) {
	var row struct {
		Product, Name, Category, Year, CacheKey string
		Platforms                               json.RawMessage
		IGDB                                    int
		Skip                                    bool
	}
	if err := tx.NewRaw(`SELECT coalesce(e.source_metadata->>'product_id','') product, e.title name,t.category,
 coalesce(e.source_metadata->>'release_year','') AS "year", to_json(t.platforms) platforms,
 CASE WHEN t.match_level='manual' AND (t.manual_igdb_id IS NULL OR t.manual_igdb_id=e.resolved_igdb_id) THEN coalesce(e.resolved_igdb_id,0) ELSE 0 END igdb, k.cache_key,
 (e.store_link IS NOT NULL OR t.platform_conflict OR coalesce(e.source_metadata->>'product_conflict','')='true'
 OR (t.store_diagnostic IS DISTINCT FROM 'store_candidate_unconfirmed' AND t.store_checked_product=k.cache_key AND t.store_checked_at>now()-CASE WHEN t.store_diagnostic='external_reference_unavailable' THEN interval '1 hour' ELSE interval '7 days' END)) IS TRUE AS skip
 FROM xbox_titles t JOIN external_games e ON e.id=t.external_game_id
 CROSS JOIN LATERAL (SELECT coalesce(e.source_metadata->>'product_id', 'igdb:'||coalesce(e.resolved_igdb_id,0)||':'||t.category||':'||t.platforms::text||':'||e.title||':'||coalesce(e.source_metadata->>'release_year','')) cache_key) k
 WHERE t.account_id=? AND t.title_id=?`, c.AccountID, w.TitleID).Scan(ctx, &row); err != nil {
		return 0, "", 0, err
	}
	if row.Skip || row.Product == "" && (row.IGDB == 0 || b.catalog == nil || !b.catalog.Configured()) {
		if err := guard(ctx, tx, c); err != nil {
			return 0, "", 0, err
		}
		return 200, "", 0, finishWork(ctx, tx, w, true)
	}
	resolver := StoreResolver{client: b.client}
	var id, status string
	var code int
	var providerError error
	catalogCalled := false
	if row.Product != "" {
		var product catalogProduct
		product, status, code, providerError = resolver.lookupProduct(ctx, row.Product)
		if status == "verified_fr" {
			id = strings.ToUpper(product.ProductID)
			if product.conflictsWithTitle(w.TitleID) {
				id, status = "", "catalog_identity_conflict"
			}
		}
		catalogCalled = code != 0 || providerError != nil
	} else {
		links, err := b.catalog.ExternalGameURLs(ctx, row.IGDB)
		if err != nil {
			if err := guard(ctx, tx, c); err != nil {
				return 0, "", 0, err
			}
			// Persist a retryable lookup outcome without leaking provider details.
			if _, err := tx.NewRaw("UPDATE xbox_titles SET store_diagnostic='external_reference_unavailable',store_checked_at=now(),store_checked_product=? WHERE account_id=? AND title_id=?", row.CacheKey, c.AccountID, w.TitleID).Exec(ctx); err != nil {
				return 0, "", 0, err
			}
			return 200, "", 0, finishWork(ctx, tx, w, true)
		}
		candidateID, candidateStatus := referenceProduct(links)
		status, code = candidateStatus, 200
		if candidateID != "" {
			var product catalogProduct
			product, status, code, providerError = resolver.lookupProduct(ctx, candidateID)
			catalogCalled = true
			if status == "verified_fr" {
				var platforms []string
				if err := json.Unmarshal(row.Platforms, &platforms); err != nil {
					return 0, "", 0, err
				}
				status = product.validateReference(storeEvidence{TitleID: w.TitleID, Name: row.Name, Year: row.Year, Category: row.Category, Platforms: platforms})
				if status == "verified_fr" {
					id = candidateID
				}
			} else if status == "product_not_in_fr_catalogue" {
				status = "external_reference_not_in_fr_catalogue"
			}
		}
	}
	if err := guard(ctx, tx, c); err != nil {
		return 0, "", 0, err
	}
	if catalogCalled {
		if _, err := tx.NewRaw("UPDATE xbox_sync_runs SET catalog_requests=catalog_requests+1 WHERE id=?", w.RunID).Exec(ctx); err != nil {
			return 0, "", 0, err
		}
	}
	if _, err := tx.NewRaw(`UPDATE xbox_titles SET store_diagnostic=?,store_checked_at=CASE WHEN ? THEN now() END,store_checked_product=? WHERE account_id=? AND title_id=?`, status, providerError == nil, row.CacheKey, c.AccountID, w.TitleID).Exec(ctx); err != nil {
		return 0, "", 0, err
	}
	if id != "" {
		if _, err := tx.NewRaw(`UPDATE external_games e SET store_link=?,updated_at=now() FROM xbox_titles t WHERE t.external_game_id=e.id AND t.account_id=? AND t.title_id=? AND e.user_id=? AND e.store_link IS NULL`, id, c.AccountID, w.TitleID, c.UserID).Exec(ctx); err != nil {
			return 0, "", 0, err
		}
	}
	if providerError != nil {
		var delay rateDelay
		errors.As(providerError, &delay)
		// The anonymous catalogue cannot invalidate an Xbox account session.
		if code == 401 {
			code = 403
		}
		return code, status, time.Duration(delay), nil
	}
	if status == "catalog_format" {
		return code, status, 0, nil
	}
	return code, "", 0, finishWork(ctx, tx, w, true)
}
