package nintendoimport

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestQualification(t *testing.T) {
	read := func(name string) []byte {
		b, e := os.ReadFile("testdata/" + name)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	j, e := Read(read("qualification.json"), "", "")
	if e != nil {
		t.Fatal(e)
	}
	g, d := string(read("games.csv")), string(read("daily.csv"))
	c, e := Read(nil, g, d)
	if e != nil || !reflect.DeepEqual(j, c) {
		t.Fatalf("CSV mismatch %v", e)
	}
	count := 0
	slugs := map[string]bool{}
	for _, a := range j.Activities {
		if a.Kind == "game" {
			count += 1 + len(a.Daily)
			slugs[a.Slug()] = true
		}
	}
	if count != 16 || len(slugs) != 4 || len(j.Activities) != 7 {
		t.Fatal(count, slugs)
	}
	files, _ := filepath.Glob("testdata/NIM*.json")
	if len(files) != 7 {
		t.Fatal(files)
	}
	for _, f := range files {
		doc, e := Read(read(filepath.Base(f)), "", "")
		if e != nil {
			t.Fatal(f, e)
		}
		if strings.Contains(f, "NIM-06") {
			for i, p := range []string{"missing", "null", "value"} {
				v := doc.Activities[i].Total.Duration
				if v.Presence != p || (i == 2 && *v.Minutes != 0) {
					t.Fatal(v)
				}
			}
		}
	}
	for _, raw := range []string{strings.Replace(d, "metroid", "orphan", 1), strings.Replace(d, "225", "-1", 1), strings.Replace(d, "nintendo-qualif", "other", 1), d + strings.Split(d, "\n")[1]} {
		if _, err := Read(nil, g, raw); err == nil {
			t.Error("accepted invalid CSV")
		}
	}
	for _, raw := range []string{"null", "{}", "{}{}", strings.Replace(string(read("qualification.json")), "900", "-1", 1)} {
		if _, err := Read([]byte(raw), "", ""); err == nil {
			t.Error("accepted invalid document")
		}
	}
}
