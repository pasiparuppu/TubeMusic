//go:build linux

package widevine

import (
	"os"
	"path/filepath"
)

// Library is the Widevine CDM shared library filename on Linux.
const Library = "libwidevinecdm.so"

const osTag = "linux"

func bundledPlace(base, vendor string) place {
	return place{
		kind: placeExact,
		path: filepath.Join(base, vendor, "WidevineCdm", component()),
	}
}

func places() []place {
	var out []place
	for _, vendor := range []string{
		"google/chrome",
		"google/chrome-beta",
		"google/chrome-unstable",
		"microsoft/msedge",
		"microsoft/msedge-beta",
		"brave.com/brave",
		"vivaldi",
	} {
		out = append(out, bundledPlace("/opt", vendor))
	}
	for _, lib := range []string{"/usr/lib", "/usr/lib64"} {
		for _, vendor := range []string{"chromium", "chromium-browser", "opera", "vivaldi"} {
			out = append(out, bundledPlace(lib, vendor))
		}
	}

	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return out
	}

	config := filepath.Join(home, ".config")
	for _, vendor := range []string{
		"google-chrome",
		"google-chrome-beta",
		"google-chrome-unstable",
		"chromium",
		"microsoft-edge",
		"microsoft-edge-beta",
		"BraveSoftware/Brave-Browser",
		"vivaldi",
		"opera",
	} {
		out = append(out, pointerPlace(config, vendor))
	}

	flatpak := filepath.Join(home, ".var", "app")
	for _, vendor := range []string{
		"com.google.Chrome/config/google-chrome",
		"org.chromium.Chromium/config/chromium",
		"com.microsoft.Edge/config/microsoft-edge",
		"com.brave.Browser/config/BraveSoftware/Brave-Browser",
		"com.vivaldi.Vivaldi/config/vivaldi",
	} {
		out = append(out, pointerPlace(flatpak, vendor))
	}

	for _, root := range []string{
		filepath.Join(home, ".mozilla", "firefox"),
		filepath.Join(home, ".librewolf"),
		filepath.Join(home, ".zen"),
		filepath.Join(home, ".waterfox"),
		filepath.Join(flatpak, "org.mozilla.firefox", ".mozilla", "firefox"),
		filepath.Join(flatpak, "io.gitlab.librewolf-community", ".librewolf"),
		filepath.Join(home, "snap", "firefox", "common", ".mozilla", "firefox"),
	} {
		out = append(out, place{kind: placeProfiles, path: root})
	}
	return out
}
