//go:build windows

package widevine

import (
	"os"
	"path/filepath"
)

// Library is the Widevine CDM shared library filename on Windows.
const Library = "widevinecdm.dll"

const osTag = "win"

func places() []place {
	var out []place
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		for _, vendor := range []string{
			filepath.Join("Microsoft", "Edge"),
			filepath.Join("Google", "Chrome"),
			filepath.Join("Google", "Chrome Beta"),
			filepath.Join("BraveSoftware", "Brave-Browser"),
			"Vivaldi",
			"Chromium",
		} {
			out = append(out, pointerPlace(local, vendor, "User Data"))
		}
	}
	if roaming := os.Getenv("APPDATA"); roaming != "" {
		for _, vendor := range []string{
			filepath.Join("Mozilla", "Firefox"),
			"zen",
			"librewolf",
			"Waterfox",
		} {
			out = append(out, place{kind: placeProfiles, path: filepath.Join(roaming, vendor)})
		}
	}
	return out
}
