package spotify

import (
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"math/bits"
)

// Pure-Go implementation of the Shannon stream cipher & MAC used by Spotify's
// Access Point protocol, matching the Rust `shannon` crate (0.2.0).

const (
	shannonN         = 16
	shannonFold      = shannonN
	shannonInitKonst = 0x6996c53a
	shannonKeyP      = 13
)

var errShannonMAC = errors.New("spotify: shannon MAC mismatch")

type shannon struct {
	r     [shannonN]uint32
	crc   [shannonN]uint32
	initR [shannonN]uint32
	konst uint32
	sbuf  uint32
	mbuf  uint32
	nbuf  uint
}

func sbox1(w uint32) uint32 {
	w ^= bits.RotateLeft32(w, 5) | bits.RotateLeft32(w, 7)
	w ^= bits.RotateLeft32(w, 19) | bits.RotateLeft32(w, 22)
	return w
}

func sbox2(w uint32) uint32 {
	w ^= bits.RotateLeft32(w, 7) | bits.RotateLeft32(w, 22)
	w ^= bits.RotateLeft32(w, 5) | bits.RotateLeft32(w, 19)
	return w
}

func newShannon(key []byte) *shannon {
	c := &shannon{konst: shannonInitKonst}
	c.r[0] = 1
	c.r[1] = 1
	for i := 2; i < shannonN; i++ {
		c.r[i] = c.r[i-1] + c.r[i-2]
	}
	c.loadKey(key)
	c.genKonst()
	c.initR = c.r
	return c
}

func (c *shannon) genKonst() {
	c.konst = c.r[0]
}

func (c *shannon) cycle() {
	t := c.r[12] ^ c.r[13] ^ c.konst
	t = sbox1(t) ^ bits.RotateLeft32(c.r[0], 1)
	for i := 1; i < shannonN; i++ {
		c.r[i-1] = c.r[i]
	}
	c.r[shannonN-1] = t
	t = sbox2(c.r[2] ^ c.r[15])
	c.r[0] ^= t
	c.sbuf = t ^ c.r[8] ^ c.r[12]
}

func (c *shannon) diffuse() {
	for range shannonFold {
		c.cycle()
	}
}

func (c *shannon) loadKey(key []byte) {
	for i := 0; i < len(key); i += 4 {
		var w uint32
		if i+4 <= len(key) {
			w = binary.LittleEndian.Uint32(key[i : i+4])
		} else {
			var extra [4]byte
			copy(extra[:], key[i:])
			w = binary.LittleEndian.Uint32(extra[:])
		}
		c.r[shannonKeyP] ^= w
		c.cycle()
	}
	c.r[shannonKeyP] ^= uint32(len(key))
	c.cycle()

	c.crc = c.r
	c.diffuse()
	for i := range shannonN {
		c.r[i] ^= c.crc[i]
	}
}

func (c *shannon) nonce(nonce []byte) {
	c.r = c.initR
	c.konst = shannonInitKonst
	c.loadKey(nonce)
	c.genKonst()
	c.nbuf = 0
}

func (c *shannon) nonceU32(n uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], n)
	c.nonce(b[:])
}

func (c *shannon) crcFunc(v uint32) {
	t := c.crc[0] ^ c.crc[2] ^ c.crc[15] ^ v
	for j := 1; j < shannonN; j++ {
		c.crc[j-1] = c.crc[j]
	}
	c.crc[shannonN-1] = t
}

func (c *shannon) macFunc(v uint32) {
	c.crcFunc(v)
	c.r[shannonKeyP] ^= v
}

// encrypt encrypts buf in place while accumulating plaintext into the MAC.
func (c *shannon) encrypt(buf []byte) {
	i := 0
	if c.nbuf != 0 {
		for c.nbuf > 0 {
			if i >= len(buf) {
				return
			}
			shift := 32 - c.nbuf
			c.mbuf ^= uint32(buf[i]) << shift
			buf[i] ^= byte(c.sbuf >> shift)
			c.nbuf -= 8
			i++
		}
		c.macFunc(c.mbuf)
	}
	for ; i+4 <= len(buf); i += 4 {
		c.cycle()
		t := binary.LittleEndian.Uint32(buf[i : i+4])
		c.macFunc(t)
		binary.LittleEndian.PutUint32(buf[i:i+4], t^c.sbuf)
	}
	if i < len(buf) {
		c.cycle()
		c.mbuf = 0
		c.nbuf = 32
		for ; i < len(buf); i++ {
			shift := 32 - c.nbuf
			c.mbuf ^= uint32(buf[i]) << shift
			buf[i] ^= byte(c.sbuf >> shift)
			c.nbuf -= 8
		}
	}
}

// decrypt decrypts buf in place while accumulating recovered plaintext into the MAC.
func (c *shannon) decrypt(buf []byte) {
	i := 0
	if c.nbuf != 0 {
		for c.nbuf > 0 {
			if i >= len(buf) {
				return
			}
			shift := 32 - c.nbuf
			buf[i] ^= byte(c.sbuf >> shift)
			c.mbuf ^= uint32(buf[i]) << shift
			c.nbuf -= 8
			i++
		}
		c.macFunc(c.mbuf)
	}
	for ; i+4 <= len(buf); i += 4 {
		c.cycle()
		t := binary.LittleEndian.Uint32(buf[i:i+4]) ^ c.sbuf
		c.macFunc(t)
		binary.LittleEndian.PutUint32(buf[i:i+4], t)
	}
	if i < len(buf) {
		c.cycle()
		c.mbuf = 0
		c.nbuf = 32
		for ; i < len(buf); i++ {
			shift := 32 - c.nbuf
			buf[i] ^= byte(c.sbuf >> shift)
			c.mbuf ^= uint32(buf[i]) << shift
			c.nbuf -= 8
		}
	}
}

// finish finalizes the MAC and writes it into dst.
func (c *shannon) finish(dst []byte) {
	if c.nbuf != 0 {
		c.macFunc(c.mbuf)
	}
	c.cycle()
	c.r[shannonKeyP] ^= shannonInitKonst ^ (uint32(c.nbuf) << 3)
	c.nbuf = 0
	for i := range shannonN {
		c.r[i] ^= c.crc[i]
	}
	c.diffuse()

	for i := 0; i < len(dst); i += 4 {
		c.cycle()
		if i+4 <= len(dst) {
			binary.LittleEndian.PutUint32(dst[i:i+4], c.sbuf)
		} else {
			for j := 0; i+j < len(dst); j++ {
				dst[i+j] = byte(c.sbuf >> (8 * j))
			}
		}
	}
}

func (c *shannon) checkMAC(expected []byte) error {
	actual := make([]byte, len(expected))
	c.finish(actual)
	if subtle.ConstantTimeCompare(actual, expected) != 1 {
		return errShannonMAC
	}
	return nil
}
