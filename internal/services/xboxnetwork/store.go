// Package xboxnetwork handles Xbox Network identifiers and Microsoft Store links.
package xboxnetwork

import (
	"context"
	"errors"
	"github.com/uptrace/bun"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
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

func (r StoreResolver) Resolve(ctx context.Context, _ string, metadata map[string]string) (string, error) {
	if metadata["product_conflict"] == "true" {
		return "", nil
	}
	id, _, _, err := r.lookup(ctx, metadata["product_id"])
	return id, err
}

func (r StoreResolver) lookup(ctx context.Context, id string) (string, string, int, error) {
	if !productID.MatchString(id) {
		return "", "missing_product_id", 0, nil
	}
	client := r.client
	if client == nil {
		client = secureClient()
	}
	id = strings.ToUpper(id)
	var catalog struct{ Products []struct{ ProductID string } }
	code, err := request(ctx, client, "GET", "https://displaycatalog.mp.microsoft.com/v7.0/products?bigIds="+id+"&market=FR&languages=fr-FR", "", nil, nil, &catalog)
	if err != nil {
		if code == 0 {
			return "", "transport_error", code, err
		}
		return "", "catalog_http_" + strconv.Itoa(code), code, err
	}
	if catalog.Products == nil {
		return "", "catalog_format", code, nil
	}
	for _, p := range catalog.Products {
		if strings.EqualFold(p.ProductID, id) {
			return id, "verified_fr", code, nil
		}
	}
	return "", "product_not_in_fr_catalogue", code, nil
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
		Product string
		Skip    bool
	}
	if err := tx.NewRaw(`SELECT coalesce(e.source_metadata->>'product_id','') product,
 (e.store_link IS NOT NULL OR t.platform_conflict OR coalesce(e.source_metadata->>'product_conflict','')='true'
 OR (t.store_checked_product IS NOT DISTINCT FROM e.source_metadata->>'product_id' AND t.store_checked_at>now()-interval '7 days')) IS TRUE AS skip
 FROM xbox_titles t JOIN external_games e ON e.id=t.external_game_id WHERE t.account_id=? AND t.title_id=?`, c.AccountID, w.TitleID).Scan(ctx, &row); err != nil {
		return 0, "", 0, err
	}
	if row.Skip || row.Product == "" {
		if err := guard(ctx, tx, c); err != nil {
			return 0, "", 0, err
		}
		return 200, "", 0, finishWork(ctx, tx, w, true)
	}
	id, status, code, providerError := (StoreResolver{client: b.client}).lookup(ctx, row.Product)
	if err := guard(ctx, tx, c); err != nil {
		return 0, "", 0, err
	}
	if _, err := tx.NewRaw("UPDATE xbox_sync_runs SET catalog_requests=catalog_requests+1 WHERE id=?", w.RunID).Exec(ctx); err != nil {
		return 0, "", 0, err
	}
	if _, err := tx.NewRaw(`UPDATE xbox_titles SET store_diagnostic=?,store_checked_at=CASE WHEN ? THEN now() END,store_checked_product=? WHERE account_id=? AND title_id=?`, status, providerError == nil, row.Product, c.AccountID, w.TitleID).Exec(ctx); err != nil {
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
