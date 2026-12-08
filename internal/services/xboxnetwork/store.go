// Package xboxnetwork handles Xbox Network identifiers and Microsoft Store links.
package xboxnetwork

import (
	"context"
	"net/http"
	"regexp"
	"strings"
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
	id := metadata["product_id"]
	if !productID.MatchString(id) {
		return "", nil
	}
	client := r.client
	if client == nil {
		client = secureClient()
	}
	id = strings.ToUpper(id)
	var catalog struct{ Products []struct{ ProductID string } }
	_, err := request(ctx, client, "GET", "https://displaycatalog.mp.microsoft.com/v7.0/products?bigIds="+id+"&market=FR&languages=fr-FR", "", nil, nil, &catalog)
	if err != nil {
		return "", err
	}
	for _, p := range catalog.Products {
		if strings.EqualFold(p.ProductID, id) {
			return id, nil
		}
	}
	return "", nil
}
