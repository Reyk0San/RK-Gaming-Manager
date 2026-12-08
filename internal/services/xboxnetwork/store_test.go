package xboxnetwork

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestStoreResolverRequiresExplicitProductID(t *testing.T) {
	for _, tc := range []struct{ id, want string }{
		{"", ""}, {"000000001", ""}, {"9abcdef01234", "9ABCDEF01234"}, {"../other/path", ""}, {"9BCDEF012345", ""},
	} {
		resolver := StoreResolver{client: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "displaycatalog.mp.microsoft.com" || req.URL.Query().Get("market") != "FR" || req.Header.Get("Authorization") != "" {
				t.Fatal("unexpected catalogue request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"Products":[{"ProductId":"9ABCDEF01234"}]}`))}, nil
		})}}
		got, err := resolver.Resolve(context.Background(), "9F1234567890", map[string]string{"product_id": tc.id})
		if err != nil || got != tc.want {
			t.Errorf("Resolve(%q) = %q, %v", tc.id, got, err)
		}
	}
}

func TestStoreRefreshRefusesConflictingTitleID(t *testing.T) {
	client := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "displaycatalog.mp.microsoft.com" || req.Header.Get("Authorization") != "" {
			t.Fatal("expected an anonymous catalogue request")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
			`{"Products":[{"ProductId":"9ABCDEF12345","AlternateIds":[{"IdType":"XboxTitleId","Value":"99"}]}]}`))}, nil
	})}
	resolver := StoreResolver{client: client}
	for title, want := range map[string]string{"99": "9ABCDEF12345", "100": ""} {
		got, err := resolver.Resolve(context.Background(), "xbox:fixture:"+title, map[string]string{"product_id": "9ABCDEF12345"})
		if err != nil || got != want {
			t.Fatalf("title %s: %q, %v", title, got, err)
		}
	}
}
