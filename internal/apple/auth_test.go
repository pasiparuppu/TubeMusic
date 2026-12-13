package apple

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeTestJWT(exp time.Time) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"ES256","kid":"TESTKEY1234"}`))
	claims, _ := json.Marshal(map[string]any{
		"iss": "APPLE12345",
		"iat": time.Now().Unix(),
		"exp": exp.Unix(),
		"sub": strings.Repeat("x", 40),
	})
	pay := base64.RawURLEncoding.EncodeToString(claims)
	sig := strings.Repeat("a", 64)
	return hdr + "." + pay + "." + sig
}

func TestParseUserToken(t *testing.T) {
	got, err := parseUserToken("geo=US; media-user-token=AbCd123==; s_vi=x")
	if err != nil || got != "AbCd123==" {
		t.Fatalf("parseUserToken(header) = (%q, %v), want AbCd123==", got, err)
	}
	got, err = parseUserToken("  AbCd123==  ")
	if err != nil || got != "AbCd123==" {
		t.Fatalf("parseUserToken(bare) = (%q, %v), want AbCd123==", got, err)
	}
	got, err = parseUserToken("media-user-token=TokVal==")
	if err != nil || got != "TokVal==" {
		t.Fatalf("parseUserToken(pair) = (%q, %v), want TokVal==", got, err)
	}
	for _, bad := range []string{"", "   ", "geo=US; s_vi=x", "media-user-token="} {
		if _, err := parseUserToken(bad); err == nil {
			t.Fatalf("parseUserToken(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestExtractBundleAndJWT(t *testing.T) {
	html := `<script src="/assets/index~abc123def.js" type="module"></script>`
	if got := extractBundle(html); got != "/assets/index~abc123def.js" {
		t.Fatalf("extractBundle = %q", got)
	}
	if got := extractBundle(`<html></html>`); got != "" {
		t.Fatalf("extractBundle(empty) = %q", got)
	}
	if got := extractBundle(`<script src="/assets/index~a/b.js">`); got != "" {
		t.Fatalf("extractBundle(nested slash) = %q, want empty", got)
	}

	tok := "eyJ" + strings.Repeat("a", 40) + "." + strings.Repeat("b", 40) + "." + strings.Repeat("c", 40)
	body := `var x="eyJshort.a.b", token="` + tok + `";`
	if got := extractJWT(body); got != tok {
		t.Fatalf("extractJWT = %q, want %q", got, tok)
	}
	if got := extractJWT("no token here"); got != "" {
		t.Fatalf("extractJWT(none) = %q", got)
	}
}

func TestBearerStoreScrapeAndDiskCache(t *testing.T) {
	t.Setenv(envBearer, "")
	t.Setenv(envLegacyBearer, "")

	freshJWT := makeTestJWT(time.Now().Add(30 * 24 * time.Hour))
	var pageHits, scriptHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			pageHits++
			w.Write([]byte(`<html><script src="/assets/index~deadbeef.js"></script></html>`))
		case "/assets/index~deadbeef.js":
			scriptHits++
			w.Write([]byte(`const devToken="` + freshJWT + `";`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	bs := newBearerStore(dir, srv.Client())
	bs.pageURL = srv.URL + "/"

	tok, err := bs.get()
	if err != nil || tok != freshJWT {
		t.Fatalf("bs.get() = (%q, %v)", tok, err)
	}
	if pageHits != 1 || scriptHits != 1 {
		t.Fatalf("hits = (%d, %d), want (1, 1)", pageHits, scriptHits)
	}

	// Second store reading from disk cache should not hit network.
	bs2 := newBearerStore(dir, srv.Client())
	bs2.pageURL = srv.URL + "/"
	tok2, err := bs2.get()
	if err != nil || tok2 != freshJWT {
		t.Fatalf("bs2.get() = (%q, %v)", tok2, err)
	}
	if pageHits != 1 || scriptHits != 1 {
		t.Fatalf("disk cache was bypassed: hits = (%d, %d)", pageHits, scriptHits)
	}

	// Token expiring within 7 days must be re-scraped.
	expiringJWT := makeTestJWT(time.Now().Add(24 * time.Hour))
	data, _ := json.Marshal(keptBearer{Token: expiringJWT})
	if err := os.WriteFile(filepath.Join(dir, bearerFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	bs3 := newBearerStore(dir, srv.Client())
	bs3.pageURL = srv.URL + "/"
	tok3, err := bs3.get()
	if err != nil || tok3 != freshJWT {
		t.Fatalf("bs3.get() = (%q, %v)", tok3, err)
	}
	if pageHits != 2 {
		t.Fatalf("expected re-scrape for soon-expiring token, pageHits = %d", pageHits)
	}

	// Env override takes precedence over everything.
	t.Setenv(envBearer, "env-jwt-override")
	if got, err := bs3.get(); err != nil || got != "env-jwt-override" {
		t.Fatalf("env override = (%q, %v)", got, err)
	}
}
