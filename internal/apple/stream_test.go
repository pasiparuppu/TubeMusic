package apple

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"bitchord/internal/music"
	"bitchord/internal/widevine"
)

const testCENCPlaylist = `#EXTM3U
#EXT-X-VERSION:6
#EXT-X-TARGETDURATION:6
#EXT-X-MAP:URI="audio.mp4"
#EXT-X-KEY:METHOD=ISO-23001-7,URI="data:;base64,AAAAABozqhkAHa+aTGXMNg=="
#EXTINF:6.00000,
#EXT-X-BYTERANGE:12345@0
audio.mp4
#EXT-X-ENDLIST
`

const testFairPlayPlaylist = `#EXTM3U
#EXT-X-MAP:URI="audio.mp4"
#EXT-X-KEY:METHOD=SAMPLE-AES,URI="skd://itunes.apple.com/P000000000/s1/e1",KEYFORMAT="com.apple.streamingkeydelivery",KEYFORMATVERSIONS="1"
#EXT-X-ENDLIST
`

func TestParsePlaylist(t *testing.T) {
	mediaURL, keyURI, err := parsePlaylist(testCENCPlaylist, "https://aod.itunes.apple.com/x/y/playlist.m3u8")
	if err != nil {
		t.Fatalf("parsePlaylist CENC error: %v", err)
	}
	if mediaURL != "https://aod.itunes.apple.com/x/y/audio.mp4" {
		t.Fatalf("mediaURL = %q", mediaURL)
	}
	if keyURI != "data:;base64,AAAAABozqhkAHa+aTGXMNg==" {
		t.Fatalf("keyURI = %q", keyURI)
	}

	// Widevine KEYFORMAT variant.
	wvPlaylist := "#EXTM3U\n#EXT-X-MAP:URI=\"https://cdn.example/track.mp4\"\n" +
		`#EXT-X-KEY:METHOD=SAMPLE-AES-CTR,KEYFORMAT="` + widevine.KeyFormat + `",URI="data:;base64,AAAAABozqhkAHa+aTGXMNg=="` + "\n"
	mediaURL, keyURI, err = parsePlaylist(wvPlaylist, "https://x/y/p.m3u8")
	if err != nil {
		t.Fatalf("parsePlaylist Widevine KEYFORMAT error: %v", err)
	}
	if mediaURL != "https://cdn.example/track.mp4" || keyURI != "data:;base64,AAAAABozqhkAHa+aTGXMNg==" {
		t.Fatalf("got (%q, %q)", mediaURL, keyURI)
	}

	// FairPlay playlist must be refused with ErrUnavailable.
	if _, _, err := parsePlaylist(testFairPlayPlaylist, "https://x/y/p.m3u8"); !errors.Is(err, music.ErrUnavailable) {
		t.Fatalf("FairPlay playlist err = %v, want ErrUnavailable", err)
	}
}

func TestSelectAsset(t *testing.T) {
	song := &webPlaybackSong{
		Assets: []webPlaybackAsset{
			{Flavor: "32:cbcp64", URL: "https://x/cbcp.m3u8"},
			{Flavor: flavorHigh, URL: "https://x/256.m3u8"},
			{Flavor: flavorStandard, URL: "https://x/64.m3u8"},
		},
	}
	sel, err := selectAsset(song, "high")
	if err != nil || sel.flavor != flavorHigh || sel.url != "https://x/256.m3u8" || sel.plain {
		t.Fatalf("selectAsset(high) = (%+v, %v)", sel, err)
	}
	sel, err = selectAsset(song, "standard")
	if err != nil || sel.flavor != flavorStandard || sel.url != "https://x/64.m3u8" {
		t.Fatalf("selectAsset(standard) = (%+v, %v)", sel, err)
	}

	// Fallback when preferred flavor is absent.
	onlyStd := &webPlaybackSong{Assets: []webPlaybackAsset{{Flavor: flavorStandard, URL: "https://x/64.m3u8"}}}
	sel, err = selectAsset(onlyStd, "high")
	if err != nil || sel.flavor != flavorStandard {
		t.Fatalf("fallback selectAsset = (%+v, %v)", sel, err)
	}

	// Plain unencrypted upload.
	plainSong := &webPlaybackSong{Assets: []webPlaybackAsset{{Flavor: "item:audio", URL: "https://x/upload.m4a"}}}
	sel, err = selectAsset(plainSong, "high")
	if err != nil || !sel.plain || sel.url != "https://x/upload.m4a" {
		t.Fatalf("plain selectAsset = (%+v, %v)", sel, err)
	}

	// FairPlay-only refused.
	fpSong := &webPlaybackSong{Assets: []webPlaybackAsset{{Flavor: "32:cbcp64", URL: "https://x/cbcp.m3u8"}}}
	if _, err := selectAsset(fpSong, "high"); !errors.Is(err, music.ErrUnavailable) {
		t.Fatalf("cbcp-only err = %v, want ErrUnavailable", err)
	}
	hlsSong := &webPlaybackSong{HLSPlaylistURL: "https://x/master.m3u8"}
	if _, err := selectAsset(hlsSong, "high"); !errors.Is(err, music.ErrUnavailable) {
		t.Fatalf("hls-playlist-url err = %v, want ErrUnavailable", err)
	}
}

// fakeDecryptor implements decryptor using deterministic XOR with keyID[0]^iv[0]
// so end-to-end fMP4 unlocking & sample decryption can be verified without a real CDM.
type fakeDecryptor struct {
	gotPSSH    []byte
	gotLicense []byte
	decrypts   int
}

func (f *fakeDecryptor) Challenge(initData []byte) ([]byte, error) {
	f.gotPSSH = append([]byte(nil), initData...)
	return []byte("fake-widevine-challenge"), nil
}

func (f *fakeDecryptor) Accept(license []byte) error {
	f.gotLicense = append([]byte(nil), license...)
	return nil
}

func (f *fakeDecryptor) Decrypt(data, keyID, iv []byte, subs []widevine.Subsample) ([]byte, error) {
	f.decrypts++
	out := make([]byte, len(data))
	mask := keyID[0] ^ iv[0]
	for i, b := range data {
		out[i] = b ^ mask
	}
	return out, nil
}

func (f *fakeDecryptor) Close() {}

func testMakeBox(kind string, body []byte) []byte {
	out := make([]byte, 0, len(body)+8)
	out = binary.BigEndian.AppendUint32(out, uint32(len(body)+8))
	out = append(out, kind...)
	out = append(out, body...)
	return out
}

func testBuildEncryptedFMP4(keyByte byte, samples [][]byte) ([]byte, []byte) {
	// Init segment with enca sample entry.
	tenc := testMakeBox("tenc", []byte{0, 0, 0, 0, 0, 0, 1, 16, 0})
	sinf := testMakeBox("sinf", testMakeBox("schi", tenc))
	enca := testMakeBox("enca", append(make([]byte, 28), sinf...))
	stsd := testMakeBox("stsd", append([]byte{0, 0, 0, 0, 0, 0, 0, 1}, enca...))
	minf := testMakeBox("minf", testMakeBox("stbl", stsd))
	mdhdBody := make([]byte, 12)
	mdhdBody = binary.BigEndian.AppendUint32(mdhdBody, 44100)
	mdhdBody = append(mdhdBody, make([]byte, 8)...)
	mdia := testMakeBox("mdia", append(testMakeBox("mdhd", mdhdBody), minf...))
	tkhdBody := make([]byte, 12)
	tkhdBody = binary.BigEndian.AppendUint32(tkhdBody, 1)
	tkhdBody = append(tkhdBody, make([]byte, 60)...)
	trak := testMakeBox("trak", append(testMakeBox("tkhd", tkhdBody), mdia...))
	initSeg := append(testMakeBox("ftyp", []byte("isom")), testMakeBox("moov", trak)...)

	// Build fragment: encrypt each sample with XOR(keyByte ^ iv[0]).
	tfhd := testMakeBox("tfhd", binary.BigEndian.AppendUint32([]byte{0, 0, 0, 0}, 1))
	tfdt := testMakeBox("tfdt", binary.BigEndian.AppendUint32([]byte{0, 0, 0, 0}, 0))
	sencBody := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 0}, uint32(len(samples)))
	trunBody := []byte{0, 0, 0x02, 0x01}
	trunBody = binary.BigEndian.AppendUint32(trunBody, uint32(len(samples)))
	offsetPos := len(trunBody)
	trunBody = binary.BigEndian.AppendUint32(trunBody, 0)

	var cipherPayload, plainPayload []byte
	for i, plain := range samples {
		var iv [16]byte
		iv[0] = byte(i + 0x10)
		sencBody = append(sencBody, iv[:]...)
		trunBody = binary.BigEndian.AppendUint32(trunBody, uint32(len(plain)))
		mask := keyByte ^ iv[0]
		for _, b := range plain {
			cipherPayload = append(cipherPayload, b^mask)
		}
		plainPayload = append(plainPayload, plain...)
	}
	senc := testMakeBox("senc", sencBody)
	trun := testMakeBox("trun", trunBody)
	traf := testMakeBox("traf", append(append(append(tfhd, tfdt...), senc...), trun...))
	moof := testMakeBox("moof", traf)
	at := len(moof) - len(trun) + 8 + offsetPos
	binary.BigEndian.PutUint32(moof[at:at+4], uint32(len(moof)+8))

	encrypted := append(append(append([]byte(nil), initSeg...), moof...), testMakeBox("mdat", cipherPayload)...)
	return encrypted, plainPayload
}

func TestStreamEndToEndEncryptedRelayAndAuth(t *testing.T) {
	keyID := bytes.Repeat([]byte{0x5a}, 16)
	keyB64 := base64.StdEncoding.EncodeToString(keyID)
	plainSamples := [][]byte{
		[]byte("HELLO-AAC-FRAME-1!"),
		[]byte("SECOND-DECRYPTED-AUDIO-SAMPLE!!"),
	}
	encryptedFMP4, wantPlainPayload := testBuildEncryptedFMP4(keyID[0], plainSamples)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/webPlayback":
			if r.Header.Get("x-apple-music-user-token") != "user-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"songList": []any{
					map[string]any{
						"songId": "999",
						"assets": []any{
							map[string]any{"flavor": flavorHigh, "URL": srvURL + "/media/playlist.m3u8"},
						},
					},
				},
			})
		case "/media/playlist.m3u8":
			w.Write([]byte("#EXTM3U\n#EXT-X-MAP:URI=\"audio.mp4\"\n#EXT-X-KEY:METHOD=ISO-23001-7,URI=\"data:;base64," + keyB64 + "\"\n"))
		case "/license":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["key-system"] != "com.widevine.alpha" || body["adamId"] != "999" {
				t.Errorf("unexpected license body: %+v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"license": base64.StdEncoding.EncodeToString([]byte("fake-license-bytes")),
			})
		case "/media/audio.mp4":
			w.Write(encryptedFMP4)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	src, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	src.c.http = srv.Client()
	src.c.playbackURL = srv.URL + "/webPlayback"
	src.c.licenseURL = srv.URL + "/license"
	src.c.bearer.token = "test-bearer-jwt"
	src.c.setUserToken("user-tok")

	fake := &fakeDecryptor{}
	src.openCDMFunc = func() (decryptor, error) { return fake, nil }

	st, err := src.Stream("999", "high")
	if err != nil {
		t.Fatalf("Stream() error: %v", err)
	}
	if !st.Confidential {
		t.Fatal("encrypted Apple Music stream MUST set Confidential: true")
	}
	if st.Type != "m4a" || st.Quality != "high" || st.BitRate != 256 {
		t.Fatalf("unexpected stream metadata: %+v", st)
	}
	if st.Headers[streamTokenHeader] == "" {
		t.Fatal("missing loopback stream auth token header")
	}
	if !bytes.Equal(fake.gotLicense, []byte("fake-license-bytes")) {
		t.Fatalf("CDM did not receive license: %q", fake.gotLicense)
	}

	// Request without auth token must receive 403 Forbidden.
	unauthRes, err := http.Get(st.URL)
	if err != nil {
		t.Fatal(err)
	}
	unauthRes.Body.Close()
	if unauthRes.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthenticated relay status = %d, want 403", unauthRes.StatusCode)
	}

	// Authenticated GET receives unlocked (mp4a) init + decrypted mdat samples.
	req, _ := http.NewRequest(http.MethodGet, st.URL, nil)
	for k, v := range st.Headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("relay status = %d, want 200", res.StatusCode)
	}
	clearStream, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(clearStream) != len(encryptedFMP4) {
		t.Fatalf("clearStream len = %d, want %d", len(clearStream), len(encryptedFMP4))
	}
	if bytes.Contains(clearStream, []byte("enca")) {
		t.Fatal("relayed init segment still contains enca instead of mp4a")
	}
	if !bytes.Contains(clearStream, []byte("mp4a")) {
		t.Fatal("relayed init segment does not contain mp4a")
	}
	if !bytes.Contains(clearStream, wantPlainPayload) {
		t.Fatalf("relayed stream does not contain decrypted samples %q", wantPlainPayload)
	}
	if fake.decrypts != 2 {
		t.Fatalf("decrypt calls = %d, want 2", fake.decrypts)
	}
}

func TestStreamLicenseRefusalAndPlainUpload(t *testing.T) {
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/webPlayback":
			var reqBody map[string]string
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			if reqBody["universalLibraryId"] == "i.plain1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"songList": []any{
						map[string]any{
							"assets": []any{map[string]any{"flavor": "item:audio", "URL": srvURL + "/plain.m4a"}},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"songList": []any{
					map[string]any{
						"songId": "111",
						"assets": []any{map[string]any{"flavor": flavorHigh, "URL": srvURL + "/p.m3u8"}},
					},
				},
			})
		case "/p.m3u8":
			w.Write([]byte(testCENCPlaylist))
		case "/license":
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": -1004})
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	src, _ := New(t.TempDir(), nil)
	src.c.http = srv.Client()
	src.c.playbackURL = srv.URL + "/webPlayback"
	src.c.licenseURL = srv.URL + "/license"
	src.c.bearer.token = "tok"
	src.c.setUserToken("utok")
	src.openCDMFunc = func() (decryptor, error) { return &fakeDecryptor{}, nil }

	// License errorCode != 0 must fail cleanly with ErrUnavailable.
	if _, err := src.Stream("111", "high"); !errors.Is(err, music.ErrUnavailable) {
		t.Fatalf("refused license err = %v, want ErrUnavailable", err)
	}

	// Plain unencrypted upload streams directly without DRM.
	st, err := src.Stream("i.plain1", "high")
	if err != nil {
		t.Fatalf("plain upload error: %v", err)
	}
	if st.URL != srv.URL+"/plain.m4a" || st.Confidential {
		t.Fatalf("plain upload stream = %+v", st)
	}
}
