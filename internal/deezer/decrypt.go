package deezer

import (
	"crypto/cipher"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/crypto/blowfish"
)

// BF_CBC_STRIPE constants matching Deezer's official web player.
const (
	blockSize      = 2048
	stripeInterval = 3

	defaultWebPlayerURL = "https://www.deezer.com/en/channels/explore/"
	secretMD5           = "7ebf40da848f4a0fb3cc56ddbe6c2d09"
)

var (
	fixedIV        = [8]byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07}
	fallbackSecret = [16]byte{'g', '4', 'e', 'l', '5', '8', 'w', 'c', '0', 'z', 'v', 'f', '9', 'n', 'a', '1'}
)

// deriveTrackKey derives the 16-byte Blowfish key for trackID from the master secret.
func deriveTrackKey(trackID string, secret [16]byte) [16]byte {
	sum := md5.Sum([]byte(trackID))
	hash := hex.EncodeToString(sum[:])
	var key [16]byte
	for i := 0; i < 16; i++ {
		key[i] = hash[i] ^ hash[i+16] ^ secret[i]
	}
	return key
}

// stripeDecryptor decrypts a BF_CBC_STRIPE stream on the fly in memory.
// Every 3rd complete 2048-byte block (index % 3 == 0) is decrypted with
// Blowfish-CBC using fixedIV; other blocks and any partial trailing block
// pass through unchanged.
type stripeDecryptor struct {
	bf       *blowfish.Cipher
	src      io.Reader
	blockIdx uint64
	buf      []byte // scratch read buffer
	pending  []byte // tail bytes not yet forming a complete block
	ready    []byte // decrypted bytes waiting to be read
	readyPos int
	eof      bool
	err      error
}

func newStripeDecryptor(src io.Reader, key [16]byte, startBlock uint64) (*stripeDecryptor, error) {
	bf, err := blowfish.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return &stripeDecryptor{
		bf:       bf,
		src:      src,
		blockIdx: startBlock,
		buf:      make([]byte, 16*1024),
		pending:  make([]byte, 0, 2*blockSize),
	}, nil
}

func (d *stripeDecryptor) decryptBlock(block []byte) {
	if len(block) < blockSize || d.blockIdx%stripeInterval != 0 {
		return
	}
	dec := cipher.NewCBCDecrypter(d.bf, fixedIV[:])
	dec.CryptBlocks(block[:blockSize], block[:blockSize])
}

func (d *stripeDecryptor) Read(p []byte) (int, error) {
	for {
		if d.readyPos < len(d.ready) {
			n := copy(p, d.ready[d.readyPos:])
			d.readyPos += n
			if d.readyPos == len(d.ready) {
				d.ready = d.ready[:0]
				d.readyPos = 0
			}
			return n, nil
		}
		if d.err != nil {
			return 0, d.err
		}
		if d.eof {
			return 0, io.EOF
		}

		n, rerr := d.src.Read(d.buf)
		if n > 0 {
			d.pending = append(d.pending, d.buf[:n]...)
			whole := len(d.pending) - len(d.pending)%blockSize
			if whole > 0 {
				for off := 0; off < whole; off += blockSize {
					d.decryptBlock(d.pending[off : off+blockSize])
					d.blockIdx++
				}
				d.ready = append(d.ready[:0], d.pending[:whole]...)
				d.readyPos = 0
				rem := copy(d.pending, d.pending[whole:])
				d.pending = d.pending[:rem]
			}
		}

		if rerr == io.EOF {
			d.eof = true
			if len(d.pending) > 0 {
				// Partial trailing block is never encrypted.
				d.ready = append(d.ready, d.pending...)
				d.pending = d.pending[:0]
			}
		} else if rerr != nil {
			d.err = rerr
		}
	}
}

// fetchMasterSecret extracts Deezer's 16-byte master secret from the web player
// script bundle, validates it against secretMD5, and falls back to fallbackSecret
// if extraction fails.
func fetchMasterSecret(httpClient *http.Client, pageURL string) ([16]byte, error) {
	if pageURL == "" {
		pageURL = defaultWebPlayerURL
	}
	html, err := getText(httpClient, pageURL)
	if err != nil {
		return fallbackSecret, fmt.Errorf("deezer: web player page: %w", err)
	}
	bundleURL, ok := findBundleURL(html, pageURL)
	if !ok {
		return fallbackSecret, errors.New("deezer: web player page names no app-web bundle")
	}
	source, err := getText(httpClient, bundleURL)
	if err != nil {
		return fallbackSecret, fmt.Errorf("deezer: web player bundle: %w", err)
	}
	secret, err := extractSecretFromBundle(source)
	if err != nil {
		return fallbackSecret, err
	}
	return secret, nil
}

func getText(httpClient *http.Client, rawURL string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	res, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// findBundleURL locates the app-web*.js script URL inside the web player HTML.
func findBundleURL(html, pageURL string) (string, bool) {
	rest := html
	for {
		at := strings.Index(rest, "app-web")
		if at < 0 {
			return "", false
		}
		head := rest[:at]
		from := strings.LastIndex(head, "https://")
		if h := strings.LastIndex(head, "http://"); h > from {
			from = h
		}
		if from < 0 {
			// Also handle root-relative script paths such as src="/static/app-web.js"
			if q := strings.LastIndexAny(head, `"'`); q >= 0 && q+1 < len(head) && head[q+1] == '/' {
				tail := rest[q+1:]
				if end := strings.IndexAny(tail, `"'`); end > 0 {
					ref := tail[:end]
					if strings.HasSuffix(ref, ".js") {
						if base, err := url.Parse(pageURL); err == nil {
							if u, err := base.Parse(ref); err == nil {
								return u.String(), true
							}
						}
					}
				}
			}
			rest = rest[at+len("app-web"):]
			continue
		}
		tail := rest[from:]
		end := strings.IndexAny(tail, `"'`)
		if end < 0 {
			rest = rest[at+len("app-web"):]
			continue
		}
		u := tail[:end]
		if strings.HasSuffix(u, ".js") {
			return u, true
		}
		rest = rest[at+len("app-web"):]
	}
}

// extractSecretFromBundle parses the two URL-encoded 8-byte hex arrays from
// Deezer's app-web bundle, reverses and interleaves them, and validates MD5.
func extractSecretFromBundle(source string) ([16]byte, error) {
	first, ok := findKeyHalf(source, 0x61, 0x67)
	if !ok {
		return [16]byte{}, errors.New("deezer: bundle holds no first key half")
	}
	second, ok := findKeyHalf(source, 0x31, 0x34)
	if !ok {
		return [16]byte{}, errors.New("deezer: bundle holds no second key half")
	}
	var secret [16]byte
	for i := 0; i < 8; i++ {
		secret[i*2] = first[i]
		secret[i*2+1] = second[i]
	}
	sum := md5.Sum(secret[:])
	got := hex.EncodeToString(sum[:])
	if got != secretMD5 {
		return [16]byte{}, fmt.Errorf("deezer: extracted stream secret failed MD5 validation (%s)", got)
	}
	return secret, nil
}

func findKeyHalf(source string, first, last byte) ([8]byte, bool) {
	needle := fmt.Sprintf("0x%02x%%2C", first)
	terminator := fmt.Sprintf("0x%02x", last)
	rest := source
	for {
		at := strings.Index(rest, needle)
		if at < 0 {
			return [8]byte{}, false
		}
		candidate := rest[at:]
		rest = rest[at+len(needle):]
		if half, ok := parseKeyHalf(candidate, terminator); ok {
			return half, true
		}
	}
}

func parseKeyHalf(candidate, terminator string) ([8]byte, bool) {
	idx := strings.Index(candidate, terminator)
	if idx < 0 {
		return [8]byte{}, false
	}
	end := idx + len(terminator)
	if end > 8*len("0xNN%2C") {
		return [8]byte{}, false
	}
	parts := strings.Split(candidate[:end], "%2C")
	if len(parts) != 8 {
		return [8]byte{}, false
	}
	var out [8]byte
	for i, part := range parts {
		hexStr, ok := strings.CutPrefix(part, "0x")
		if !ok {
			return [8]byte{}, false
		}
		v, err := strconv.ParseUint(hexStr, 16, 8)
		if err != nil {
			return [8]byte{}, false
		}
		// Reverse order into out.
		out[7-i] = byte(v)
	}
	return out, true
}
