package widevine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Origin describes where a discovered Widevine CDM library came from.
type Origin int

const (
	// OriginConfigured means the CDM was named explicitly via setting or environment variable.
	OriginConfigured Origin = iota
	// OriginFetched means the CDM lives in TubeMusic's own cache store.
	OriginFetched
	// OriginInstalled means the CDM belongs to an installed browser on this machine.
	OriginInstalled
)

func (o Origin) String() string {
	switch o {
	case OriginConfigured:
		return "configured"
	case OriginFetched:
		return "fetched"
	case OriginInstalled:
		return "installed"
	default:
		return "unknown"
	}
}

// Found is a discovered Widevine CDM binary and its origin.
type Found struct {
	Path   string
	Origin Origin
}

type placeKind int

const (
	placeExact placeKind = iota
	placePointed
	placeProfiles
)

type place struct {
	kind placeKind
	path string
}

const (
	pointerFile = "latest-component-updated-widevine-cdm"
	gmpPref     = `user_pref("media.gmp-widevinecdm.version",`
)

var (
	sourceMu       sync.Mutex
	configuredPath string
	cachedFound    *Found
)

// SetConfigured sets (or clears when empty) an explicit CDM path configured by
// the application settings, taking precedence over environment variables and
// browser discovery. Calling it clears any cached discovery result.
func SetConfigured(path string) {
	sourceMu.Lock()
	configuredPath = strings.TrimSpace(path)
	cachedFound = nil
	sourceMu.Unlock()
}

// ResetCache forgets any previously cached discovery result so the next Find
// searches again.
func ResetCache() {
	sourceMu.Lock()
	cachedFound = nil
	sourceMu.Unlock()
}

// Find returns the Widevine CDM this process should use, or nil when none is
// found. Positive results are cached; negative results search again on the
// next call so a newly installed browser or configured path is picked up.
func Find() *Found {
	sourceMu.Lock()
	if cachedFound != nil {
		cp := *cachedFound
		sourceMu.Unlock()
		return &cp
	}
	explicit := configuredPath
	sourceMu.Unlock()

	found := search(explicit)
	if found == nil {
		return nil
	}

	sourceMu.Lock()
	if cachedFound == nil {
		cp := *found
		cachedFound = &cp
	}
	cp := *cachedFound
	sourceMu.Unlock()
	return &cp
}

func search(explicit string) *Found {
	if p := configuredWith(explicit); p != "" {
		return &Found{Path: p, Origin: OriginConfigured}
	}
	if p := Stored(); p != "" {
		return &Found{Path: p, Origin: OriginFetched}
	}
	if p := Installed(); p != "" {
		return &Found{Path: p, Origin: OriginInstalled}
	}
	return nil
}

// Configured returns the explicitly configured CDM path (from SetConfigured,
// TUBEMUSIC_WIDEVINE_CDM, or SONORA_WIDEVINE_CDM) if it names an existing file.
func Configured() string {
	sourceMu.Lock()
	explicit := configuredPath
	sourceMu.Unlock()
	return configuredWith(explicit)
}

func configuredWith(explicit string) string {
	for _, candidate := range []string{
		explicit,
		strings.TrimSpace(os.Getenv(EnvCDMPath)),
		strings.TrimSpace(os.Getenv(EnvLegacyCDMPath)),
	} {
		if candidate != "" && isFile(candidate) {
			return candidate
		}
	}
	return ""
}

// Store returns TubeMusic's own Widevine cache directory
// (<UserCacheDir>/tubemusic/widevine).
func Store() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "tubemusic", "widevine")
}

// Stored returns the newest Widevine CDM present inside Store(), or empty.
func Stored() string {
	return storedIn(Store())
}

func storedIn(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var bestPath string
	var bestVer []uint64
	for _, e := range entries {
		candidate := filepath.Join(dir, e.Name(), Library)
		if !isFile(candidate) {
			continue
		}
		ver := versionOf(candidate)
		if bestPath == "" || compareVersion(ver, bestVer) > 0 {
			bestPath = candidate
			bestVer = ver
		}
	}
	return bestPath
}

// Installed searches installed browsers for a Widevine CDM by statting exact
// known paths, Chromium pointer files, and Firefox profile prefs (never walking
// arbitrary directories). Returns empty when browser discovery is disabled via
// TUBEMUSIC_WIDEVINE_SKIP_BROWSERS or SONORA_WIDEVINE_SKIP_BROWSERS.
func Installed() string {
	if os.Getenv(EnvSkipBrowsers) != "" || os.Getenv(EnvLegacySkipBrowsers) != "" {
		return ""
	}
	if archTag == "" {
		return ""
	}
	for _, pl := range places() {
		if p := look(pl); p != "" {
			return p
		}
	}
	return ""
}

func look(pl place) string {
	switch pl.kind {
	case placeExact:
		if isFile(pl.path) {
			return pl.path
		}
	case placePointed:
		return pointed(pl.path)
	case placeProfiles:
		for _, prof := range profiles(pl.path) {
			if p := gmp(prof); p != "" {
				return p
			}
		}
	}
	return ""
}

func component() string {
	return filepath.Join("_platform_specific", osTag+"_"+archTag, Library)
}

func pointerPlace(base string, parts ...string) place {
	elems := append([]string{base}, parts...)
	elems = append(elems, "WidevineCdm")
	return place{kind: placePointed, path: filepath.Join(elems...)}
}

// pointed reads a Chromium-family browser's WidevineCdm pointer file and
// resolves the platform-specific library beneath the referenced directory.
func pointed(folder string) string {
	data, err := os.ReadFile(filepath.Join(folder, pointerFile))
	if err != nil {
		return ""
	}
	var ptr struct {
		Path string `json:"Path"`
	}
	if err := json.Unmarshal(data, &ptr); err != nil || ptr.Path == "" {
		return ""
	}
	candidate := filepath.Join(ptr.Path, component())
	if isFile(candidate) {
		return candidate
	}
	return ""
}

// profiles parses a Firefox-family profiles.ini and returns all profile paths.
func profiles(root string) []string {
	data, err := os.ReadFile(filepath.Join(root, "profiles.ini"))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		val, ok := strings.CutPrefix(line, "Path=")
		if !ok || val == "" {
			continue
		}
		if filepath.IsAbs(val) {
			out = append(out, val)
		} else {
			out = append(out, filepath.Join(root, val))
		}
	}
	return out
}

// gmp reads a Firefox-family profile's prefs.js for the unpacked Widevine GMP
// version and checks the exact library path beneath gmp-widevinecdm/<version>.
func gmp(profile string) string {
	data, err := os.ReadFile(filepath.Join(profile, "prefs.js"))
	if err != nil {
		return ""
	}
	var release string
	for _, line := range strings.Split(string(data), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), gmpPref)
		if !ok {
			continue
		}
		parts := strings.SplitN(rest, `"`, 3)
		if len(parts) < 3 {
			continue
		}
		if _, ok := parseVersion(parts[1]); ok {
			release = parts[1]
			break
		}
	}
	if release == "" {
		return ""
	}
	candidate := filepath.Join(profile, "gmp-widevinecdm", release, Library)
	if isFile(candidate) {
		return candidate
	}
	return ""
}

// versionOf extracts the version from the deepest numeric dotted path component.
func versionOf(path string) []uint64 {
	cleaned := filepath.Clean(path)
	for {
		base := filepath.Base(cleaned)
		if v, ok := parseVersion(base); ok {
			return v
		}
		parent := filepath.Dir(cleaned)
		if parent == cleaned {
			return nil
		}
		cleaned = parent
	}
}

// parseVersion parses a dotted numeric version string with at least two segments.
func parseVersion(name string) ([]uint64, bool) {
	parts := strings.Split(name, ".")
	if len(parts) < 2 {
		return nil, false
	}
	out := make([]uint64, len(parts))
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

func compareVersion(a, b []uint64) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	default:
		return 0
	}
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}
