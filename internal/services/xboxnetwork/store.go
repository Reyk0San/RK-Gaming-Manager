// Package xboxnetwork handles Xbox Network identifiers and Microsoft Store links.
package xboxnetwork

import (
	"context"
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
	return "https://www.microsoft.com/store/productId/" + strings.ToUpper(id), true
}

type StoreResolver struct{}

func (StoreResolver) Resolve(_ context.Context, _ string, metadata map[string]string) (string, error) {
	id := metadata["product_id"]
	if !productID.MatchString(id) {
		return "", nil
	}
	return strings.ToUpper(id), nil
}
