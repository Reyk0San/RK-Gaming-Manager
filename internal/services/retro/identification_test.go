package retro

import (
	"testing"

	"github.com/drzero42/nexorious/internal/services/romm"
)

func TestRomMPlatformAliases(t *testing.T) {
	for slug, want := range map[string]int{
		"sms": 64, "gamegear": 35, "sfam": 58, "snes": 19, "neo-geo-pocket": 119, "neo-geo-pocket-color": 120,
		"genesis-slash-megadrive": 29, "genesis": 29, "megadrive": 29, " NS2 ": 508, "switch-2": 508, "switch": 130,
		"saturn": 32, "sega32": 30, "segacd": 78, "neogeoaes": 80,
	} {
		for _, id := range []int{0, want} {
			if got := platformID(romm.Platform{Slug: slug, IGDB: id}); got != want {
				t.Errorf("%s (%d): got %d want %d", slug, id, got, want)
			}
		}
		if platformID(romm.Platform{Slug: slug, IGDB: 9999}) != 0 {
			t.Errorf("accepted conflicting platform %s", slug)
		}
	}
	for _, slug := range []string{"Emulation", "firmware", "roms"} {
		if platformID(romm.Platform{Slug: slug, IGDB: 19}) != 0 {
			t.Errorf("accepted directory %q", slug)
		}
	}
}

func TestRomMSidecars(t *testing.T) {
	for _, file := range []string{"A.sav", "a.SAV ", "B.srm", "D.rtc", "Patch.ips", "patch.bps", "a.state", "A.ups"} {
		if !ancillary(file) {
			t.Errorf("missed sidecar %q", file)
		}
	}
	for _, file := range []string{"", "A.sav.gbc", "B (Disc 1).bin", "B (Disc 2).bin", "Game.cue", "Game (v1.0)", "Switch 2", "Game.nsp", "Revision_apfix.nds", "C.ngc", "D.unknown"} {
		if ancillary(file) {
			t.Errorf("unexpected exclusion %q", file)
		}
	}
}
