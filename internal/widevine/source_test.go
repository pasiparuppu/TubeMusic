package widevine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseVersionAndCompare(t *testing.T) {
	v1, ok := parseVersion("4.10.2710.0")
	if !ok || !reflect.DeepEqual(v1, []uint64{4, 10, 2710, 0}) {
		t.Fatalf("parseVersion(4.10.2710.0) = (%v, %v)", v1, ok)
	}
	v2, ok := parseVersion("4.10.2830.0")
	if !ok {
		t.Fatal("parseVersion(4.10.2830.0) failed")
	}
	if compareVersion(v1, v2) >= 0 {
		t.Fatalf("expected %v < %v", v1, v2)
	}
	for _, bad := range []string{"", "4", "4.10.beta", "../4.10.1.0", "abc"} {
		if _, ok := parseVersion(bad); ok {
			t.Fatalf("parseVersion(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestPointedDiscovery(t *testing.T) {
	if archTag == "" {
		t.Skip("no archTag on this architecture")
	}
	root := t.TempDir()
	versionDir := filepath.Join(root, "4.10.2830.0")
	libPath := filepath.Join(versionDir, component())
	if err := os.MkdirAll(filepath.Dir(libPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(libPath, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}

	ptrData, _ := json.Marshal(map[string]string{"Path": versionDir})
	if err := os.WriteFile(filepath.Join(root, pointerFile), ptrData, 0o644); err != nil {
		t.Fatal(err)
	}

	if got := pointed(root); got != libPath {
		t.Fatalf("pointed(%q) = %q, want %q", root, got, libPath)
	}
	// Missing pointer returns empty.
	if got := pointed(t.TempDir()); got != "" {
		t.Fatalf("pointed(empty) = %q, want empty", got)
	}
}

func TestProfilesAndGMPDiscovery(t *testing.T) {
	root := t.TempDir()
	absProf := t.TempDir()
	relProf := filepath.Join(root, "Profiles", "abc.default-release")

	ini := "[Profile0]\nName=default\nIsRelative=1\nPath=Profiles/abc.default-release\n\n[Profile1]\nName=custom\nIsRelative=0\nPath=" + absProf + "\n"
	if err := os.WriteFile(filepath.Join(root, "profiles.ini"), []byte(ini), 0o644); err != nil {
		t.Fatal(err)
	}

	got := profiles(root)
	want := []string{relProf, absProf}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("profiles = %v, want %v", got, want)
	}

	// Valid GMP version in prefs.js
	if err := os.MkdirAll(filepath.Join(relProf, "gmp-widevinecdm", "4.10.2830.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	libPath := filepath.Join(relProf, "gmp-widevinecdm", "4.10.2830.0", Library)
	if err := os.WriteFile(libPath, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	prefs := "user_pref(\"foo\", true);\nuser_pref(\"media.gmp-widevinecdm.version\", \"4.10.2830.0\");\n"
	if err := os.WriteFile(filepath.Join(relProf, "prefs.js"), []byte(prefs), 0o644); err != nil {
		t.Fatal(err)
	}
	if p := gmp(relProf); p != libPath {
		t.Fatalf("gmp = %q, want %q", p, libPath)
	}

	// Path traversal attempt in prefs.js must be refused.
	badProf := t.TempDir()
	badPrefs := "user_pref(\"media.gmp-widevinecdm.version\", \"../../evil\");\n"
	if err := os.WriteFile(filepath.Join(badProf, "prefs.js"), []byte(badPrefs), 0o644); err != nil {
		t.Fatal(err)
	}
	if p := gmp(badProf); p != "" {
		t.Fatalf("gmp accepted traversal path: %q", p)
	}
}

func TestStoredInPicksNewestVersion(t *testing.T) {
	dir := t.TempDir()
	for _, ver := range []string{"4.10.2557.0", "4.10.2830.0", "4.10.2710.0"} {
		p := filepath.Join(dir, ver, Library)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("fake"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := filepath.Join(dir, "4.10.2830.0", Library)
	if got := storedIn(dir); got != want {
		t.Fatalf("storedIn = %q, want %q", got, want)
	}
}

func TestConfiguredAndSkipBrowsers(t *testing.T) {
	t.Cleanup(func() {
		SetConfigured("")
		ResetCache()
	})
	fakeLib := filepath.Join(t.TempDir(), Library)
	if err := os.WriteFile(fakeLib, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvCDMPath, fakeLib)
	SetConfigured("")
	f := Find()
	if f == nil || f.Path != fakeLib || f.Origin != OriginConfigured {
		t.Fatalf("Find with env = %+v, want %q Configured", f, fakeLib)
	}

	// Explicit SetConfigured overrides env var.
	explicitLib := filepath.Join(t.TempDir(), Library)
	if err := os.WriteFile(explicitLib, []byte("fake2"), 0o644); err != nil {
		t.Fatal(err)
	}
	SetConfigured(explicitLib)
	f = Find()
	if f == nil || f.Path != explicitLib || f.Origin != OriginConfigured {
		t.Fatalf("Find with SetConfigured = %+v, want %q", f, explicitLib)
	}

	// Skip browsers env var suppresses Installed().
	t.Setenv(EnvSkipBrowsers, "1")
	if got := Installed(); got != "" {
		t.Fatalf("Installed with %s=1 = %q, want empty", EnvSkipBrowsers, got)
	}
}
