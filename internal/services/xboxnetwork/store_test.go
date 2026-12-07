package xboxnetwork

import (
	"context"
	"testing"
)

func TestStoreResolverRequiresExplicitProductID(t *testing.T) {
	for _, tc := range []struct{ id, want string }{
		{"", ""}, {"000000001", ""}, {"9abcdef01234", "9ABCDEF01234"}, {"../other/path", ""},
	} {
		got, err := (StoreResolver{}).Resolve(context.Background(), "9F1234567890", map[string]string{"product_id": tc.id})
		if err != nil || got != tc.want {
			t.Errorf("Resolve(%q) = %q, %v", tc.id, got, err)
		}
	}
}
