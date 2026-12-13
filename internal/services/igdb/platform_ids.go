package igdb

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// EncodePlatformIDs stores the numeric IGDB identifiers as a JSON array in the
// existing text column. Missing identifiers are represented by SQL NULL.
func EncodePlatformIDs(ids []int) *string {
	if len(ids) == 0 {
		return nil
	}
	data, _ := json.Marshal(ids) // A slice of integers always marshals.
	value := string(data)
	return &value
}

var errPlatformIDs = errors.New("invalid IGDB platform identifiers")

// DecodePlatformIDs accepts the current JSON array and the historical CSV from
// GamesHandler. Reject the entire value if any identifier is invalid.
func DecodePlatformIDs(value string) ([]int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	var fields []json.RawMessage
	if strings.HasPrefix(value, "[") {
		if err := json.Unmarshal([]byte(value), &fields); err != nil {
			return nil, errPlatformIDs
		}
	} else {
		for _, field := range strings.Split(value, ",") {
			fields = append(fields, json.RawMessage(strings.TrimSpace(field)))
		}
	}

	ids := make([]int, 0, len(fields))
	for _, field := range fields {
		for _, digit := range field {
			if digit < '0' || digit > '9' {
				return nil, errPlatformIDs
			}
		}
		id, err := strconv.ParseInt(string(field), 10, 32)
		if err != nil || id == 0 {
			return nil, errPlatformIDs
		}
		ids = append(ids, int(id))
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}
