package deezer

import (
	"bytes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/crypto/blowfish"
)

func encryptStriped(t *testing.T, plain []byte, key [16]byte) []byte {
	t.Helper()
	bf, err := blowfish.NewCipher(key[:])
	if err != nil {
		t.Fatalf("blowfish.NewCipher: %v", err)
	}
	out := append([]byte(nil), plain...)
	for idx, off := 0, 0; off+blockSize <= len(out); idx, off = idx+1, off+blockSize {
		if idx%stripeInterval == 0 {
			enc := cipher.NewCBCEncrypter(bf, fixedIV[:])
			enc.CryptBlocks(out[off:off+blockSize], out[off:off+blockSize])
		}
	}
	return out
}

type chunkedReader struct {
	data  []byte
	chunk int
}

func (c *chunkedReader) Read(p []byte) (int, error) {
	if len(c.data) == 0 {
		return 0, io.EOF
	}
	n := min(len(p), c.chunk, len(c.data))
	copy(p[:n], c.data[:n])
	c.data = c.data[n:]
	return n, nil
}

func TestDeriveTrackKey(t *testing.T) {
	// Verify key derivation directly from MD5 hex halves XORed with secret.
	trackID := "3135556"
	sum := md5.Sum([]byte(trackID))
	h := hex.EncodeToString(sum[:])
	var want [16]byte
	for i := 0; i < 16; i++ {
		want[i] = h[i] ^ h[i+16] ^ fallbackSecret[i]
	}
	got := deriveTrackKey(trackID, fallbackSecret)
	if got != want {
		t.Fatalf("deriveTrackKey(%q) = %x, want %x", trackID, got, want)
	}
}

func TestStripeDecryptRoundTrip(t *testing.T) {
	key := deriveTrackKey("987654321", fallbackSecret)

	// 7 full 2048-byte blocks + 777-byte partial trailing block.
	plain := make([]byte, 7*blockSize+777)
	for i := range plain {
		plain[i] = byte(i*31 + (i/blockSize)*7)
	}
	encrypted := encryptStriped(t, plain, key)

	// Confirm blocks 0, 3, 6 were actually encrypted and blocks 1, 2, 4, 5 + tail were not.
	for _, blk := range []int{0, 3, 6} {
		off := blk * blockSize
		if bytes.Equal(encrypted[off:off+blockSize], plain[off:off+blockSize]) {
			t.Fatalf("block %d should be encrypted", blk)
		}
	}
	for _, blk := range []int{1, 2, 4, 5} {
		off := blk * blockSize
		if !bytes.Equal(encrypted[off:off+blockSize], plain[off:off+blockSize]) {
			t.Fatalf("block %d should remain plaintext", blk)
		}
	}
	tailOff := 7 * blockSize
	if !bytes.Equal(encrypted[tailOff:], plain[tailOff:]) {
		t.Fatalf("partial trailing block should remain plaintext")
	}

	// Test uneven read chunk sizes across block boundaries.
	for _, chunk := range []int{1, 13, 511, 1500, 2048, 4097, 65536} {
		dec, err := newStripeDecryptor(&chunkedReader{data: encrypted, chunk: chunk}, key, 0)
		if err != nil {
			t.Fatalf("newStripeDecryptor: %v", err)
		}
		got, err := io.ReadAll(dec)
		if err != nil {
			t.Fatalf("chunk %d: ReadAll: %v", chunk, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("chunk %d: decrypted bytes differ from plaintext (len %d vs %d)", chunk, len(got), len(plain))
		}
	}

	// Test starting from any block boundary (0..7).
	for blk := uint64(0); blk <= 7; blk++ {
		start := int(blk) * blockSize
		dec, err := newStripeDecryptor(&chunkedReader{data: encrypted[start:], chunk: 1500}, key, blk)
		if err != nil {
			t.Fatalf("block %d: newStripeDecryptor: %v", blk, err)
		}
		got, err := io.ReadAll(dec)
		if err != nil {
			t.Fatalf("block %d: ReadAll: %v", blk, err)
		}
		if !bytes.Equal(got, plain[start:]) {
			t.Fatalf("block %d: decrypted bytes differ from plaintext", blk)
		}
	}
}

func TestFetchMasterSecretFromBundle(t *testing.T) {
	// Reversed 8-byte halves of "g4el58wc0zvf9na1":
	// even indices: g,e,5,w,0,v,9,a -> reversed: a,9,v,0,w,5,e,g
	// odd indices:  4,l,8,c,z,f,n,1 -> reversed: 1,n,f,z,c,8,l,4
	validJS := `var x="0x61%2C0x39%2C0x76%2C0x30%2C0x77%2C0x35%2C0x65%2C0x67";var y="0x31%2C0x6e%2C0x66%2C0x7a%2C0x63%2C0x38%2C0x6c%2C0x34";`

	var srv *httptest.Server
	mode := "valid"
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/en/channels/explore/":
			if mode == "no-bundle" {
				_, _ = w.Write([]byte(`<html><script src="` + srv.URL + `/other.js"></script></html>`))
				return
			}
			_, _ = w.Write([]byte(`<html><script src="` + srv.URL + `/assets/app-web.abc123.js"></script></html>`))
		case "/assets/app-web.abc123.js":
			if mode == "bad-md5" {
				_, _ = w.Write([]byte(`var x="0x61%2C0x00%2C0x76%2C0x30%2C0x77%2C0x35%2C0x65%2C0x67";var y="0x31%2C0x6e%2C0x66%2C0x7a%2C0x63%2C0x38%2C0x6c%2C0x34";`))
				return
			}
			_, _ = w.Write([]byte(validJS))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sec, err := fetchMasterSecret(srv.Client(), srv.URL+"/en/channels/explore/")
	if err != nil {
		t.Fatalf("fetchMasterSecret valid: %v", err)
	}
	if sec != fallbackSecret {
		t.Fatalf("extracted secret = %q, want %q", sec, fallbackSecret)
	}
	sum := md5.Sum(sec[:])
	if got := hex.EncodeToString(sum[:]); got != secretMD5 {
		t.Fatalf("secret md5 = %s, want %s", got, secretMD5)
	}

	mode = "bad-md5"
	sec, err = fetchMasterSecret(srv.Client(), srv.URL+"/en/channels/explore/")
	if err == nil {
		t.Fatal("expected MD5 validation error on tampered bundle")
	}
	if sec != fallbackSecret {
		t.Fatalf("expected fallbackSecret on error, got %q", sec)
	}

	mode = "no-bundle"
	sec, err = fetchMasterSecret(srv.Client(), srv.URL+"/en/channels/explore/")
	if err == nil {
		t.Fatal("expected error when app-web bundle is missing")
	}
	if sec != fallbackSecret {
		t.Fatalf("expected fallbackSecret when bundle missing, got %q", sec)
	}
}
