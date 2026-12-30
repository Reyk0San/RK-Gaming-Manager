// Package nintendoimport handles local activity exports. It never signs in to Nintendo.
package nintendoimport

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrInvalid = errors.New("invalid Nintendo import")
var ErrConflict = errors.New("selected Nintendo activity conflicts with saved data")

const Schema = "nintendo.activity.v1"

var platforms = map[string]string{
	"Nintendo 3DS": "nintendo-3ds", "Wii U": "nintendo-wii-u",
	"Nintendo Switch": "nintendo-switch", "Nintendo Switch 2": "nintendo-switch-2",
}

type Document struct {
	Version    string     `json:"schema_version"`
	Profile    string     `json:"profile_key"`
	Activities []Activity `json:"activities"`
}
type Identity struct {
	Key      string `json:"activity_key"`
	Title    string `json:"title"`
	Kind     string `json:"software_type"`
	Platform string `json:"reported_platform"`
	External string `json:"external_title_id,omitempty"`
	Original string `json:"original_platform,omitempty"`
	Game     string `json:"game_platform,omitempty"`
	PlayedOn string `json:"played_on,omitempty"`
	Group    string `json:"continuity_group_key,omitempty"`
}

func (a Identity) Slug() string {
	if a.Game != "" {
		return platforms[a.Game]
	}
	return platforms[a.Platform]
}

type Activity struct {
	Identity
	Total *Observation  `json:"cumulative,omitempty"`
	Daily []Observation `json:"daily,omitempty"`
}
type Observation struct {
	Day      string   `json:"activity_date,omitempty"`
	PlayedOn string   `json:"played_on,omitempty"`
	First    string   `json:"first_played_on,omitempty"`
	Last     string   `json:"last_played_on,omitempty"`
	Days     *int     `json:"played_days,omitempty"`
	Updated  string   `json:"source_updated_on,omitempty"`
	Clock    string   `json:"source_updated_time,omitempty"`
	Zone     string   `json:"source_timezone,omitempty"`
	Duration Duration `json:"duration"`
}
type Duration struct {
	Presence  string `json:"presence"`
	Minutes   *int   `json:"minutes"`
	Precision string `json:"precision"`
	Raw       string `json:"raw,omitempty"`
}

func strict(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}

// An omitted field never invokes UnmarshalJSON. Keep explicit null distinct.
func (d *Duration) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*d = Duration{Presence: "null", Precision: "unknown"}
		return nil
	}
	type plain Duration
	var v plain
	if err := strict(data, &v); err != nil {
		return err
	}
	if v.Presence == "" {
		v.Presence = "missing"
		if v.Minutes != nil {
			v.Presence = "value"
		}
	}
	*d = Duration(v)
	return nil
}

func validKey(s string) bool {
	return len(s) > 0 && len(s) <= 200 && strings.TrimSpace(s) == s && !strings.ContainsRune(s, 0)
}
func validDate(s string) bool { _, err := time.Parse(time.DateOnly, s); return s == "" || err == nil }
func (o *Observation) valid() bool {
	if !validDate(o.Day) || !validDate(o.First) || !validDate(o.Last) || !validDate(o.Updated) || o.Last != "" && o.First > o.Last || o.Days != nil && *o.Days < 0 {
		return false
	}
	if o.PlayedOn != "" && platforms[o.PlayedOn] == "" {
		return false
	}
	if o.Clock != "" {
		if _, err := time.Parse(time.TimeOnly, o.Clock); err != nil || o.Updated == "" || len(o.Clock) != 8 {
			return false
		}
	}
	d := &o.Duration
	if d.Presence == "" {
		d.Presence = "missing"
		d.Precision = "unknown"
	}
	switch d.Precision {
	case "exact", "displayed", "lower_bound", "approximate":
		return d.Presence == "value" && d.Minutes != nil && *d.Minutes >= 0 && *d.Minutes <= 2147483647
	case "unknown", "unquantified":
		return (d.Presence == "missing" || d.Presence == "null") && d.Minutes == nil
	}
	return false
}

func Read(data []byte, games, daily string) (Document, error) {
	var doc Document
	if len(data) > 0 {
		if games != "" || daily != "" || !utf8.Valid(data) || strict(data, &doc) != nil {
			return doc, ErrInvalid
		}
	} else if err := readCSV(&doc, games, daily); err != nil {
		return doc, fmt.Errorf("%w: CSV: %v", ErrInvalid, err)
	}
	if doc.Version != Schema || !validKey(doc.Profile) || len(doc.Activities) == 0 || len(doc.Activities) > 5000 {
		return doc, ErrInvalid
	}
	keys := map[string]bool{}
	for i := range doc.Activities {
		a := &doc.Activities[i]
		if !validKey(a.Key) || keys[a.Key] || strings.TrimSpace(a.Title) == "" || platforms[a.Platform] == "" || a.Slug() == "" ||
			(a.Original != "" && platforms[a.Original] == "") || (a.PlayedOn != "" && platforms[a.PlayedOn] == "") ||
			(a.Group != "" && !validKey(a.Group)) || (a.Kind != "game" && a.Kind != "demo" && a.Kind != "system_app") ||
			(a.Total == nil && len(a.Daily) == 0) || (a.Total != nil && (a.Total.Day != "" || !a.Total.valid())) {
			return doc, fmt.Errorf("%w: activity %d", ErrInvalid, i+1)
		}
		keys[a.Key] = true
		days := map[string]bool{}
		for j := range a.Daily {
			o := &a.Daily[j]
			if o.Day == "" || days[o.Day] || !o.valid() || o.First != "" || o.Last != "" || o.Days != nil {
				return doc, fmt.Errorf("%w: activity %d day %d", ErrInvalid, i+1, j+1)
			}
			days[o.Day] = true
		}
	}
	return doc, nil
}

func readCSV(doc *Document, games, daily string) error {
	indexes := map[string]int{}
	for file, raw := range []string{games, daily} {
		if file == 1 && raw == "" {
			break
		}
		if !utf8.ValidString(raw) {
			return ErrInvalid
		}
		raw = strings.TrimPrefix(raw, "\ufeff")
		r := csv.NewReader(strings.NewReader(raw))
		if strings.Contains(strings.SplitN(raw, "\n", 2)[0], ";") {
			r.Comma = ';'
		}
		header, err := r.Read()
		if err != nil {
			return err
		}
		fields := map[string]bool{}
		allowed := " schema_version profile_key activity_key duration_minutes duration_presence duration_precision duration_raw played_on source_updated_on source_updated_time source_timezone "
		if file == 0 {
			allowed += "title software_type reported_platform external_title_id first_played_on played_days original_platform game_platform continuity_group_key last_played_on "
		} else {
			allowed += "activity_date "
		}
		for _, h := range header {
			if h == "" || strings.Contains(h, " ") || fields[h] || !strings.Contains(allowed, " "+h+" ") {
				return ErrInvalid
			}
			fields[h] = true
		}
		for {
			row, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			v := map[string]string{}
			for k, h := range header {
				v[h] = row[k]
			}
			if len(doc.Activities) == 0 {
				doc.Version = v["schema_version"]
				doc.Profile = v["profile_key"]
			}
			if v["schema_version"] != doc.Version || v["profile_key"] != doc.Profile {
				return ErrInvalid
			}
			number := func(key string) (*int, error) {
				if v[key] == "" {
					return nil, nil
				}
				n, e := strconv.Atoi(v[key])
				return &n, e
			}
			mins, err := number("duration_minutes")
			if err != nil {
				return err
			}
			days, err := number("played_days")
			if err != nil {
				return err
			}
			d := Duration{v["duration_presence"], mins, v["duration_precision"], v["duration_raw"]}
			if d.Presence == "" {
				if mins != nil {
					d.Presence = "value"
				} else {
					d.Presence = "missing"
				}
			}
			if d.Precision == "" && mins == nil {
				d.Precision = "unknown"
			}
			o := Observation{Day: v["activity_date"], First: v["first_played_on"], Last: v["last_played_on"], Days: days, Updated: v["source_updated_on"], Clock: v["source_updated_time"], Zone: v["source_timezone"], Duration: d}
			key := v["activity_key"]
			if file == 0 {
				indexes[key] = len(doc.Activities)
				doc.Activities = append(doc.Activities, Activity{Identity: Identity{key, v["title"], v["software_type"], v["reported_platform"], v["external_title_id"], v["original_platform"], v["game_platform"], v["played_on"], v["continuity_group_key"]}, Total: &o})
			} else {
				idx, ok := indexes[key]
				if !ok {
					return ErrInvalid
				}
				o.PlayedOn = v["played_on"]
				a := &doc.Activities[idx]
				a.Daily = append(a.Daily, o)
			}
		}
	}
	return nil
}
