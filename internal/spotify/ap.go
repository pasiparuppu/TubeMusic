package spotify

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Spotify Access Point packet commands.
const (
	apCmdPing        = 0x04
	apCmdPong        = 0x49
	apCmdLogin       = 0xab
	apCmdWelcome     = 0xac
	apCmdLoginFailed = 0xad
	apCmdRequestKey  = 0x0c
	apCmdKey         = 0x0d
	apCmdKeyFailed   = 0x0e
	apCmdCountry     = 0x1b
	apCmdProduct     = 0x50
)

// Access Point protocol & timing constants (matching spotifyapis/src/access_point.rs).
const (
	apProtocolVersion = uint64(124200290)
	apMaxExchange     = 64 * 1024
	apHeaderLen       = 3
	apMACLen          = 4
	apKeyCacheCap     = 128

	apConnectTimeout = 5 * time.Second
	apKeyTimeout     = 10 * time.Second
	apWriteTimeout   = 5 * time.Second
	apIdleTimeout    = 120 * time.Second
	apProductWait    = 5 * time.Second
)

// Spotify Access Point login error codes (proto/access_point.rs ErrorCode).
const (
	apErrProtocolError              = 0
	apErrTryAnotherAP               = 2
	apErrTravelRestriction          = 9
	apErrPremiumAccountRequired     = 11
	apErrBadCredentials             = 12
	apErrCouldNotValidateCredential = 13
)

// Access Point errors mirroring spotifyapis::access_point::AudioKeyError.
var (
	errAPDenied      = errors.New("Spotify denied the audio key")
	errAPThrottled   = errors.New("Spotify throttled the audio-key request")
	errAPPremium     = errors.New("Spotify requires a Premium account for playback")
	errAPRegion      = errors.New("Spotify restricted access in this region")
	errAPCredentials = errors.New("Spotify rejected the access-point credentials")
	errAPRefused     = errors.New("Spotify refused the access-point login")
	errAPNetwork     = errors.New("cannot connect to a Spotify access point")
	errAPTryAnother  = errors.New("Spotify requested another access point")
)

// Spotify's RSA-2048 public key modulus (e = 65537) for Access Point handshake verification.
var apServerKeyBytes = [256]byte{
	0xac, 0xe0, 0x46, 0x0b, 0xff, 0xc2, 0x30, 0xaf, 0xf4, 0x6b, 0xfe, 0xc3, 0xbf, 0xbf, 0x86, 0x3d,
	0xa1, 0x91, 0xc6, 0xcc, 0x33, 0x6c, 0x93, 0xa1, 0x4f, 0xb3, 0xb0, 0x16, 0x12, 0xac, 0xac, 0x6a,
	0xf1, 0x80, 0xe7, 0xf6, 0x14, 0xd9, 0x42, 0x9d, 0xbe, 0x2e, 0x34, 0x66, 0x43, 0xe3, 0x62, 0xd2,
	0x32, 0x7a, 0x1a, 0x0d, 0x92, 0x3b, 0xae, 0xdd, 0x14, 0x02, 0xb1, 0x81, 0x55, 0x05, 0x61, 0x04,
	0xd5, 0x2c, 0x96, 0xa4, 0x4c, 0x1e, 0xcc, 0x02, 0x4a, 0xd4, 0xb2, 0x0c, 0x00, 0x1f, 0x17, 0xed,
	0xc2, 0x2f, 0xc4, 0x35, 0x21, 0xc8, 0xf0, 0xcb, 0xae, 0xd2, 0xad, 0xd7, 0x2b, 0x0f, 0x9d, 0xb3,
	0xc5, 0x32, 0x1a, 0x2a, 0xfe, 0x59, 0xf3, 0x5a, 0x0d, 0xac, 0x68, 0xf1, 0xfa, 0x62, 0x1e, 0xfb,
	0x2c, 0x8d, 0x0c, 0xb7, 0x39, 0x2d, 0x92, 0x47, 0xe3, 0xd7, 0x35, 0x1a, 0x6d, 0xbd, 0x24, 0xc2,
	0xae, 0x25, 0x5b, 0x88, 0xff, 0xab, 0x73, 0x29, 0x8a, 0x0b, 0xcc, 0xcd, 0x0c, 0x58, 0x67, 0x31,
	0x89, 0xe8, 0xbd, 0x34, 0x80, 0x78, 0x4a, 0x5f, 0xc9, 0x6b, 0x89, 0x9d, 0x95, 0x6b, 0xfc, 0x86,
	0xd7, 0x4f, 0x33, 0xa6, 0x78, 0x17, 0x96, 0xc9, 0xc3, 0x2d, 0x0d, 0x32, 0xa5, 0xab, 0xcd, 0x05,
	0x27, 0xe2, 0xf7, 0x10, 0xa3, 0x96, 0x13, 0xc4, 0x2f, 0x99, 0xc0, 0x27, 0xbf, 0xed, 0x04, 0x9c,
	0x3c, 0x27, 0x58, 0x04, 0xb6, 0xb2, 0x19, 0xf9, 0xc1, 0x2f, 0x02, 0xe9, 0x48, 0x63, 0xec, 0xa1,
	0xb6, 0x42, 0xa0, 0x9d, 0x48, 0x25, 0xf8, 0xb3, 0x9d, 0xd0, 0xe8, 0x6a, 0xf9, 0x48, 0x4d, 0xa1,
	0xc2, 0xba, 0x86, 0x30, 0x42, 0xea, 0x9d, 0xb3, 0x08, 0x6c, 0x19, 0x0e, 0x48, 0xb3, 0x9d, 0x66,
	0xeb, 0x00, 0x06, 0xa2, 0x5a, 0xee, 0xa1, 0x1b, 0x13, 0x87, 0x3c, 0xd7, 0x19, 0xe6, 0x55, 0xbd,
}

// Spotify's 768-bit Diffie-Hellman prime (RFC 2409 Oakley Group 1, generator = 2).
var apPrimeBytes = [96]byte{
	0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xc9, 0x0f, 0xda, 0xa2, 0x21, 0x68, 0xc2, 0x34,
	0xc4, 0xc6, 0x62, 0x8b, 0x80, 0xdc, 0x1c, 0xd1, 0x29, 0x02, 0x4e, 0x08, 0x8a, 0x67, 0xcc, 0x74,
	0x02, 0x0b, 0xbe, 0xa6, 0x3b, 0x13, 0x9b, 0x22, 0x51, 0x4a, 0x08, 0x79, 0x8e, 0x34, 0x04, 0xdd,
	0xef, 0x95, 0x19, 0xb3, 0xcd, 0x3a, 0x43, 0x1b, 0x30, 0x2b, 0x0a, 0x6d, 0xf2, 0x5f, 0x14, 0x37,
	0x4f, 0xe1, 0x35, 0x6d, 0x6d, 0x51, 0xc2, 0x45, 0xe4, 0x85, 0xb5, 0x76, 0x62, 0x5e, 0x7e, 0xc6,
	0xf4, 0x4c, 0x42, 0xe9, 0xa6, 0x3a, 0x36, 0x20, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
}

var (
	apDefaultServerKey = &rsa.PublicKey{
		N: new(big.Int).SetBytes(apServerKeyBytes[:]),
		E: 65537,
	}
	apPrime = new(big.Int).SetBytes(apPrimeBytes[:])
	apTwo   = big.NewInt(2)
	apOne   = big.NewInt(1)
)

// apConfig controls Access Point connection details (overridden only in unit tests).
type apConfig struct {
	serverKey      *rsa.PublicKey
	allowAnyHost   bool
	connectTimeout time.Duration
	keyTimeout     time.Duration
	productWait    time.Duration
	idleTimeout    time.Duration
}

func (c *apConfig) pubKey() *rsa.PublicKey {
	if c != nil && c.serverKey != nil {
		return c.serverKey
	}
	return apDefaultServerKey
}

func (c *apConfig) connectDur() time.Duration {
	if c != nil && c.connectTimeout > 0 {
		return c.connectTimeout
	}
	return apConnectTimeout
}

func (c *apConfig) keyDur() time.Duration {
	if c != nil && c.keyTimeout > 0 {
		return c.keyTimeout
	}
	return apKeyTimeout
}

func (c *apConfig) productDur() time.Duration {
	if c != nil && c.productWait > 0 {
		return c.productWait
	}
	return apProductWait
}

func (c *apConfig) idleDur() time.Duration {
	if c != nil && c.idleTimeout > 0 {
		return c.idleTimeout
	}
	return apIdleTimeout
}

// apCodec wraps a TCP connection with Shannon-encrypted, MAC-verified packet framing.
type apCodec struct {
	conn     net.Conn
	tx       *shannon
	rx       *shannon
	sent     uint32
	received uint32
	wmu      sync.Mutex
}

func (c *apCodec) writePacket(cmd byte, payload []byte, deadline time.Time) error {
	if len(payload) > 0xffff {
		return errors.New("spotify: access point payload too large")
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.sent == ^uint32(0) {
		return errors.New("spotify: send nonce exhausted")
	}
	buf := make([]byte, apHeaderLen+len(payload)+apMACLen)
	buf[0] = cmd
	binary.BigEndian.PutUint16(buf[1:3], uint16(len(payload)))
	copy(buf[3:], payload)
	c.tx.nonceU32(c.sent)
	c.sent++
	c.tx.encrypt(buf[:apHeaderLen+len(payload)])
	c.tx.finish(buf[apHeaderLen+len(payload):])
	if !deadline.IsZero() {
		_ = c.conn.SetWriteDeadline(deadline)
	}
	_, err := c.conn.Write(buf)
	return err
}

func (c *apCodec) readPacket(deadline time.Time) (byte, []byte, error) {
	if c.received == ^uint32(0) {
		return 0, nil, errors.New("spotify: receive nonce exhausted")
	}
	if !deadline.IsZero() {
		_ = c.conn.SetReadDeadline(deadline)
	}
	var hdr [apHeaderLen]byte
	if _, err := io.ReadFull(c.conn, hdr[:]); err != nil {
		return 0, nil, err
	}
	c.rx.nonceU32(c.received)
	c.received++
	c.rx.decrypt(hdr[:])
	cmd := hdr[0]
	length := int(binary.BigEndian.Uint16(hdr[1:3]))
	body := make([]byte, length+apMACLen)
	if _, err := io.ReadFull(c.conn, body); err != nil {
		return 0, nil, err
	}
	payload := body[:length]
	mac := body[length:]
	c.rx.decrypt(payload)
	if err := c.rx.checkMAC(mac); err != nil {
		return 0, nil, err
	}
	return cmd, payload, nil
}

func (c *apCodec) close() {
	_ = c.conn.Close()
}

// apFrame prepends prefix and the 4-byte big-endian total length (including prefix and length field).
func apFrame(prefix, payload []byte) []byte {
	total := len(prefix) + 4 + len(payload)
	out := make([]byte, 0, total)
	out = append(out, prefix...)
	out = binary.BigEndian.AppendUint32(out, uint32(total))
	out = append(out, payload...)
	return out
}

func apPlatformEnum() int32 {
	switch runtime.GOOS {
	case "windows":
		if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
			return 39 // WindowsX86_64
		}
		return 0 // WindowsX86
	case "darwin":
		if runtime.GOARCH == "amd64" {
			return 9 // MacosX86_64
		}
		return 1 // MacosX86
	default:
		switch runtime.GOARCH {
		case "amd64":
			return 8 // LinuxX86_64
		case "arm", "arm64":
			return 17 // LinuxArm
		default:
			return 2 // LinuxX86
		}
	}
}

func apOSEnum() int32 {
	switch runtime.GOOS {
	case "windows":
		return 1
	case "darwin":
		return 2
	case "linux":
		return 5
	default:
		return 0
	}
}

func apCPUEnum() int32 {
	switch runtime.GOARCH {
	case "386":
		return 1 // X86
	case "amd64":
		return 2 // X86_64
	case "arm", "arm64":
		return 5 // Arm
	default:
		return 0 // Unknown
	}
}

func mapAPLoginError(code int32) error {
	switch code {
	case apErrTryAnotherAP:
		return errAPTryAnother
	case apErrTravelRestriction:
		return errAPRegion
	case apErrPremiumAccountRequired:
		return errAPPremium
	case apErrBadCredentials, apErrCouldNotValidateCredential:
		return errAPCredentials
	default:
		return errAPRefused
	}
}

func apIsTerminalError(err error) bool {
	return errors.Is(err, errAPDenied) ||
		errors.Is(err, errAPThrottled) ||
		errors.Is(err, errAPPremium) ||
		errors.Is(err, errAPRegion) ||
		errors.Is(err, errAPCredentials) ||
		errors.Is(err, errAPRefused)
}

func encodeClientHello(gc, nonce []byte) []byte {
	var w protoWriter
	w.msg(10, func(b *protoWriter) { // BuildInfo
		b.int32(10, 0) // Product::Client
		b.int32(20, 0) // ProductFlags::None (unpacked)
		b.int32(30, apPlatformEnum())
		b.uint64(40, apProtocolVersion)
	})
	w.int32(30, 0) // Cryptosuite::Shannon (unpacked)
	w.msg(50, func(u *protoWriter) { // LoginCryptoHelloUnion
		u.msg(10, func(dh *protoWriter) { // LoginCryptoDiffieHellmanHello
			dh.rawBytes(10, gc)
			dh.uint64(20, 1) // server_keys_known
		})
	})
	w.rawBytes(60, nonce)
	w.rawBytes(70, []byte{0x1e})
	return w.bytes()
}

func encodeClientProof(proof []byte) []byte {
	var w protoWriter
	w.msg(10, func(u *protoWriter) { // LoginCryptoResponseUnion
		u.msg(10, func(dh *protoWriter) { // LoginCryptoDiffieHellmanResponse
			dh.rawBytes(10, proof)
		})
	})
	w.rawBytes(20, nil) // pow_response (required empty message)
	w.rawBytes(30, nil) // crypto_response (required empty message)
	return w.bytes()
}

func encodeClientResponseEncrypted(token, deviceID string) []byte {
	var w protoWriter
	w.msg(10, func(lc *protoWriter) { // LoginCredentials
		lc.int32(20, 3) // AuthenticationType::SpotifyToken
		lc.str(30, token)
	})
	w.msg(50, func(si *protoWriter) { // SystemInfo
		si.int32(10, apCPUEnum())
		si.int32(60, apOSEnum())
		si.str(90, "TubeMusic")
		if deviceID != "" {
			si.str(100, deviceID)
		}
	})
	w.str(70, "TubeMusic 1.0")
	return w.bytes()
}

func decodeAPResponseMessage(data []byte) (gs, gsSig []byte, failed bool, errCode int32, err error) {
	err = decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 10 && f.wire == wireBytes: // APChallenge
			return decodeProto(f.data, func(cf protoField) error {
				if cf.num == 10 && cf.wire == wireBytes { // LoginCryptoChallengeUnion
					return decodeProto(cf.data, func(uf protoField) error {
						if uf.num == 10 && uf.wire == wireBytes { // LoginCryptoDiffieHellmanChallenge
							return decodeProto(uf.data, func(df protoField) error {
								switch {
								case df.num == 10 && df.wire == wireBytes:
									gs = append([]byte(nil), df.data...)
								case df.num == 30 && df.wire == wireBytes:
									gsSig = append([]byte(nil), df.data...)
								}
								return nil
							})
						}
						return nil
					})
				}
				return nil
			})
		case f.num == 30 && f.wire == wireBytes: // APLoginFailed
			failed = true
			return decodeProto(f.data, func(lf protoField) error {
				if lf.num == 10 && lf.wire == wireVarint {
					errCode = lf.int32()
				}
				return nil
			})
		}
		return nil
	})
	return gs, gsSig, failed, errCode, err
}

func decodeAPWelcome(data []byte) (string, error) {
	var username string
	err := decodeProto(data, func(f protoField) error {
		if f.num == 10 && f.wire == wireBytes {
			username = f.str()
		}
		return nil
	})
	return username, err
}

func decodeAPLoginFailed(data []byte) (int32, error) {
	var code int32
	err := decodeProto(data, func(f protoField) error {
		if f.num == 10 && f.wire == wireVarint {
			code = f.int32()
		}
		return nil
	})
	return code, err
}

// apHandshake performs the DH-768 + RSA-2048-SHA1 handshake and returns an encrypted apCodec.
func apHandshake(conn net.Conn, cfg *apConfig, deadline time.Time) (*apCodec, error) {
	if !deadline.IsZero() {
		_ = conn.SetDeadline(deadline)
	}
	var entropy [95 + 16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return nil, fmt.Errorf("spotify: handshake entropy: %w", err)
	}
	priv := new(big.Int).SetBytes(entropy[:95])
	nonce := entropy[95:]
	pub := new(big.Int).Exp(apTwo, priv, apPrime)

	hello := encodeClientHello(pub.Bytes(), nonce)
	transcript := apFrame([]byte{0x00, 0x04}, hello)
	if _, err := conn.Write(transcript); err != nil {
		return nil, err
	}

	var lenBuf [4]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(lenBuf[:])
	if length < 4 || length-4 > apMaxExchange {
		return nil, errors.New("spotify: invalid access-point handshake length")
	}
	body := make([]byte, length-4)
	if _, err := io.ReadFull(conn, body); err != nil {
		return nil, err
	}
	transcript = append(transcript, lenBuf[:]...)
	transcript = append(transcript, body...)

	gs, gsSig, failed, errCode, err := decodeAPResponseMessage(body)
	if err != nil {
		return nil, err
	}
	if failed {
		return nil, mapAPLoginError(errCode)
	}
	if len(gs) == 0 || len(gsSig) == 0 {
		return nil, errors.New("spotify: access point omitted DH challenge")
	}

	digest := sha1.Sum(gs)
	if err := rsa.VerifyPKCS1v15(cfg.pubKey(), crypto.SHA1, digest[:], gsSig); err != nil {
		return nil, errors.New("spotify: access-point signature did not verify")
	}

	remotePub := new(big.Int).SetBytes(gs)
	maxPub := new(big.Int).Sub(apPrime, apOne)
	if remotePub.Cmp(apOne) <= 0 || remotePub.Cmp(maxPub) >= 0 {
		return nil, errors.New("spotify: invalid access-point DH public key")
	}
	shared := new(big.Int).Exp(remotePub, priv, apPrime).Bytes()

	material := make([]byte, 0, 100)
	for i := byte(1); i <= 5; i++ {
		mac := hmac.New(sha1.New, shared)
		mac.Write(transcript)
		mac.Write([]byte{i})
		material = mac.Sum(material)
	}
	proofMAC := hmac.New(sha1.New, material[:20])
	proofMAC.Write(transcript)
	proof := proofMAC.Sum(nil)

	answer := apFrame(nil, encodeClientProof(proof))
	if _, err := conn.Write(answer); err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return &apCodec{
		conn: conn,
		tx:   newShannon(material[20:52]),
		rx:   newShannon(material[52:84]),
	}, nil
}

func apDialLogin(ctx context.Context, addr, token, deviceID string, cfg *apConfig) (*apCodec, string, error) {
	timeout := cfg.connectDur()
	deadline := time.Now().Add(timeout)
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, "", err
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	codec, err := apHandshake(conn, cfg, deadline)
	if err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	loginPayload := encodeClientResponseEncrypted(token, deviceID)
	if err := codec.writePacket(apCmdLogin, loginPayload, deadline); err != nil {
		codec.close()
		return nil, "", err
	}
	cmd, body, err := codec.readPacket(deadline)
	if err != nil {
		codec.close()
		return nil, "", err
	}
	switch cmd {
	case apCmdWelcome:
		username, err := decodeAPWelcome(body)
		if err != nil {
			codec.close()
			return nil, "", err
		}
		return codec, username, nil
	case apCmdLoginFailed:
		code, err := decodeAPLoginFailed(body)
		codec.close()
		if err != nil {
			return nil, "", err
		}
		return nil, "", mapAPLoginError(code)
	default:
		codec.close()
		return nil, "", fmt.Errorf("spotify: unexpected login response 0x%02x", cmd)
	}
}

func validAPAddress(addr string, allowAny bool) bool {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 || p > 65535 {
		return false
	}
	if allowAny {
		return host != ""
	}
	if !strings.HasSuffix(host, ".spotify.com") {
		return false
	}
	for i := range len(host) {
		c := host[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func apOpenSession(ctx context.Context, addresses []string, token, deviceID string, cfg *apConfig) (*apCodec, string, error) {
	allowAny := cfg != nil && cfg.allowAnyHost
	var lastErr error
	for _, addr := range addresses {
		if !validAPAddress(addr, allowAny) {
			continue
		}
		codec, canonical, err := apDialLogin(ctx, addr, token, deviceID, cfg)
		if err == nil {
			return codec, canonical, nil
		}
		if apIsTerminalError(err) {
			return nil, "", err
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, "", fmt.Errorf("%w: %v", errAPNetwork, lastErr)
	}
	return nil, "", errAPNetwork
}

// apAccountUsername connects briefly to an Access Point to obtain the canonical username
// when Spotify's OAuth token response omits it (matching spotifyapis/src/access_point.rs).
func apAccountUsername(ctx context.Context, addresses []string, token string, cfg *apConfig) (string, error) {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	device := hex.EncodeToString(raw[:])
	codec, username, err := apOpenSession(ctx, addresses, token, device, cfg)
	if err != nil {
		return "", err
	}
	codec.close()
	if username == "" {
		return "", errors.New("spotify: access point omitted canonical username")
	}
	return username, nil
}

// parseProductXML checks whether the product XML packet names a non-free Spotify plan.
// Matches spotifyapis/src/access_point.rs::product.
func parseProductXML(data []byte) (premium bool, ok bool) {
	trimmed := bytes.Trim(data, " \t\r\n\x00")
	if len(trimmed) == 0 {
		return false, false
	}
	dec := xml.NewDecoder(bytes.NewReader(trimmed))
	var stack []string
	var fallbackType string
	var productType string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name.Local)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 && stack[len(stack)-1] == "type" {
				val := strings.TrimSpace(string(t))
				if val == "" {
					continue
				}
				if len(stack) >= 2 && stack[len(stack)-2] == "product" && productType == "" {
					productType = val
				} else if fallbackType == "" {
					fallbackType = val
				}
			}
		}
	}
	val := productType
	if val == "" {
		val = fallbackType
	}
	if val == "" {
		return false, false
	}
	if val == "free" || val == "open" {
		return false, true
	}
	return true, true
}

type apMediaKey struct {
	track [16]byte
	file  [20]byte
}

type apKeyResult struct {
	key [16]byte
	err error
}

type apKeyReq struct {
	media    apMediaKey
	reply    chan apKeyResult
	deadline time.Time
}

// apConn is an authenticated, live Access Point TCP session serving audio keys.
type apConn struct {
	codec *apCodec
	cfg   *apConfig

	reqs chan apKeyReq
	done chan struct{}

	mu           sync.Mutex
	closed       bool
	productKnown bool
	premium      bool
	productReady chan struct{}
	country      string
}

func startAPConn(codec *apCodec, cfg *apConfig) *apConn {
	c := &apConn{
		codec:        codec,
		cfg:          cfg,
		reqs:         make(chan apKeyReq, 32),
		done:         make(chan struct{}),
		productReady: make(chan struct{}),
	}
	go c.serve()
	return c
}

func (c *apConn) isClosed() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *apConn) close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		c.codec.close()
	}
	c.mu.Unlock()
}

func (c *apConn) isNonPremium() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.productKnown && !c.premium
}

func (c *apConn) accountCountry() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.country
}

func (c *apConn) waitProduct() error {
	timer := time.NewTimer(c.cfg.productDur())
	defer timer.Stop()
	select {
	case <-c.productReady:
		if c.isNonPremium() {
			return errAPPremium
		}
		return nil
	case <-c.done:
		return errAPNetwork
	case <-timer.C:
		return nil
	}
}

func (c *apConn) audioKey(track [16]byte, file [20]byte) ([16]byte, error) {
	if c.isNonPremium() {
		return [16]byte{}, errAPPremium
	}
	deadline := time.Now().Add(c.cfg.keyDur())
	req := apKeyReq{
		media:    apMediaKey{track: track, file: file},
		reply:    make(chan apKeyResult, 1),
		deadline: deadline,
	}
	timer := time.NewTimer(c.cfg.keyDur())
	defer timer.Stop()
	select {
	case c.reqs <- req:
	case <-c.done:
		return [16]byte{}, errors.New("Spotify access point closed")
	case <-timer.C:
		return [16]byte{}, errors.New("Spotify did not return an audio key in time")
	}
	select {
	case res := <-req.reply:
		return res.key, res.err
	case <-c.done:
		return [16]byte{}, errors.New("Spotify access point closed")
	case <-timer.C:
		return [16]byte{}, errors.New("Spotify did not return an audio key in time")
	}
}

type apIncoming struct {
	cmd  byte
	body []byte
	err  error
}

func (c *apConn) serve() {
	defer func() {
		c.close()
		close(c.done)
	}()

	incoming := make(chan apIncoming, 8)
	go func() {
		for {
			cmd, body, err := c.codec.readPacket(time.Now().Add(c.cfg.idleDur()))
			select {
			case incoming <- apIncoming{cmd: cmd, body: body, err: err}:
			case <-c.done:
				return
			}
			if err != nil {
				return
			}
		}
	}()

	// In-memory bounded audio key cache (never persisted to disk).
	cache := make(map[apMediaKey][16]byte)
	var nextSeq uint32
	var pending *struct {
		seq uint32
		req apKeyReq
	}

	failPending := func(err error) {
		if pending != nil {
			pending.req.reply <- apKeyResult{err: err}
			pending = nil
		}
	}
	defer failPending(errors.New("Spotify access point closed"))

	for {
		var reqCh chan apKeyReq
		var pendingTimer <-chan time.Time
		var timer *time.Timer
		if pending == nil {
			reqCh = c.reqs
		} else {
			wait := time.Until(pending.req.deadline)
			if wait <= 0 {
				failPending(errors.New("Spotify audio-key request timed out"))
				continue
			}
			timer = time.NewTimer(wait)
			pendingTimer = timer.C
		}

		select {
		case pkt := <-incoming:
			if timer != nil {
				timer.Stop()
			}
			if pkt.err != nil {
				return
			}
			switch pkt.cmd {
			case apCmdPing:
				dl := time.Now().Add(apWriteTimeout)
				if pending != nil && pending.req.deadline.Before(dl) {
					dl = pending.req.deadline
				}
				if err := c.codec.writePacket(apCmdPong, []byte{0, 0, 0, 0}, dl); err != nil {
					return
				}
			case apCmdCountry:
				if len(pkt.body) == 2 && isASCIIAlpha(pkt.body[0]) && isASCIIAlpha(pkt.body[1]) {
					c.mu.Lock()
					c.country = strings.ToUpper(string(pkt.body))
					c.mu.Unlock()
				}
			case apCmdProduct:
				if prem, ok := parseProductXML(pkt.body); ok {
					c.mu.Lock()
					first := !c.productKnown
					c.productKnown = true
					c.premium = prem
					if first {
						close(c.productReady)
					}
					c.mu.Unlock()
					if !prem {
						clear(cache)
						failPending(errAPPremium)
					}
				}
			case apCmdKey, apCmdKeyFailed:
				if len(pkt.body) < 4 || pending == nil {
					continue
				}
				seq := binary.BigEndian.Uint32(pkt.body[:4])
				if seq != pending.seq {
					continue
				}
				req := pending.req
				pending = nil
				if pkt.cmd == apCmdKey {
					if len(pkt.body) < 20 {
						req.reply <- apKeyResult{err: errors.New("Spotify returned an invalid audio key")}
						continue
					}
					var key [16]byte
					copy(key[:], pkt.body[4:20])
					if len(cache) >= apKeyCacheCap {
						clear(cache)
					}
					cache[req.media] = key
					req.reply <- apKeyResult{key: key}
				} else {
					var err error = errAPThrottled
					if len(pkt.body) >= 6 && binary.BigEndian.Uint16(pkt.body[4:6]) == 1 {
						err = errAPDenied
					}
					req.reply <- apKeyResult{err: err}
				}
			}

		case req := <-reqCh:
			if time.Now().After(req.deadline) {
				req.reply <- apKeyResult{err: errors.New("Spotify audio-key request timed out")}
				continue
			}
			if c.isNonPremium() {
				req.reply <- apKeyResult{err: errAPPremium}
				continue
			}
			if key, ok := cache[req.media]; ok {
				req.reply <- apKeyResult{key: key}
				continue
			}
			body := make([]byte, 42)
			copy(body[0:20], req.media.file[:])
			copy(body[20:36], req.media.track[:])
			binary.BigEndian.PutUint32(body[36:40], nextSeq)
			// bytes 40..42 are zero
			dl := time.Now().Add(apWriteTimeout)
			if req.deadline.Before(dl) {
				dl = req.deadline
			}
			if err := c.codec.writePacket(apCmdRequestKey, body, dl); err != nil {
				req.reply <- apKeyResult{err: err}
				return
			}
			pending = &struct {
				seq uint32
				req apKeyReq
			}{seq: nextSeq, req: req}
			nextSeq++

		case <-pendingTimer:
			failPending(errors.New("Spotify audio-key request timed out"))
		}
	}
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// apManager lazily opens and reuses an Access Point session for the signed-in account.
type apManager struct {
	mu   sync.Mutex
	conn *apConn
	cfg  *apConfig
}

func (m *apManager) close() {
	m.mu.Lock()
	conn := m.conn
	m.conn = nil
	m.mu.Unlock()
	if conn != nil {
		conn.close()
	}
}

func (m *apManager) country() string {
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	if conn != nil {
		return conn.accountCountry()
	}
	return ""
}

func (m *apManager) getConn(ctx context.Context, addresses []string, token, username, deviceID string) (*apConn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn != nil && !m.conn.isClosed() {
		return m.conn, nil
	}
	codec, canonical, err := apOpenSession(ctx, addresses, token, deviceID, m.cfg)
	if err != nil {
		return nil, err
	}
	if username != "" && !strings.EqualFold(canonical, username) {
		codec.close()
		return nil, errAPCredentials
	}
	conn := startAPConn(codec, m.cfg)
	if err := conn.waitProduct(); err != nil {
		conn.close()
		return nil, err
	}
	m.conn = conn
	return conn, nil
}

func (m *apManager) audioKey(ctx context.Context, addresses []string, token, username, deviceID string, track [16]byte, file [20]byte) ([16]byte, error) {
	conn, err := m.getConn(ctx, addresses, token, username, deviceID)
	if err != nil {
		return [16]byte{}, err
	}
	key, err := conn.audioKey(track, file)
	if err != nil && !apIsTerminalError(err) && conn.isClosed() {
		// One lazy reconnect if the idle connection closed right before our request.
		conn, err = m.getConn(ctx, addresses, token, username, deviceID)
		if err != nil {
			return [16]byte{}, err
		}
		return conn.audioKey(track, file)
	}
	return key, err
}
