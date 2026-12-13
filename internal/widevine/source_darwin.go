//go:build darwin

package widevine

import (
	"os"
	"path/filepath"
)

// Library is the Widevine CDM shared library filename on macOS.
const Library = "libwidevinecdm.dylib"

const osTag = "mac"

func places() []place {
	comp := component()
	var out []place

	roots := []string{"/Applications"}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		roots = append(roots, filepath.Join(home, "Applications"))
	}

	bundles := []struct {
		app       string
		framework string
	}{
		{"Google Chrome", "Google Chrome Framework"},
		{"Google Chrome Beta", "Google Chrome Framework"},
		{"Google Chrome Canary", "Google Chrome Framework"},
		{"Chromium", "Chromium Framework"},
		{"Brave Browser", "Brave Browser Framework"},
		{"Microsoft Edge", "Microsoft Edge Framework"},
		{"Vivaldi", "Vivaldi Framework"},
		{"Opera", "Opera Framework"},
		{"Arc", "ArcCore"},
		{"Arc", "Arc Framework"},
	}

	for _, root := range roots {
		for _, b := range bundles {
			p := filepath.Join(
				root,
				b.app+".app",
				"Contents",
				"Frameworks",
				b.framework+".framework",
				"Libraries",
				"WidevineCdm",
				comp,
			)
			out = append(out, place{kind: placeExact, path: p})
		}
	}

	if home == "" {
		return out
	}

	support := filepath.Join(home, "Library", "Application Support")
	for _, vendor := range []string{
		filepath.Join("Google", "Chrome"),
		filepath.Join("Google", "Chrome Beta"),
		filepath.Join("Google", "Chrome Canary"),
		"Chromium",
		filepath.Join("BraveSoftware", "Brave-Browser"),
		"Microsoft Edge",
		"Vivaldi",
		"com.operasoftware.Opera",
		filepath.Join("Arc", "User Data"),
	} {
		out = append(out, pointerPlace(support, vendor))
	}

	for _, vendor := range []string{"Firefox", "zen", "LibreWolf", "Waterfox"} {
		out = append(out, place{kind: placeProfiles, path: filepath.Join(support, vendor)})
	}
	return out
}
