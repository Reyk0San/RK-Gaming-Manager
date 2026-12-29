package igdb

import (
	"slices"
	"testing"
)

func TestPlatformIDStorageFormats(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want []int
	}{
		{"169,48,6,167,49", []int{6, 48, 49, 167, 169}},
		{"[169,48,6,167,49]", []int{6, 48, 49, 167, 169}},
		{" \t49, 6, 49\n", []int{6, 49}},
		{" [ 49, 6, 49 ] ", []int{6, 49}},
		{"49", []int{49}},
		{"2147483647", []int{2147483647}},
		{"", nil}, {" \t", nil}, {"[]", nil},
	} {
		got, err := DecodePlatformIDs(tc.raw)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %v, %v; want %v", tc.raw, got, err, tc.want)
		}
	}
	for _, raw := range []string{"[49,", "[49,]", "49,", "49,,6", "49,foo", "[49,\"6\"]", "[49,6.0]", "[49,6e0]",
		"[49,null]", "[[49]]", "null", "49,-6", "[49,0]", "49,+6", "[49,2147483648]", "49,999999999999999999999"} {
		if got, err := DecodePlatformIDs(raw); err == nil || got != nil {
			t.Errorf("accepted %q: %v, %v", raw, got, err)
		}
	}
	if ids := EncodePlatformIDs([]int{169, 49}); ids == nil || *ids != "[169,49]" {
		t.Fatal("wrong canonical format", ids)
	}
	if EncodePlatformIDs(nil) != nil {
		t.Fatal("missing identifiers must be NULL")
	}
}
