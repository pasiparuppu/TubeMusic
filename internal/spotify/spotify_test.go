package spotify

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bitchord/internal/music"
)

// --- Protobuf & Base62 tests ---

func TestProtoWireRoundTrip(t *testing.T) {
	var w protoWriter
	w.uint64(1, 0)
	w.uint64(2, 124200290)
	w.sint32(3, -42)
	w.sint32(4, 123456)
	w.bool(5, true)
	w.bool(6, false)
	w.str(7, "hello spotify")
	w.rawBytes(8, []byte{0xde, 0xad, 0xbe, 0xef})
	w.packedInt32(9, []int32{1, 3, 21, 24})
	w.float64(10, 128.5)
	w.msg(11, func(sub *protoWriter) {
		sub.str(1, "k")
		sub.str(2, "v")
	})

	var (
		u1, u2     uint64
		s3, s4     int32
		b5, b6     bool
		gotStr     string
		gotBytes   []byte
		gotPacked  []int32
		gotFloat   float64
		mapK, mapV string
	)
	err := decodeProto(w.bytes(), func(f protoField) error {
		switch f.num {
		case 1:
			u1 = f.u64
		case 2:
			u2 = f.u64
		case 3:
			s3 = f.sint32()
		case 4:
			s4 = f.sint32()
		case 5:
			b5 = f.bool()
		case 6:
			b6 = f.bool()
		case 7:
			gotStr = f.str()
		case 8:
			gotBytes = f.data
		case 9:
			var derr error
			gotPacked, derr = decodePackedInt32(f, gotPacked)
			return derr
		case 10:
			gotFloat = f.float64()
		case 11:
			var derr error
			mapK, mapV, derr = decodeMapStringString(f.data)
			return derr
		}
		return nil
	})
	if err != nil {
		t.Fatalf("decodeProto: %v", err)
	}
	if u1 != 0 || u2 != 124200290 || s3 != -42 || s4 != 123456 || !b5 || b6 {
		t.Fatalf("scalar mismatch: %d %d %d %d %v %v", u1, u2, s3, s4, b5, b6)
	}
	if gotStr != "hello spotify" || !bytes.Equal(gotBytes, []byte{0xde, 0xad, 0xbe, 0xef}) {
		t.Fatalf("bytes/str mismatch: %q %x", gotStr, gotBytes)
	}
	if len(gotPacked) != 4 || gotPacked[0] != 1 || gotPacked[3] != 24 {
		t.Fatalf("packed mismatch: %v", gotPacked)
	}
	if gotFloat != 128.5 || mapK != "k" || mapV != "v" {
		t.Fatalf("float/map mismatch: %v %q=%q", gotFloat, mapK, mapV)
	}

	// Truncated message should fail cleanly.
	if err := decodeProto([]byte{0x0a, 0x10, 0x01, 0x02}, func(protoField) error { return nil }); err == nil {
		t.Fatal("expected error for truncated bytes field")
	}
}

func TestBase62GIDConversion(t *testing.T) {
	// Matches spotifyapis/src/id.rs tests.
	cases := [][16]byte{
		{},
		{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80},
		{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
	}
	for _, gid := range cases {
		id, ok := encodeBase62(gid[:])
		if !ok || len(id) != 22 {
			t.Fatalf("encodeBase62(%x) failed: %q %v", gid, id, ok)
		}
		got, ok := decodeBase62(id)
		if !ok || got != gid {
			t.Fatalf("roundtrip mismatch for %x -> %q -> %x (%v)", gid, id, got, ok)
		}
	}
	if zero, _ := encodeBase62(make([]byte, 16)); zero != "0000000000000000000000" {
		t.Fatalf("zero gid = %q", zero)
	}
	// Real Spotify track ID round-trip.
	realID := "4cOdK2wGLETKBW3PvgPWqT"
	gid, ok := decodeBase62(realID)
	if !ok {
		t.Fatalf("decodeBase62(%q) failed", realID)
	}
	if back, ok := encodeBase62(gid[:]); !ok || back != realID {
		t.Fatalf("encodeBase62 roundtrip = %q, want %q", back, realID)
	}
	// Overflow and invalid input rejections.
	if _, ok := decodeBase62("ZZZZZZZZZZZZZZZZZZZZZZ"); ok {
		t.Fatal("expected overflow rejection")
	}
	if _, ok := decodeBase62("100000000000000000000!"); ok {
		t.Fatal("expected invalid char rejection")
	}
	if _, ok := decodeBase62("short"); ok {
		t.Fatal("expected wrong length rejection")
	}
	if _, ok := encodeBase62([]byte{1, 2, 3}); ok {
		t.Fatal("expected wrong gid length rejection")
	}
}

func TestImageHelpers(t *testing.T) {
	hexID := strings.Repeat("ab", 20)
	if got := playlistImageURL("spotify:image:" + hexID); got != imageCDN+hexID {
		t.Fatalf("spotify:image = %q", got)
	}
	mosaic := "spotify:mosaic:" + strings.Join([]string{hexID, hexID, hexID, hexID}, ":")
	if got := playlistImageURL(mosaic); got != "https://mosaic.scdn.co/640/"+strings.Repeat(hexID, 4) {
		t.Fatalf("spotify:mosaic = %q", got)
	}
	if got := playlistImageURL("javascript:alert(1)"); got != "" {
		t.Fatalf("non-http image accepted: %q", got)
	}
}

// --- Shannon stream cipher tests ---

func TestShannonReferenceVector(t *testing.T) {
	// Known test vector matching Rust `shannon` crate (0.2.0).
	key := []byte{0x65, 0x87, 0xd8, 0x8f, 0x6c, 0x32, 0x9d, 0x8a, 0xe4, 0x6b}
	plain := []byte("My secret message")
	wantCipher := []byte{0x91, 0x9d, 0xa9, 0xb6, 0x29, 0xfc, 0x9c, 0xdd, 0x17, 0x8c, 0x15, 0x31, 0x9a, 0xae, 0xcc, 0x6e, 0xd4}
	wantMAC := []byte{0xbe, 0x7b, 0xef, 0x39, 0xee, 0xfe, 0x54, 0xfd, 0x8d, 0xb0, 0xbc, 0x6f, 0xd5, 0x30, 0x35, 0x19}

	buf := append([]byte(nil), plain...)
	enc := newShannon(key)
	enc.encrypt(buf)
	if !bytes.Equal(buf, wantCipher) {
		t.Fatalf("ciphertext =\n  %x\nwant:\n  %x", buf, wantCipher)
	}
	mac := make([]byte, 16)
	enc.finish(mac)
	if !bytes.Equal(mac, wantMAC) {
		t.Fatalf("mac =\n  %x\nwant:\n  %x", mac, wantMAC)
	}

	dec := newShannon(key)
	dec.decrypt(buf)
	if !bytes.Equal(buf, plain) {
		t.Fatalf("decrypted = %q, want %q", buf, plain)
	}
	if err := dec.checkMAC(wantMAC); err != nil {
		t.Fatalf("checkMAC failed: %v", err)
	}

	// Tampered MAC must fail.
	badMAC := append([]byte(nil), wantMAC...)
	badMAC[0] ^= 0x01
	dec2 := newShannon(key)
	c2 := append([]byte(nil), wantCipher...)
	dec2.decrypt(c2)
	if err := dec2.checkMAC(badMAC); !errors.Is(err, errShannonMAC) {
		t.Fatalf("expected errShannonMAC, got %v", err)
	}
}

func TestShannonNonceAndSplitHeaderPayload(t *testing.T) {
	key := bytes.Repeat([]byte{0x42, 0x13, 0x37, 0x99}, 8)
	tx := newShannon(key)
	rx := newShannon(key)

	for seq, payloadLen := range []int{0, 1, 2, 3, 4, 5, 17, 64, 129} {
		payload := make([]byte, payloadLen)
		for i := range payload {
			payload[i] = byte(i*31 + seq)
		}
		frame := make([]byte, 3+payloadLen)
		frame[0] = byte(0x10 + seq)
		binary.BigEndian.PutUint16(frame[1:3], uint16(payloadLen))
		copy(frame[3:], payload)

		tx.nonceU32(uint32(seq))
		tx.encrypt(frame)
		var mac [4]byte
		tx.finish(mac[:])

		// Decrypt header (3 bytes) then payload separately, exactly as apCodec does.
		hdr := append([]byte(nil), frame[:3]...)
		body := append([]byte(nil), frame[3:]...)
		rx.nonceU32(uint32(seq))
		rx.decrypt(hdr)
		if hdr[0] != byte(0x10+seq) || int(binary.BigEndian.Uint16(hdr[1:3])) != payloadLen {
			t.Fatalf("seq %d: header mismatch: %x", seq, hdr)
		}
		rx.decrypt(body)
		if !bytes.Equal(body, payload) {
			t.Fatalf("seq %d: payload mismatch", seq)
		}
		if err := rx.checkMAC(mac[:]); err != nil {
			t.Fatalf("seq %d: checkMAC failed: %v", seq, err)
		}
	}
}

// --- AES-128-CTR & Vorbis Header tests ---

func TestMediaCTRSeekAndHeaderGain(t *testing.T) {
	var key [16]byte
	for i := range key {
		key[i] = byte(0xa0 + i)
	}

	// Build a fake Spotify Vorbis file: 167-byte header (with ReplayGain at 144) + clean Ogg payload.
	plain := make([]byte, vorbisHeaderLen+1200)
	binary.LittleEndian.PutUint32(plain[vorbisGainOffset:vorbisGainOffset+4], math.Float32bits(-6.25))
	binary.LittleEndian.PutUint32(plain[vorbisGainOffset+4:vorbisGainOffset+8], math.Float32bits(0.92))
	copy(plain[vorbisHeaderLen:], "OggS")
	for i := vorbisHeaderLen + 4; i < len(plain); i++ {
		plain[i] = byte((i * 17) ^ 0x5a)
	}

	// Encrypt whole file from offset 0.
	encCTR, err := newMediaCTR(key, 0)
	if err != nil {
		t.Fatal(err)
	}
	cipherText := make([]byte, len(plain))
	encCTR.XORKeyStream(cipherText, plain)

	// Decrypt header and parse ReplayGain.
	hdrCTR, err := newMediaCTR(key, 0)
	if err != nil {
		t.Fatal(err)
	}
	decHdr := make([]byte, vorbisHeaderLen)
	hdrCTR.XORKeyStream(decHdr, cipherText[:vorbisHeaderLen])
	gain, peak, ok := parseVorbisHeaderGain(decHdr)
	if !ok || math.Abs(gain-(-6.25)) > 1e-5 || math.Abs(peak-0.92) > 1e-5 {
		t.Fatalf("gain/peak = (%v, %v, %v)", gain, peak, ok)
	}

	// Verify CTR seeking at multiple aligned & unaligned offsets.
	for _, off := range []uint64{0, 1, 15, 16, 17, 144, vorbisHeaderLen, vorbisHeaderLen + 13, vorbisHeaderLen + 512} {
		ctr, err := newMediaCTR(key, off)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(plain)-int(off))
		ctr.XORKeyStream(got, cipherText[off:])
		if !bytes.Equal(got, plain[off:]) {
			t.Fatalf("CTR seek mismatch at offset %d", off)
		}
	}
}

// --- Mock Access Point TCP Server ---

type mockAP struct {
	addr         string
	privKey      *rsa.PrivateKey
	ln           net.Listener
	canonical    string
	productXML   string
	country      string
	loginErrCode int32 // nonzero -> send LOGIN_FAILED
	audioKey     [16]byte
	keyFailCode  uint16 // nonzero -> send KEY_FAILED with this code
	sendPing     bool

	keyRequests atomic.Int32
	gotPong     atomic.Bool
	lastToken   atomic.Value
}

func startMockAP(t *testing.T, configure func(*mockAP)) *mockAP {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &mockAP{
		addr:       ln.Addr().String(),
		privKey:    priv,
		ln:         ln,
		canonical:  "alice",
		productXML: "<product><type>premium</type></product>",
		country:    "US",
		audioKey:   [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
	}
	if configure != nil {
		configure(m)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go m.acceptLoop()
	return m
}

func (m *mockAP) acceptLoop() {
	for {
		conn, err := m.ln.Accept()
		if err != nil {
			return
		}
		go m.handleConn(conn)
	}
}

func (m *mockAP) handleConn(conn net.Conn) {
	defer conn.Close()
	// 1. Read ClientHello: [0x00, 0x04][4-byte BE total len][payload]
	var prefix [6]byte
	if _, err := io.ReadFull(conn, prefix[:]); err != nil {
		return
	}
	total := binary.BigEndian.Uint32(prefix[2:6])
	if total < 6 {
		return
	}
	helloBytes := make([]byte, total-6)
	if _, err := io.ReadFull(conn, helloBytes); err != nil {
		return
	}
	transcript := append(append([]byte(nil), prefix[:]...), helloBytes...)

	// Extract client DH public key gc.
	var gc []byte
	_ = decodeProto(helloBytes, func(f protoField) error {
		if f.num == 50 && f.wire == wireBytes {
			return decodeProto(f.data, func(uf protoField) error {
				if uf.num == 10 && uf.wire == wireBytes {
					return decodeProto(uf.data, func(df protoField) error {
						if df.num == 10 && df.wire == wireBytes {
							gc = append([]byte(nil), df.data...)
						}
						return nil
					})
				}
				return nil
			})
		}
		return nil
	})
	if len(gc) == 0 {
		return
	}

	// 2. Server DH keypair & RSA-PKCS1v15-SHA1 signature.
	var privBytes [95]byte
	_, _ = rand.Read(privBytes[:])
	serverPriv := new(big.Int).SetBytes(privBytes[:])
	serverPub := new(big.Int).Exp(apTwo, serverPriv, apPrime).Bytes()
	digest := sha1.Sum(serverPub)
	sig, err := rsa.SignPKCS1v15(rand.Reader, m.privKey, crypto.SHA1, digest[:])
	if err != nil {
		return
	}
	var resp protoWriter
	resp.msg(10, func(ch *protoWriter) {
		ch.msg(10, func(u *protoWriter) {
			u.msg(10, func(dh *protoWriter) {
				dh.rawBytes(10, serverPub)
				dh.rawBytes(30, sig)
			})
		})
	})
	respFrame := apFrame(nil, resp.bytes())
	if _, err := conn.Write(respFrame); err != nil {
		return
	}
	transcript = append(transcript, respFrame...)

	// 3. Read ClientProof and verify HMAC.
	var proofLenBuf [4]byte
	if _, err := io.ReadFull(conn, proofLenBuf[:]); err != nil {
		return
	}
	proofLen := binary.BigEndian.Uint32(proofLenBuf[:])
	if proofLen < 4 {
		return
	}
	proofBody := make([]byte, proofLen-4)
	if _, err := io.ReadFull(conn, proofBody); err != nil {
		return
	}
	var gotProof []byte
	_ = decodeProto(proofBody, func(f protoField) error {
		if f.num == 10 && f.wire == wireBytes {
			return decodeProto(f.data, func(uf protoField) error {
				if uf.num == 10 && uf.wire == wireBytes {
					return decodeProto(uf.data, func(df protoField) error {
						if df.num == 10 && df.wire == wireBytes {
							gotProof = append([]byte(nil), df.data...)
						}
						return nil
					})
				}
				return nil
			})
		}
		return nil
	})
	shared := new(big.Int).Exp(new(big.Int).SetBytes(gc), serverPriv, apPrime).Bytes()
	material := make([]byte, 0, 100)
	for i := byte(1); i <= 5; i++ {
		mac := hmac.New(sha1.New, shared)
		mac.Write(transcript)
		mac.Write([]byte{i})
		material = mac.Sum(material)
	}
	wantProofMAC := hmac.New(sha1.New, material[:20])
	wantProofMAC.Write(transcript)
	if !hmac.Equal(gotProof, wantProofMAC.Sum(nil)) {
		return
	}

	// Server tx is client rx (material[52:84]), server rx is client tx (material[20:52]).
	codec := &apCodec{
		conn: conn,
		tx:   newShannon(material[52:84]),
		rx:   newShannon(material[20:52]),
	}

	// 4. Read LOGIN packet.
	cmd, body, err := codec.readPacket(time.Now().Add(5 * time.Second))
	if err != nil || cmd != apCmdLogin {
		return
	}
	_ = decodeProto(body, func(f protoField) error {
		if f.num == 10 && f.wire == wireBytes {
			return decodeProto(f.data, func(lf protoField) error {
				if lf.num == 30 && lf.wire == wireBytes {
					m.lastToken.Store(lf.str())
				}
				return nil
			})
		}
		return nil
	})
	if m.loginErrCode != 0 {
		var w protoWriter
		w.int32(10, m.loginErrCode)
		_ = codec.writePacket(apCmdLoginFailed, w.bytes(), time.Now().Add(2*time.Second))
		return
	}
	var welcome protoWriter
	welcome.str(10, m.canonical)
	if err := codec.writePacket(apCmdWelcome, welcome.bytes(), time.Now().Add(2*time.Second)); err != nil {
		return
	}
	if m.country != "" {
		_ = codec.writePacket(apCmdCountry, []byte(m.country), time.Now().Add(2*time.Second))
	}
	if m.productXML != "" {
		_ = codec.writePacket(apCmdProduct, []byte(m.productXML), time.Now().Add(2*time.Second))
	}
	if m.sendPing {
		_ = codec.writePacket(apCmdPing, []byte{0, 0, 0, 0}, time.Now().Add(2*time.Second))
	}

	// 5. Handle packets (PONG, REQUEST_KEY).
	for {
		cmd, payload, err := codec.readPacket(time.Now().Add(5 * time.Second))
		if err != nil {
			return
		}
		switch cmd {
		case apCmdPong:
			m.gotPong.Store(true)
		case apCmdRequestKey:
			if len(payload) < 40 {
				return
			}
			m.keyRequests.Add(1)
			seq := payload[36:40]
			if m.keyFailCode != 0 {
				reply := make([]byte, 6)
				copy(reply[:4], seq)
				binary.BigEndian.PutUint16(reply[4:6], m.keyFailCode)
				_ = codec.writePacket(apCmdKeyFailed, reply, time.Now().Add(2*time.Second))
			} else {
				reply := make([]byte, 20)
				copy(reply[:4], seq)
				copy(reply[4:20], m.audioKey[:])
				_ = codec.writePacket(apCmdKey, reply, time.Now().Add(2*time.Second))
			}
		}
	}
}

func TestAccessPointHandshakeKeyAndRefusals(t *testing.T) {
	// 1. Happy path: DH-768 + RSA verify + Shannon + WELCOME + COUNTRY + PRODUCT + PING->PONG + KEY + cache hit.
	ap := startMockAP(t, func(m *mockAP) {
		m.sendPing = true
	})
	mgr := &apManager{
		cfg: &apConfig{
			serverKey:      &ap.privKey.PublicKey,
			allowAnyHost:   true,
			connectTimeout: 3 * time.Second,
			keyTimeout:     3 * time.Second,
			productWait:    2 * time.Second,
			idleTimeout:    10 * time.Second,
		},
	}
	defer mgr.close()

	var trackGID [16]byte
	var fileID [20]byte
	trackGID[0], fileID[0] = 0x11, 0x22

	got, err := mgr.audioKey(context.Background(), []string{ap.addr}, "tok-123", "alice", "dev-1", trackGID, fileID)
	if err != nil {
		t.Fatalf("audioKey: %v", err)
	}
	if got != ap.audioKey {
		t.Fatalf("key = %x, want %x", got, ap.audioKey)
	}
	if mgr.country() != "US" {
		t.Fatalf("country = %q, want US", mgr.country())
	}
	// Second request for the same (track, file) must hit in-memory cache.
	got2, err := mgr.audioKey(context.Background(), []string{ap.addr}, "tok-123", "alice", "dev-1", trackGID, fileID)
	if err != nil || got2 != ap.audioKey {
		t.Fatalf("cached audioKey failed: %v", err)
	}
	if ap.keyRequests.Load() != 1 {
		t.Fatalf("keyRequests = %d, want 1 (cached)", ap.keyRequests.Load())
	}
	// Verify PING -> PONG was handled.
	deadline := time.Now().Add(time.Second)
	for !ap.gotPong.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !ap.gotPong.Load() {
		t.Fatal("expected PONG response to AP PING")
	}

	// 2. Non-Premium account detected via PRODUCT packet.
	freeAP := startMockAP(t, func(m *mockAP) {
		m.productXML = "<product><type>free</type></product>"
	})
	freeMgr := &apManager{cfg: &apConfig{serverKey: &freeAP.privKey.PublicKey, allowAnyHost: true, productWait: 2 * time.Second}}
	defer freeMgr.close()
	if _, err := freeMgr.audioKey(context.Background(), []string{freeAP.addr}, "tok", "alice", "dev", trackGID, fileID); !errors.Is(err, errAPPremium) {
		t.Fatalf("expected errAPPremium for free account, got %v", err)
	}

	// 3. KEY_FAILED code 1 -> errAPDenied; code 2 -> errAPThrottled.
	deniedAP := startMockAP(t, func(m *mockAP) { m.keyFailCode = 1 })
	deniedMgr := &apManager{cfg: &apConfig{serverKey: &deniedAP.privKey.PublicKey, allowAnyHost: true, productWait: 2 * time.Second}}
	defer deniedMgr.close()
	if _, err := deniedMgr.audioKey(context.Background(), []string{deniedAP.addr}, "tok", "alice", "dev", trackGID, fileID); !errors.Is(err, errAPDenied) {
		t.Fatalf("expected errAPDenied, got %v", err)
	}

	throttledAP := startMockAP(t, func(m *mockAP) { m.keyFailCode = 2 })
	throttledMgr := &apManager{cfg: &apConfig{serverKey: &throttledAP.privKey.PublicKey, allowAnyHost: true, productWait: 2 * time.Second}}
	defer throttledMgr.close()
	if _, err := throttledMgr.audioKey(context.Background(), []string{throttledAP.addr}, "tok", "alice", "dev", trackGID, fileID); !errors.Is(err, errAPThrottled) {
		t.Fatalf("expected errAPThrottled, got %v", err)
	}

	// 4. LOGIN_FAILED -> PremiumAccountRequired / BadCredentials.
	badCredAP := startMockAP(t, func(m *mockAP) { m.loginErrCode = apErrBadCredentials })
	badCredMgr := &apManager{cfg: &apConfig{serverKey: &badCredAP.privKey.PublicKey, allowAnyHost: true}}
	if _, err := badCredMgr.audioKey(context.Background(), []string{badCredAP.addr}, "tok", "alice", "dev", trackGID, fileID); !errors.Is(err, errAPCredentials) {
		t.Fatalf("expected errAPCredentials, got %v", err)
	}
}

// --- Mock Spotify HTTP Environment ---

type fakeSpotify struct {
	t      *testing.T
	srv    *httptest.Server
	ap     *mockAP
	mu     sync.Mutex
	routes map[string]http.HandlerFunc
	calls  []string
}

func newFakeSpotify(t *testing.T, apCfg func(*mockAP)) (*fakeSpotify, *Source) {
	t.Helper()
	f := &fakeSpotify{
		t:      t,
		routes: make(map[string]http.HandlerFunc),
	}
	f.ap = startMockAP(t, apCfg)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		f.mu.Lock()
		f.calls = append(f.calls, key)
		h := f.routes[key]
		f.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)

	hostPort := strings.TrimPrefix(f.srv.URL, "http://")
	f.routes["GET /apresolve"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accesspoint": []string{f.ap.addr},
			"spclient": map[string]any{
				"regional": []string{hostPort},
				"global":   []string{hostPort},
			},
			"dealer": []string{hostPort},
		})
	}

	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.authURL = f.srv.URL + "/authorize"
	s.tokenURL = f.srv.URL + "/api/token"
	s.discoverURL = f.srv.URL + "/apresolve"
	s.testScheme = "http"
	s.allowAnyHost = true
	s.throttlePause = time.Millisecond
	s.ap.cfg = &apConfig{
		serverKey:      &f.ap.privKey.PublicKey,
		allowAnyHost:   true,
		connectTimeout: 3 * time.Second,
		keyTimeout:     3 * time.Second,
		productWait:    2 * time.Second,
		idleTimeout:    10 * time.Second,
	}
	t.Cleanup(func() { s.ap.close() })
	return f, s
}

func signInMemory(s *Source) {
	s.mu.Lock()
	s.sess = &session{
		ClientID:     s.clientID,
		Username:     "alice",
		RefreshToken: "ref-1",
		AccessToken:  "tok-1",
		ExpiresAt:    time.Now().Add(time.Hour).Unix(),
	}
	s.deviceID = "11111111-2222-4333-8444-555555555555"
	s.mu.Unlock()
}

// Helper protobuf builders for tests.

func buildExtResponse(entries ...struct {
	kind  int32
	uri   string
	value []byte
}) []byte {
	byKind := make(map[int32][]struct {
		uri   string
		value []byte
	})
	var kinds []int32
	for _, e := range entries {
		if _, ok := byKind[e.kind]; !ok {
			kinds = append(kinds, e.kind)
		}
		byKind[e.kind] = append(byKind[e.kind], struct {
			uri   string
			value []byte
		}{e.uri, e.value})
	}
	var w protoWriter
	for _, k := range kinds {
		w.msg(2, func(arr *protoWriter) {
			arr.int32(2, k)
			for _, it := range byKind[k] {
				arr.msg(3, func(ed *protoWriter) {
					ed.str(2, it.uri)
					ed.msg(3, func(p *protoWriter) {
						p.rawBytes(2, it.value)
					})
				})
			}
		})
	}
	return w.bytes()
}

func buildTrackProto(gid [16]byte, name string, durMs int32, albName string, albGID [16]byte, artName string, artGID [16]byte, files []spAudioFile, alts [][]byte) []byte {
	var w protoWriter
	w.rawBytes(1, gid[:])
	w.str(2, name)
	w.msg(3, func(a *protoWriter) {
		a.rawBytes(1, albGID[:])
		a.str(2, albName)
		a.msg(6, func(d *protoWriter) {
			d.sint32(1, 2024)
			d.sint32(2, 5)
			d.sint32(3, 12)
		})
		a.msg(17, func(ig *protoWriter) {
			ig.msg(1, func(im *protoWriter) {
				im.rawBytes(1, bytes.Repeat([]byte{0xab}, 20))
				im.int32(2, 2) // Large
				im.sint32(3, 640)
			})
		})
	})
	w.msg(4, func(ar *protoWriter) {
		ar.rawBytes(1, artGID[:])
		ar.str(2, artName)
	})
	w.sint32(5, 1)
	w.sint32(6, 1)
	w.sint32(7, durMs)
	w.sint32(8, 80)
	w.bool(9, true)
	for _, af := range files {
		w.msg(12, func(fw *protoWriter) {
			fw.rawBytes(1, af.fileID)
			fw.int32(2, af.format)
		})
	}
	for _, agid := range alts {
		w.msg(13, func(tr *protoWriter) {
			tr.rawBytes(1, agid)
		})
	}
	return w.bytes()
}

// --- OAuth PKCE, Session Persistence & Token Refresh ---

func TestOAuthSignInRefreshAndPersistence(t *testing.T) {
	f, s := newFakeSpotify(t, nil)
	if err := s.SetSetting("redirectUri", "http://127.0.0.1:0/login"); err != nil {
		t.Fatal(err)
	}

	var gotChallenge string
	var gotVerifier string
	f.routes["POST /api/token"] = func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			gotVerifier = r.Form.Get("code_verifier")
			sum := sha256.Sum256([]byte(gotVerifier))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != gotChallenge {
				t.Errorf("PKCE verifier does not match challenge")
			}
			// Omit username to verify AP WELCOME username lookup!
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "tok-initial",
				"refresh_token": "ref-initial",
				"expires_in":    3600,
			})
		case "refresh_token":
			if r.Form.Get("refresh_token") != "ref-initial" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "tok-refreshed",
				"refresh_token": "ref-rotated",
				"expires_in":    3600,
			})
		}
	}

	// Profile lookup after sign-in.
	var prof protoWriter
	prof.msg(2, func(n *protoWriter) { n.str(1, "Alice Display") })
	prof.msg(3, func(im *protoWriter) {
		im.int32(1, 300)
		im.str(3, "https://i.scdn.co/image/alice")
	})
	f.routes["POST "+epExtendedMetadata] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buildExtResponse(struct {
			kind  int32
			uri   string
			value []byte
		}{extUserProfile, "spotify:user:alice", prof.bytes()}))
	}

	var prompted music.SignInPrompt
	s.OnSignInPrompt(func(p music.SignInPrompt) { prompted = p })
	s.openURL = func(authLink string) error {
		u, err := url.Parse(authLink)
		if err != nil {
			t.Errorf("bad auth URL: %v", err)
			return err
		}
		q := u.Query()
		gotChallenge = q.Get("code_challenge")
		if q.Get("code_challenge_method") != "S256" || q.Get("client_id") != defaultClientID {
			t.Errorf("unexpected auth query: %v", q)
		}
		redir := q.Get("redirect_uri")
		st := q.Get("state")
		go func() {
			// Wrong state must be rejected with 400.
			resBad, err := http.Get(redir + "?code=abc&state=wrong")
			if err == nil {
				if resBad.StatusCode != http.StatusBadRequest {
					t.Errorf("bad state status = %d, want 400", resBad.StatusCode)
				}
				resBad.Body.Close()
			}
			// Valid callback completes sign-in.
			resOK, err := http.Get(redir + "?code=authcode123&state=" + url.QueryEscape(st))
			if err != nil {
				t.Errorf("callback failed: %v", err)
				return
			}
			if resOK.StatusCode != http.StatusOK {
				t.Errorf("valid callback status = %d, want 200", resOK.StatusCode)
			}
			resOK.Body.Close()
		}()
		return nil
	}

	acc, err := s.SignIn()
	if err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	if prompted.Link == "" || prompted.QR != "" || prompted.Text == "" {
		t.Fatalf("expected OnSignInPrompt to be called, got %+v", prompted)
	}
	if acc.ID != "alice" || acc.Name != "Alice Display" || acc.ImageURL != "https://i.scdn.co/image/alice" || acc.Page != "profile:alice" {
		t.Fatalf("unexpected Account: %+v", acc)
	}

	// Verify session.json was persisted with device_id and reloads cleanly.
	raw, err := os.ReadFile(filepath.Join(s.dir, "session.json"))
	if err != nil {
		t.Fatalf("session.json missing: %v", err)
	}
	var ps persistedState
	if err := json.Unmarshal(raw, &ps); err != nil || ps.DeviceID == "" || ps.Session == nil || ps.Session.RefreshToken != "ref-initial" {
		t.Fatalf("bad session.json: %s", raw)
	}

	reloaded, err := New(s.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := reloaded.username(); err != nil || u != "alice" {
		t.Fatalf("reloaded username = %q, %v", u, err)
	}
	if reloaded.ensureDeviceID() != ps.DeviceID {
		t.Fatalf("deviceID did not persist: %q vs %q", reloaded.ensureDeviceID(), ps.DeviceID)
	}

	// Force expiry and verify token refresh & refresh token rotation.
	s.mu.Lock()
	s.sess.ExpiresAt = time.Now().Add(-time.Minute).Unix()
	s.mu.Unlock()
	tok, err := s.accessToken(context.Background(), "")
	if err != nil || tok != "tok-refreshed" {
		t.Fatalf("accessToken refresh = %q, %v", tok, err)
	}
	s.mu.Lock()
	rotated := s.sess.RefreshToken
	s.mu.Unlock()
	if rotated != "ref-rotated" {
		t.Fatalf("refresh token not rotated: %q", rotated)
	}

	// SignOut clears credentials.
	if err := s.SignOut(); err != nil {
		t.Fatal(err)
	}
	if acc, err := s.Account(); err != nil || acc != nil {
		t.Fatalf("Account after SignOut = %+v, %v", acc, err)
	}
}

// --- Discovery Failover & Gzip ---

func TestDiscoveryFailoverAndGzip(t *testing.T) {
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failSrv.Close()

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p protoWriter
		p.str(1, "spotify:user:alice")
		p.str(2, "Alice Gzip")
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		_, _ = gz.Write(p.bytes())
		_ = gz.Close()
	}))
	defer okSrv.Close()

	discSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"spclient": map[string]any{
				"regional": []string{strings.TrimPrefix(failSrv.URL, "http://")},
				"global":   []string{strings.TrimPrefix(okSrv.URL, "http://")},
			},
		})
	}))
	defer discSrv.Close()

	s, _ := New(t.TempDir(), nil)
	s.discoverURL = discSrv.URL
	s.testScheme = "http"
	s.allowAnyHost = true
	signInMemory(s)

	b, err := s.Browse("profile:alice")
	if err != nil {
		t.Fatalf("Browse(profile) with failover+gzip failed: %v", err)
	}
	if b.Title != "Alice Gzip" {
		t.Fatalf("profile title = %q, want Alice Gzip", b.Title)
	}
}

// --- Search, Metadata, Home, Browse ---

func TestSearchAlbumArtistHomeBrowse(t *testing.T) {
	f, s := newFakeSpotify(t, nil)
	signInMemory(s)

	trackGID := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}
	trackID, _ := encodeBase62(trackGID[:])
	albGID := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2}
	albID, _ := encodeBase62(albGID[:])
	artGID := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3}
	artID, _ := encodeBase62(artGID[:])

	trackBytes := buildTrackProto(trackGID, "Track One", 215000, "Album One", albGID, "Artist One", artGID, []spAudioFile{{fileID: make([]byte, 20), format: fmtVorbis320}}, nil)

	var albProto protoWriter
	albProto.rawBytes(1, albGID[:])
	albProto.str(2, "Album One")
	albProto.msg(3, func(ar *protoWriter) { ar.rawBytes(1, artGID[:]); ar.str(2, "Artist One") })
	albProto.int32(4, 1) // Album
	albProto.msg(6, func(d *protoWriter) { d.sint32(1, 2024); d.sint32(2, 3); d.sint32(3, 15) })
	albProto.msg(11, func(disc *protoWriter) {
		disc.msg(3, func(tr *protoWriter) { tr.rawBytes(1, trackGID[:]) })
	})

	var artProto protoWriter
	artProto.rawBytes(1, artGID[:])
	artProto.str(2, "Artist One")
	artProto.msg(4, func(tt *protoWriter) {
		tt.str(1, "US")
		tt.msg(2, func(tr *protoWriter) { tr.rawBytes(1, trackGID[:]) })
	})
	artProto.msg(5, func(ag *protoWriter) {
		ag.msg(1, func(a *protoWriter) { a.rawBytes(1, albGID[:]) })
	})

	var visProto protoWriter
	visProto.msg(6, func(vi *protoWriter) {
		vi.msg(1, func(ins *protoWriter) {
			ins.msg(1, func(ff *protoWriter) { ff.str(1, "https://cdn.example/banner.jpg") })
			ins.int32(2, 2)
		})
	})

	var genreMeta protoWriter
	genreMeta.str(1, "Electronic")
	genreMeta.str(2, "https://i.scdn.co/image/electronic")

	f.routes["GET "+epSearchView] = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("app-platform") != "Linux" {
			t.Errorf("missing app-platform: Linux header")
		}
		var sw protoWriter
		switch r.URL.Query().Get("entity_types") {
		case "track":
			sw.msg(1, func(e *protoWriter) { e.str(1, prefixTrack+trackID); e.str(2, "Track One") })
		case "album":
			sw.msg(1, func(e *protoWriter) {
				e.str(1, prefixAlbum+albID)
				e.str(2, "Album One")
				e.str(3, "https://i.scdn.co/image/alb")
				e.msg(6, func(a *protoWriter) {
					a.str(1, "Artist One")
					a.int32(2, 1) // Album
					a.int32(3, 2024)
				})
			})
			// Podcast album (type 6) must be filtered out.
			sw.msg(1, func(e *protoWriter) {
				e.str(1, prefixAlbum+"podcast123")
				e.str(2, "Some Podcast")
				e.msg(6, func(a *protoWriter) { a.int32(2, 6) })
			})
		case "artist":
			sw.msg(1, func(e *protoWriter) { e.str(1, prefixArtist+artID); e.str(2, "Artist One") })
		case "playlist":
			sw.msg(1, func(e *protoWriter) {
				e.str(1, prefixPlaylist+"pl1")
				e.str(2, "Chill Mix")
				e.msg(7, func(p *protoWriter) { p.int32(3, 42); p.str(5, "Spotify") })
			})
		}
		_, _ = w.Write(sw.bytes())
	}

	f.routes["POST "+epExtendedMetadata] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buildExtResponse(
			struct {
				kind  int32
				uri   string
				value []byte
			}{extTrackV4, prefixTrack + trackID, trackBytes},
			struct {
				kind  int32
				uri   string
				value []byte
			}{extAlbumV4, prefixAlbum + albID, albProto.bytes()},
			struct {
				kind  int32
				uri   string
				value []byte
			}{extArtistV4, prefixArtist + artID, artProto.bytes()},
			struct {
				kind  int32
				uri   string
				value []byte
			}{extVisualIdentity, prefixArtist + artID, visProto.bytes()},
			struct {
				kind  int32
				uri   string
				value []byte
			}{extSearchGenreMetadata, prefixGenre + "elec", genreMeta.bytes()},
		))
	}

	f.routes["POST "+epCollectionPaging] = func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var set string
		_ = decodeProto(body, func(f protoField) error {
			if f.num == 2 {
				set = f.str()
			}
			return nil
		})
		var resp protoWriter
		if set == "collection" {
			resp.msg(1, func(it *protoWriter) { it.str(1, prefixTrack+trackID); it.int32(2, 1000) })
			resp.msg(1, func(it *protoWriter) { it.str(1, prefixAlbum+albID); it.int32(2, 1001) })
		} else if set == "artist" {
			resp.msg(1, func(it *protoWriter) { it.str(1, prefixArtist+artID); it.int32(2, 1002) })
		}
		_, _ = w.Write(resp.bytes())
	}

	f.routes["GET "+epHome] = func(w http.ResponseWriter, r *http.Request) {
		var h protoWriter
		h.msg(1, func(st *protoWriter) {
			st.msg(1, func(sec *protoWriter) {
				sec.msg(2, func(sh *protoWriter) { // shortcuts
					sh.msg(2, func(p *protoWriter) {
						p.msg(1, func(its *protoWriter) {
							its.msg(1, func(it *protoWriter) { it.str(1, prefixAlbum+albID) })
						})
					})
				})
			})
			st.msg(1, func(sec *protoWriter) {
				sec.msg(3, func(sh *protoWriter) { // shelf with enriched heading
					sh.msg(1, func(hd *protoWriter) {
						hd.msg(3, func(en *protoWriter) {
							en.str(1, "More like {0}")
							en.msg(2, func(ent *protoWriter) { ent.str(1, "Artist One") })
						})
					})
					sh.msg(2, func(p *protoWriter) {
						p.msg(1, func(its *protoWriter) {
							its.msg(1, func(it *protoWriter) { it.str(1, prefixArtist+artID) })
						})
					})
				})
			})
		})
		_, _ = w.Write(h.bytes())
	}

	f.routes["GET "+epBrowse] = func(w http.ResponseWriter, r *http.Request) {
		var b protoWriter
		b.msg(1, func(st *protoWriter) {
			// Spoken word shelf must be skipped.
			st.msg(1, func(sec *protoWriter) {
				sec.msg(1, func(m *protoWriter) { m.str(1, "spotify:section:0JQ5DAwD41iU1g70AywV44") })
			})
			// Music category shelf.
			st.msg(1, func(sec *protoWriter) {
				sec.msg(2, func(sh *protoWriter) {
					sh.msg(2, func(it *protoWriter) {
						it.str(1, "spotify:page:elec")
						it.str(2, prefixGenre+"elec")
					})
				})
			})
		})
		_, _ = w.Write(b.bytes())
	}

	// Search tracks / albums / artists / playlists.
	trRes, err := s.Search("one", music.SearchTracks, 0)
	if err != nil || len(trRes.Tracks) != 1 || trRes.Tracks[0].Name != "Track One" || !trRes.Tracks[0].Explicit {
		t.Fatalf("Search tracks = %+v, %v", trRes, err)
	}
	albRes, err := s.Search("one", music.SearchAlbums, 0)
	if err != nil || len(albRes.Albums) != 1 || albRes.Albums[0].ID != albID {
		t.Fatalf("Search albums = %+v, %v", albRes, err)
	}
	artRes, err := s.Search("one", music.SearchArtists, 0)
	if err != nil || len(artRes.Artists) != 1 || artRes.Artists[0].ID != artID {
		t.Fatalf("Search artists = %+v, %v", artRes, err)
	}
	plRes, err := s.Search("chill", music.SearchPlaylists, 0)
	if err != nil || len(plRes.Playlists) != 1 || plRes.Playlists[0].TrackCount != 42 {
		t.Fatalf("Search playlists = %+v, %v", plRes, err)
	}
	if _, err := s.Search("x", music.SearchShows, 0); !errors.Is(err, music.ErrUnsupported) {
		t.Fatalf("SearchShows = %v, want ErrUnsupported", err)
	}

	// Album & Artist pages.
	ap, err := s.Album(albID)
	if err != nil || !ap.Album.Saved || len(ap.Tracks) != 1 || ap.Album.Released != "2024-03-15" {
		t.Fatalf("Album = %+v, %v", ap, err)
	}
	arp, err := s.Artist(artID)
	if err != nil || !arp.Artist.Following || arp.Artist.Banner != "https://cdn.example/banner.jpg" || len(arp.Tracks) != 1 || len(arp.Albums) != 1 {
		t.Fatalf("Artist = %+v, %v", arp, err)
	}

	// Home & Browse.
	home, err := s.Home()
	if err != nil || len(home.Sections) < 2 || home.Sections[1].Title != "More like Artist One" {
		t.Fatalf("Home = %+v, %v", home, err)
	}
	br, err := s.Browse(browsePage)
	if err != nil || len(br.Sections) != 1 || len(br.Sections[0].Links) != 1 || br.Sections[0].Links[0].Title != "Electronic" {
		t.Fatalf("Browse landing = %+v, %v", br, err)
	}
	fol, err := s.Browse(followedPage)
	if err != nil || len(fol.Sections) != 1 || len(fol.Sections[0].Artists) != 1 {
		t.Fatalf("Browse followed = %+v, %v", fol, err)
	}
}

// --- Collection, Playlists & Edits ---

func TestCollectionAndPlaylists(t *testing.T) {
	f, s := newFakeSpotify(t, nil)
	signInMemory(s)

	var writes []struct {
		set     string
		uri     string
		removed bool
	}
	f.routes["POST "+epCollectionWrite] = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != collectionMIME {
			t.Errorf("collection Content-Type = %q", r.Header.Get("Content-Type"))
		}
		body, _ := io.ReadAll(r.Body)
		var set, uri string
		var removed bool
		_ = decodeProto(body, func(pf protoField) error {
			switch pf.num {
			case 2:
				set = pf.str()
			case 3:
				return decodeProto(pf.data, func(it protoField) error {
					switch it.num {
					case 1:
						uri = it.str()
					case 3:
						removed = it.bool()
					}
					return nil
				})
			}
			return nil
		})
		writes = append(writes, struct {
			set     string
			uri     string
			removed bool
		}{set, uri, removed})
		w.WriteHeader(http.StatusOK)
	}

	if err := s.Like("t1", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAlbum("a1", false); err != nil {
		t.Fatal(err)
	}
	if err := s.FollowArtist("ar1", true); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 3 ||
		writes[0].set != "collection" || writes[0].uri != "spotify:track:t1" || writes[0].removed ||
		writes[1].set != "collection" || writes[1].uri != "spotify:album:a1" || !writes[1].removed ||
		writes[2].set != "artist" || writes[2].uri != "spotify:artist:ar1" || writes[2].removed {
		t.Fatalf("unexpected collection writes: %+v", writes)
	}

	// Playlists: GetLists, Create, Rename, Add, Remove, Move, Delete.
	var playlistChangeOps []int32
	var lastMove [2]int32
	var rootlistOps []int32

	f.routes["POST "+epGetLists] = func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var reqURI string
		_ = decodeProto(body, func(pf protoField) error {
			if pf.num == 1 && pf.wire == wireBytes {
				return decodeProto(pf.data, func(rf protoField) error {
					if rf.num == 1 && rf.wire == wireBytes {
						return decodeProto(rf.data, func(idf protoField) error {
							if idf.num == 1 {
								reqURI = idf.str()
							}
							return nil
						})
					}
					return nil
				})
			}
			return nil
		})
		var listResp protoWriter
		listResp.msg(1, func(ent *protoWriter) {
			if strings.HasSuffix(reqURI, ":rootlist") {
				ent.msg(2, func(it *protoWriter) {
					it.msg(2, func(a *protoWriter) { a.str(1, "spotify:playlist:pl1") })
				})
				ent.msg(3, func(me *protoWriter) { // meta_items map entry
					me.str(1, "spotify:playlist:pl1")
					me.msg(2, func(pmi *protoWriter) {
						pmi.msg(1, func(a *protoWriter) {
							a.str(3, "My Mix")
							a.str(7, "alice")
							a.int64(13, 3)
						})
					})
				})
			} else {
				ent.msg(1, func(a *protoWriter) {
					a.str(3, "My Mix")
					a.str(7, "alice")
				})
				for _, tid := range []string{"t0", "t1", "t2"} {
					ent.msg(2, func(it *protoWriter) {
						it.msg(2, func(a *protoWriter) { a.str(1, prefixTrack+tid) })
					})
				}
			}
		})
		listResp.msg(2, func(info *protoWriter) {
			info.rawBytes(7, []byte{0x01, 0x02, 0x03})
		})
		var outer protoWriter
		outer.rawBytes(1, listResp.bytes())
		_, _ = w.Write(outer.bytes())
	}

	f.routes["POST "+epExtendedMetadata] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buildExtResponse())
	}

	f.routes["POST "+epPlaylistV2] = func(w http.ResponseWriter, r *http.Request) {
		var rep protoWriter
		rep.str(1, "spotify:playlist:created1")
		_, _ = w.Write(rep.bytes())
	}

	handlePlChanges := func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = decodeProto(body, func(pf protoField) error {
			if pf.num == 2 && pf.wire == wireBytes {
				return decodeProto(pf.data, func(df protoField) error {
					if df.num == 2 && df.wire == wireBytes {
						return decodeProto(df.data, func(of protoField) error {
							if of.num == 1 && of.wire == wireVarint {
								playlistChangeOps = append(playlistChangeOps, of.int32())
							}
							if of.num == 4 && of.wire == wireBytes {
								_ = decodeProto(of.data, func(mf protoField) error {
									if mf.num == 1 {
										lastMove[0] = mf.int32()
									}
									if mf.num == 3 {
										lastMove[1] = mf.int32()
									}
									return nil
								})
							}
							return nil
						})
					}
					return nil
				})
			}
			return nil
		})
		w.WriteHeader(http.StatusOK)
	}
	f.routes["POST "+epPlaylistV2+"/created1/changes"] = handlePlChanges
	f.routes["POST "+epPlaylistV2+"/pl1/changes"] = handlePlChanges
	f.routes["POST "+epPlaylistUserV2+"/alice/rootlist/changes"] = func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = decodeProto(body, func(pf protoField) error {
			if pf.num == 2 && pf.wire == wireBytes {
				return decodeProto(pf.data, func(df protoField) error {
					if df.num == 2 && df.wire == wireBytes {
						return decodeProto(df.data, func(of protoField) error {
							if of.num == 1 && of.wire == wireVarint {
								rootlistOps = append(rootlistOps, of.int32())
							}
							return nil
						})
					}
					return nil
				})
			}
			return nil
		})
		w.WriteHeader(http.StatusOK)
	}

	pls, err := s.Playlists()
	if err != nil || len(pls) != 1 || pls[0].Name != "My Mix" || !pls[0].Mine {
		t.Fatalf("Playlists = %+v, %v", pls, err)
	}
	created, err := s.CreatePlaylist("New List")
	if err != nil || created.ID != "created1" || !created.Mine {
		t.Fatalf("CreatePlaylist = %+v, %v", created, err)
	}
	if err := s.AddToPlaylist("pl1", []string{"t9"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveFromPlaylist("pl1", []string{"t1"}); err != nil {
		t.Fatal(err)
	}
	// Move index 0 ("t0") to index 2 (after "t2") -> before index 3.
	if err := s.MovePlaylistTrack("pl1", 0, 2); err != nil {
		t.Fatal(err)
	}
	if lastMove != [2]int32{0, 3} {
		t.Fatalf("MovePlaylistTrack(0, 2) sent (from=%d, to=%d), want (0, 3)", lastMove[0], lastMove[1])
	}
	if err := s.DeletePlaylist("pl1"); err != nil {
		t.Fatal(err)
	}
	// CreatePlaylist added to rootlist (Add=2), DeletePlaylist removed from rootlist (Rem=3).
	if len(rootlistOps) != 2 || rootlistOps[0] != opKindAdd || rootlistOps[1] != opKindRem {
		t.Fatalf("rootlistOps = %v, want [2 3]", rootlistOps)
	}
}

// --- Lyrics (Syllable-Synced with UTF-16, Unsynced, 404) ---

func TestLyrics(t *testing.T) {
	f, s := newFakeSpotify(t, nil)
	signInMemory(s)

	f.routes["GET "+epColorLyrics+"/synced1"] = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("app-platform") != "Linux" || r.Header.Get("User-Agent") == "" {
			t.Errorf("missing lyrics headers: %v", r.Header)
		}
		// Include a surrogate-pair emoji ("🎵" = 2 UTF-16 code units!) to verify UTF-16 indexing.
		var ans protoWriter
		ans.msg(1, func(sh *protoWriter) {
			sh.int32(1, 2) // SyllableSynced
			sh.msg(2, func(ln *protoWriter) {
				ln.int64(1, 1000)
				ln.int64(2, 3000)
				ln.str(3, "Hi 🎵")
				ln.msg(4, func(sd *protoWriter) { sd.int64(1, 1000); sd.int64(2, 1800); sd.int64(3, 3) }) // "Hi "
				ln.msg(4, func(sd *protoWriter) { sd.int64(1, 1800); sd.int64(2, 3000); sd.int64(3, 2) }) // "🎵" (2 UTF-16 units)
			})
		})
		_, _ = w.Write(ans.bytes())
	}

	f.routes["GET "+epColorLyrics+"/plain1"] = func(w http.ResponseWriter, r *http.Request) {
		var ans protoWriter
		ans.msg(1, func(sh *protoWriter) {
			sh.int32(1, 0) // Unsynced
			sh.msg(2, func(ln *protoWriter) { ln.str(3, "Line one") })
			sh.msg(2, func(ln *protoWriter) { ln.str(3, "Line two") })
		})
		_, _ = w.Write(ans.bytes())
	}

	lyr, err := s.Lyrics("synced1")
	if err != nil || len(lyr.Lines) != 1 || len(lyr.Lines[0].Words) != 2 || lyr.Lines[0].Words[1].Text != "🎵" {
		t.Fatalf("synced lyrics = %+v, %v", lyr, err)
	}
	plain, err := s.Lyrics("plain1")
	if err != nil || len(plain.Lines) != 2 || plain.LRC != "Line one\nLine two" {
		t.Fatalf("unsynced lyrics = %+v, %v", plain, err)
	}
	if _, err := s.Lyrics("missing"); !errors.Is(err, music.ErrUnavailable) {
		t.Fatalf("missing lyrics err = %v, want ErrUnavailable", err)
	}
}

// --- Radio / Stations (SequenceProxy ResolveContext + ResolvePage) ---

func TestRadioStations(t *testing.T) {
	f, s := newFakeSpotify(t, nil)
	signInMemory(s)

	gid1 := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1}
	gid2 := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2}
	id1, _ := encodeBase62(gid1[:])
	id2, _ := encodeBase62(gid2[:])
	tb1 := buildTrackProto(gid1, "Radio Track 1", 180000, "A", gid1, "Art", gid1, []spAudioFile{{fileID: make([]byte, 20), format: fmtVorbis320}}, nil)
	tb2 := buildTrackProto(gid2, "Radio Track 2", 190000, "A", gid1, "Art", gid1, []spAudioFile{{fileID: make([]byte, 20), format: fmtVorbis320}}, nil)

	// Return a ChainSequence whose first page has track 1 and next_page_id points to page 2.
	f.routes["POST "+epResolveContext] = func(w http.ResponseWriter, r *http.Request) {
		var resp protoWriter
		resp.msg(1, func(me *protoWriter) { // map<uint32, ContextResult>
			me.uint64(1, 0)
			me.msg(2, func(cr *protoWriter) {
				cr.msg(2, func(ctx *protoWriter) {
					ctx.msg(9, func(ch *protoWriter) { // ChainSequence
						ch.msg(1, func(pg *protoWriter) {
							pg.rawBytes(1, []byte("page-1"))
							pg.msg(2, func(c *protoWriter) { c.str(1, prefixTrack+id1) })
						})
						ch.rawBytes(3, []byte("page-2"))
					})
				})
			})
		})
		_, _ = w.Write(resp.bytes())
	}
	f.routes["POST "+epResolvePage] = func(w http.ResponseWriter, r *http.Request) {
		var resp protoWriter
		resp.msg(1, func(me *protoWriter) {
			me.uint64(1, 0)
			me.msg(2, func(pr *protoWriter) {
				pr.msg(2, func(c *protoWriter) { c.str(1, prefixTrack+id2) })
			})
		})
		_, _ = w.Write(resp.bytes())
	}
	f.routes["POST "+epExtendedMetadata] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buildExtResponse(
			struct {
				kind  int32
				uri   string
				value []byte
			}{extTrackV4, prefixTrack + id1, tb1},
			struct {
				kind  int32
				uri   string
				value []byte
			}{extTrackV4, prefixTrack + id2, tb2},
		))
	}

	s.Played(music.Track{ID: id1, Name: "Seed Song", Artists: []music.Artist{{Name: "Seed Artist"}}})
	sts, err := s.Stations()
	if err != nil || len(sts) != 1 || sts[0].ID != "track:"+id1 {
		t.Fatalf("Stations = %+v, %v", sts, err)
	}
	next, err := s.StationNext(sts[0].ID)
	if err != nil || len(next) != 2 || next[0].ID != id1 || next[1].ID != id2 {
		t.Fatalf("StationNext = %+v, %v", next, err)
	}
	// Second call yields nothing (done).
	more, err := s.StationNext(sts[0].ID)
	if err != nil || len(more) != 0 {
		t.Fatalf("second StationNext = %+v, %v", more, err)
	}
}

// --- End-to-End Decrypted Loopback Streaming, Auth Header Enforcement & DRM Compliance ---

func TestEndToEndDecryptedStreamingAndCompliance(t *testing.T) {
	f, s := newFakeSpotify(t, nil)
	signInMemory(s)

	if s.Info().Download {
		t.Fatal("Info().Download MUST be false")
	}

	trackGID := [16]byte{0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x80, 0x90, 0xa0, 0xb0, 0xc0, 0xd0, 0xe0, 0xf0, 0x01}
	trackID, _ := encodeBase62(trackGID[:])
	file320 := [20]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	file160 := [20]byte{0x11, 0x22, 0x33, 0x44, 0x55, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	hex320 := hex.EncodeToString(file320[:])

	// Build a fake encrypted Vorbis file (167-byte header + clean Ogg payload).
	cleanOgg := append([]byte("OggS\x00\x02vorbis-payload-"), bytes.Repeat([]byte("0123456789abcdef"), 64)...)
	rawPlain := make([]byte, vorbisHeaderLen+len(cleanOgg))
	binary.LittleEndian.PutUint32(rawPlain[vorbisGainOffset:vorbisGainOffset+4], math.Float32bits(-4.5))
	binary.LittleEndian.PutUint32(rawPlain[vorbisGainOffset+4:vorbisGainOffset+8], math.Float32bits(0.88))
	copy(rawPlain[vorbisHeaderLen:], cleanOgg)

	ctr, err := newMediaCTR(f.ap.audioKey, 0)
	if err != nil {
		t.Fatal(err)
	}
	encryptedFile := make([]byte, len(rawPlain))
	ctr.XORKeyStream(encryptedFile, rawPlain)

	trackBytes := buildTrackProto(trackGID, "Playable", 180000, "Alb", trackGID, "Art", trackGID, []spAudioFile{
		{fileID: file160[:], format: fmtVorbis160},
		{fileID: file320[:], format: fmtVorbis320},
	}, nil)

	f.routes["POST "+epExtendedMetadata] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buildExtResponse(struct {
			kind  int32
			uri   string
			value []byte
		}{extTrackV4, prefixTrack + trackID, trackBytes}))
	}

	var resolveCount atomic.Int32
	f.routes["GET "+epStorageResolve+"/"+hex320] = func(w http.ResponseWriter, r *http.Request) {
		n := resolveCount.Add(1)
		var sr protoWriter
		sr.int32(1, 0) // CDN
		if n == 1 {
			sr.str(2, f.srv.URL+"/cdn/v1")
		} else {
			sr.str(2, f.srv.URL+"/cdn/v2")
		}
		_, _ = w.Write(sr.bytes())
	}

	serveRange := func(w http.ResponseWriter, r *http.Request) {
		if rng := r.Header.Get("Range"); rng != "" {
			st, en, ok := parseByteRange(rng, int64(len(encryptedFile)))
			if ok {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", st, en, len(encryptedFile)))
				w.Header().Set("Content-Length", strconv.FormatInt(en-st+1, 10))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(encryptedFile[st : en+1])
				return
			}
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(encryptedFile)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(encryptedFile)
	}
	var cdnV1Calls atomic.Int32
	f.routes["GET /cdn/v1"] = func(w http.ResponseWriter, r *http.Request) {
		// Succeed on header probe (call 1), expire with 403 on call 2 to test renewal!
		if cdnV1Calls.Add(1) >= 2 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		serveRange(w, r)
	}
	f.routes["GET /cdn/v2"] = serveRange

	st, err := s.Stream(trackID, "high")
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if !st.Confidential {
		t.Fatal("Stream.Confidential MUST be true")
	}
	if st.Type != "ogg" || st.BitRate != 320 || st.Quality != "high" || st.Size != int64(len(cleanOgg)) {
		t.Fatalf("unexpected stream metadata: %+v", st)
	}
	if math.Abs(st.Gain-(-4.5)) > 1e-4 || math.Abs(st.Peak-0.88) > 1e-4 {
		t.Fatalf("unexpected ReplayGain: gain=%v peak=%v", st.Gain, st.Peak)
	}
	if st.Headers[streamTokenHeader] == "" {
		t.Fatal("missing stream auth token header")
	}

	// 1. Request without auth header MUST fail with 403 Forbidden.
	resNoAuth, err := http.Get(st.URL)
	if err != nil {
		t.Fatal(err)
	}
	resNoAuth.Body.Close()
	if resNoAuth.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthenticated loopback status = %d, want 403", resNoAuth.StatusCode)
	}

	// 2. Request with wrong auth header MUST fail with 403 Forbidden.
	reqBad, _ := http.NewRequest(http.MethodGet, st.URL, nil)
	reqBad.Header.Set(streamTokenHeader, "wrong-token")
	resBad, err := http.DefaultClient.Do(reqBad)
	if err != nil {
		t.Fatal(err)
	}
	resBad.Body.Close()
	if resBad.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong-token loopback status = %d, want 403", resBad.StatusCode)
	}

	// 3. Authenticated full GET must trigger CDN renewal (v1 403 -> v2 206) and stream exact clean Ogg bytes.
	reqOK, _ := http.NewRequest(http.MethodGet, st.URL, nil)
	for k, v := range st.Headers {
		reqOK.Header.Set(k, v)
	}
	resOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatal(err)
	}
	gotAudio, err := io.ReadAll(resOK.Body)
	resOK.Body.Close()
	if err != nil || resOK.StatusCode != http.StatusOK {
		t.Fatalf("loopback GET = %d, err=%v", resOK.StatusCode, err)
	}
	if resOK.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", resOK.Header.Get("Cache-Control"))
	}
	if !bytes.Equal(gotAudio, cleanOgg) {
		t.Fatalf("decrypted stream mismatch: got %d bytes (prefix %q), want %d bytes (prefix %q)",
			len(gotAudio), string(gotAudio[:min(16, len(gotAudio))]), len(cleanOgg), string(cleanOgg[:16]))
	}
	if resolveCount.Load() != 2 {
		t.Fatalf("expected CDN URL renewal (resolveCount=2), got %d", resolveCount.Load())
	}

	// 4. Authenticated Range GET must return 206 Partial Content with exact decrypted slice.
	reqRng, _ := http.NewRequest(http.MethodGet, st.URL, nil)
	for k, v := range st.Headers {
		reqRng.Header.Set(k, v)
	}
	reqRng.Header.Set("Range", "bytes=10-59")
	resRng, err := http.DefaultClient.Do(reqRng)
	if err != nil {
		t.Fatal(err)
	}
	gotSlice, _ := io.ReadAll(resRng.Body)
	resRng.Body.Close()
	if resRng.StatusCode != http.StatusPartialContent || !bytes.Equal(gotSlice, cleanOgg[10:60]) {
		t.Fatalf("Range GET = %d, got %q, want %q", resRng.StatusCode, gotSlice, cleanOgg[10:60])
	}
}

func TestStreamFreeAccountRefusal(t *testing.T) {
	f, s := newFakeSpotify(t, func(m *mockAP) {
		m.productXML = "<product><type>free</type></product>"
	})
	signInMemory(s)

	trackGID := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	trackID, _ := encodeBase62(trackGID[:])
	fileID := [20]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	fileHex := hex.EncodeToString(fileID[:])
	trackBytes := buildTrackProto(trackGID, "Song", 180000, "Alb", trackGID, "Art", trackGID, []spAudioFile{{fileID: fileID[:], format: fmtVorbis320}}, nil)

	f.routes["POST "+epExtendedMetadata] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buildExtResponse(struct {
			kind  int32
			uri   string
			value []byte
		}{extTrackV4, prefixTrack + trackID, trackBytes}))
	}
	f.routes["GET "+epStorageResolve+"/"+fileHex] = func(w http.ResponseWriter, r *http.Request) {
		var sr protoWriter
		sr.int32(1, 0)
		sr.str(2, f.srv.URL+"/cdn/unused")
		_, _ = w.Write(sr.bytes())
	}

	_, err := s.Stream(trackID, "high")
	if !errors.Is(err, music.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for free account, got %v", err)
	}
	if !strings.Contains(strings.ToLower(music.Reason(err)), "premium") {
		t.Fatalf("expected Premium reason, got %q", music.Reason(err))
	}
}

func TestStreamAlternativeAndQualitySelection(t *testing.T) {
	f, s := newFakeSpotify(t, nil)
	signInMemory(s)

	origGID := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xaa, 0x01}
	altGID := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xaa, 0x02}
	origID, _ := encodeBase62(origGID[:])
	altID, _ := encodeBase62(altGID[:])
	file96 := [20]byte{0x96, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}
	hex96 := hex.EncodeToString(file96[:])

	// Primary track has no files, only an alternative with OGG_VORBIS_96.
	origBytes := buildTrackProto(origGID, "GeoTrack", 180000, "Alb", origGID, "Art", origGID, nil, [][]byte{altGID[:]})
	altBytes := buildTrackProto(altGID, "GeoTrack", 180000, "Alb", origGID, "Art", origGID, []spAudioFile{{fileID: file96[:], format: fmtVorbis96}}, nil)

	f.routes["POST "+epExtendedMetadata] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buildExtResponse(
			struct {
				kind  int32
				uri   string
				value []byte
			}{extTrackV4, prefixTrack + origID, origBytes},
			struct {
				kind  int32
				uri   string
				value []byte
			}{extTrackV4, prefixTrack + altID, altBytes},
		))
	}
	f.routes["GET "+epStorageResolve+"/"+hex96] = func(w http.ResponseWriter, r *http.Request) {
		var sr protoWriter
		sr.int32(1, 0)
		sr.str(2, f.srv.URL+"/cdn/alt96")
		_, _ = w.Write(sr.bytes())
	}

	rawPlain := make([]byte, vorbisHeaderLen+64)
	copy(rawPlain[vorbisHeaderLen:], "OggS-alt-96")
	ctr, _ := newMediaCTR(f.ap.audioKey, 0)
	enc := make([]byte, len(rawPlain))
	ctr.XORKeyStream(enc, rawPlain)
	f.routes["GET /cdn/alt96"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(enc)))
		_, _ = w.Write(enc)
	}

	st, err := s.Stream(origID, "standard")
	if err != nil {
		t.Fatalf("Stream alternative: %v", err)
	}
	if !st.Confidential || st.BitRate != 96 || st.Quality != "standard" || st.Size != 64 {
		t.Fatalf("unexpected alternative stream: %+v", st)
	}
}

func TestAuthRetryAndThrottleBackoff(t *testing.T) {
	f, s := newFakeSpotify(t, nil)
	signInMemory(s)

	var tokenCalls atomic.Int32
	f.routes["POST /api/token"] = func(w http.ResponseWriter, r *http.Request) {
		n := tokenCalls.Add(1)
		if n == 1 {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "tok-2",
				"refresh_token": "ref-2",
				"expires_in":    3600,
			})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}

	var calls atomic.Int32
	f.routes["GET "+epColorLyrics+"/retry1"] = func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusUnauthorized)
		case 2:
			if r.Header.Get("Authorization") != "Bearer tok-2" {
				t.Errorf("expected refreshed bearer tok-2, got %q", r.Header.Get("Authorization"))
			}
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			var ans protoWriter
			ans.msg(1, func(sh *protoWriter) {
				sh.int32(1, 1)
				sh.msg(2, func(ln *protoWriter) { ln.int64(1, 500); ln.str(3, "Recovered") })
			})
			_, _ = w.Write(ans.bytes())
		}
	}

	lyr, err := s.Lyrics("retry1")
	if err != nil || len(lyr.Lines) != 1 || lyr.Lines[0].Text != "Recovered" {
		t.Fatalf("Lyrics after 401+429 retry = %+v, %v", lyr, err)
	}

	// Now force another expiry -> invalid_grant must clear session and return ErrSignIn.
	s.mu.Lock()
	s.sess.ExpiresAt = time.Now().Add(-time.Minute).Unix()
	s.mu.Unlock()
	if _, err := s.Lyrics("retry1"); !errors.Is(err, music.ErrSignIn) {
		t.Fatalf("expected ErrSignIn on invalid_grant, got %v", err)
	}
}

func TestLikedSavedAlbumsIsLikedAndBrowseGenre(t *testing.T) {
	f, s := newFakeSpotify(t, nil)
	signInMemory(s)

	tGID := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x05, 0x01}
	aGID := [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x05, 0x02}
	tID, _ := encodeBase62(tGID[:])
	aID, _ := encodeBase62(aGID[:])
	tb := buildTrackProto(tGID, "Liked Song", 120000, "Saved Alb", aGID, "Art", aGID, []spAudioFile{{fileID: make([]byte, 20), format: fmtVorbis320}}, nil)

	var albProto protoWriter
	albProto.rawBytes(1, aGID[:])
	albProto.str(2, "Saved Alb")

	f.routes["POST "+epCollectionPaging] = func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var set string
		_ = decodeProto(body, func(pf protoField) error {
			if pf.num == 2 {
				set = pf.str()
			}
			return nil
		})
		var resp protoWriter
		if set == "collection" {
			resp.msg(1, func(it *protoWriter) { it.str(1, prefixTrack+tID); it.int32(2, 100) })
			resp.msg(1, func(it *protoWriter) { it.str(1, prefixAlbum+aID); it.int32(2, 101) })
		}
		_, _ = w.Write(resp.bytes())
	}
	f.routes["POST "+epExtendedMetadata] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buildExtResponse(
			struct {
				kind  int32
				uri   string
				value []byte
			}{extTrackV4, prefixTrack + tID, tb},
			struct {
				kind  int32
				uri   string
				value []byte
			}{extAlbumV4, prefixAlbum + aID, albProto.bytes()},
		))
	}
	f.routes["POST "+epGetLists] = func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var reqURI string
		_ = decodeProto(body, func(pf protoField) error {
			if pf.num == 1 && pf.wire == wireBytes {
				return decodeProto(pf.data, func(rf protoField) error {
					if rf.num == 1 && rf.wire == wireBytes {
						return decodeProto(rf.data, func(idf protoField) error {
							if idf.num == 1 {
								reqURI = idf.str()
							}
							return nil
						})
					}
					return nil
				})
			}
			return nil
		})
		var listResp protoWriter
		listResp.msg(1, func(ent *protoWriter) {
			switch reqURI {
			case prefixGenre + "jazz":
				ent.msg(1, func(a *protoWriter) { a.str(3, "Jazz") })
				ent.msg(2, func(it *protoWriter) {
					it.msg(2, func(a *protoWriter) { a.str(1, prefixSection+"sec1") })
				})
			case prefixSection + "sec1":
				ent.msg(1, func(a *protoWriter) { a.str(3, "Top Jazz") })
				ent.msg(2, func(it *protoWriter) {
					it.msg(2, func(a *protoWriter) { a.str(1, prefixAlbum+aID) })
				})
			default: // playlist detail
				ent.msg(1, func(a *protoWriter) { a.str(3, "Jazz List"); a.str(7, "spotify") })
				ent.msg(2, func(it *protoWriter) {
					it.msg(2, func(a *protoWriter) { a.str(1, prefixTrack+tID) })
				})
			}
		})
		var outer protoWriter
		outer.rawBytes(1, listResp.bytes())
		_, _ = w.Write(outer.bytes())
	}

	liked, err := s.Liked(0)
	if err != nil || len(liked.Tracks) != 1 || liked.Tracks[0].ID != tID || liked.Tracks[0].Source != SourceID {
		t.Fatalf("Liked = %+v, %v", liked, err)
	}
	savedAlbs, err := s.SavedAlbums(0)
	if err != nil || len(savedAlbs.Albums) != 1 || !savedAlbs.Albums[0].Saved {
		t.Fatalf("SavedAlbums = %+v, %v", savedAlbs, err)
	}
	flags, err := s.IsLiked([]string{tID, "other"})
	if err != nil || !flags[tID] || flags["other"] {
		t.Fatalf("IsLiked = %+v, %v", flags, err)
	}
	pl, err := s.Playlist("jazzpl")
	if err != nil || pl.Name != "Jazz List" || pl.Owner != "Spotify" || len(pl.Tracks) != 1 {
		t.Fatalf("Playlist = %+v, %v", pl, err)
	}
	genre, err := s.Browse("genre:jazz")
	if err != nil || genre.Title != "Jazz" || len(genre.Sections) != 1 || len(genre.Sections[0].Albums) != 1 {
		t.Fatalf("Browse(genre:jazz) = %+v, %v", genre, err)
	}
}
