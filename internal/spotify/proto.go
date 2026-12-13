package spotify

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"math/bits"
	"strings"
)

// Protobuf wire types.
const (
	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

var errBadProto = errors.New("spotify: invalid protobuf message")

// protoWriter appends protobuf fields onto a byte buffer.
// Every method writes unconditionally so proto2 required zero-valued fields
// (such as enum 0 or empty submessages) are preserved when needed.
type protoWriter struct {
	buf []byte
}

func (w *protoWriter) bytes() []byte { return w.buf }

func (w *protoWriter) tag(field uint32, wire uint32) {
	w.varint(uint64(field)<<3 | uint64(wire))
}

func (w *protoWriter) varint(v uint64) {
	w.buf = binary.AppendUvarint(w.buf, v)
}

func (w *protoWriter) uint64(field uint32, v uint64) {
	w.tag(field, wireVarint)
	w.varint(v)
}

func (w *protoWriter) int32(field uint32, v int32) {
	w.tag(field, wireVarint)
	w.varint(uint64(int64(v)))
}

func (w *protoWriter) int64(field uint32, v int64) {
	w.tag(field, wireVarint)
	w.varint(uint64(v))
}

func (w *protoWriter) sint32(field uint32, v int32) {
	w.tag(field, wireVarint)
	w.varint(encodeZigZag32(v))
}

func (w *protoWriter) bool(field uint32, v bool) {
	w.tag(field, wireVarint)
	if v {
		w.buf = append(w.buf, 1)
	} else {
		w.buf = append(w.buf, 0)
	}
}

func (w *protoWriter) rawBytes(field uint32, b []byte) {
	w.tag(field, wireBytes)
	w.varint(uint64(len(b)))
	w.buf = append(w.buf, b...)
}

func (w *protoWriter) str(field uint32, s string) {
	w.tag(field, wireBytes)
	w.varint(uint64(len(s)))
	w.buf = append(w.buf, s...)
}

func (w *protoWriter) optStr(field uint32, s string) {
	if s != "" {
		w.str(field, s)
	}
}

func (w *protoWriter) msg(field uint32, build func(*protoWriter)) {
	var sub protoWriter
	build(&sub)
	w.rawBytes(field, sub.buf)
}

func (w *protoWriter) packedInt32(field uint32, vals []int32) {
	if len(vals) == 0 {
		return
	}
	var sub protoWriter
	for _, v := range vals {
		sub.varint(uint64(int64(v)))
	}
	w.rawBytes(field, sub.buf)
}

func (w *protoWriter) fixed64(field uint32, v uint64) {
	w.tag(field, wireFixed64)
	w.buf = binary.LittleEndian.AppendUint64(w.buf, v)
}

func (w *protoWriter) float64(field uint32, v float64) {
	w.fixed64(field, math.Float64bits(v))
}

func encodeZigZag32(v int32) uint64 {
	return uint64((uint32(v) << 1) ^ uint32(v>>31))
}

func decodeZigZag32(v uint64) int32 {
	u := uint32(v)
	return int32((u >> 1) ^ uint32(-int32(u&1)))
}

// protoField holds one decoded wire field from a protobuf message.
type protoField struct {
	num  uint32
	wire uint32
	u64  uint64 // wireVarint, wireFixed64, wireFixed32
	data []byte // wireBytes
}

func (f protoField) str() string    { return string(f.data) }
func (f protoField) int32() int32   { return int32(f.u64) }
func (f protoField) int64() int64   { return int64(f.u64) }
func (f protoField) sint32() int32  { return decodeZigZag32(f.u64) }
func (f protoField) bool() bool     { return f.u64 != 0 }
func (f protoField) float64() float64 { return math.Float64frombits(f.u64) }

// protoReader walks the fields of an encoded protobuf message without copying.
type protoReader struct {
	b []byte
}

func (r *protoReader) more() bool { return len(r.b) > 0 }

func (r *protoReader) next() (protoField, error) {
	tag, n := binary.Uvarint(r.b)
	if n <= 0 {
		return protoField{}, errBadProto
	}
	r.b = r.b[n:]
	num := uint32(tag >> 3)
	wire := uint32(tag & 7)
	if num == 0 {
		return protoField{}, errBadProto
	}
	f := protoField{num: num, wire: wire}
	switch wire {
	case wireVarint:
		v, n := binary.Uvarint(r.b)
		if n <= 0 {
			return protoField{}, errBadProto
		}
		r.b = r.b[n:]
		f.u64 = v
	case wireFixed64:
		if len(r.b) < 8 {
			return protoField{}, errBadProto
		}
		f.u64 = binary.LittleEndian.Uint64(r.b[:8])
		r.b = r.b[8:]
	case wireBytes:
		length, n := binary.Uvarint(r.b)
		if n <= 0 || length > uint64(len(r.b)-n) {
			return protoField{}, errBadProto
		}
		r.b = r.b[n:]
		f.data = r.b[:length]
		r.b = r.b[length:]
	case wireFixed32:
		if len(r.b) < 4 {
			return protoField{}, errBadProto
		}
		f.u64 = uint64(binary.LittleEndian.Uint32(r.b[:4]))
		r.b = r.b[4:]
	default:
		return protoField{}, errBadProto
	}
	return f, nil
}

// decodeProto visits every field in data.
func decodeProto(data []byte, fn func(protoField) error) error {
	r := protoReader{b: data}
	for r.more() {
		f, err := r.next()
		if err != nil {
			return err
		}
		if err := fn(f); err != nil {
			return err
		}
	}
	return nil
}

// decodePackedInt32 appends unpacked or packed int32 values from f.
func decodePackedInt32(f protoField, dst []int32) ([]int32, error) {
	switch f.wire {
	case wireVarint:
		return append(dst, f.int32()), nil
	case wireBytes:
		b := f.data
		for len(b) > 0 {
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return dst, errBadProto
			}
			b = b[n:]
			dst = append(dst, int32(v))
		}
		return dst, nil
	default:
		return dst, nil
	}
}

// decodeMapStringString decodes a protobuf map<string, string> entry message.
func decodeMapStringString(data []byte) (string, string, error) {
	var k, v string
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			k = f.str()
		case f.num == 2 && f.wire == wireBytes:
			v = f.str()
		}
		return nil
	})
	return k, v, err
}

// decodeMapStringBytes decodes a protobuf map<string, message> entry.
func decodeMapStringBytes(data []byte) (string, []byte, error) {
	var k string
	var v []byte
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireBytes:
			k = f.str()
		case f.num == 2 && f.wire == wireBytes:
			v = f.data
		}
		return nil
	})
	return k, v, err
}

// decodeMapUint32Bytes decodes a protobuf map<uint32, message> entry.
func decodeMapUint32Bytes(data []byte) (uint32, []byte, error) {
	var k uint32
	var v []byte
	err := decodeProto(data, func(f protoField) error {
		switch {
		case f.num == 1 && f.wire == wireVarint:
			k = uint32(f.u64)
		case f.num == 2 && f.wire == wireBytes:
			v = f.data
		}
		return nil
	})
	return k, v, err
}

// Spotify Base62 <-> 16-byte GID conversion (matches spotifyapis/src/id.rs).

const base62Alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// encodeBase62 encodes a 16-byte Spotify binary GID into its 22-character base62 ID.
func encodeBase62(gid []byte) (string, bool) {
	if len(gid) != 16 {
		return "", false
	}
	hi := binary.BigEndian.Uint64(gid[0:8])
	lo := binary.BigEndian.Uint64(gid[8:16])
	var out [22]byte
	for i := 21; i >= 0; i-- {
		var rem uint64
		hi, rem = bits.Div64(0, hi, 62)
		lo, rem = bits.Div64(rem, lo, 62)
		out[i] = base62Alphabet[rem]
	}
	return string(out[:]), true
}

// decodeBase62 decodes a 22-character Spotify base62 ID into its 16-byte GID.
func decodeBase62(id string) ([16]byte, bool) {
	if len(id) != 22 {
		return [16]byte{}, false
	}
	var hi, lo uint64
	for i := range 22 {
		var d uint64
		c := id[i]
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case c >= 'a' && c <= 'z':
			d = uint64(c-'a') + 10
		case c >= 'A' && c <= 'Z':
			d = uint64(c-'A') + 36
		default:
			return [16]byte{}, false
		}
		hiCarry, hiProd := bits.Mul64(hi, 62)
		if hiCarry != 0 {
			return [16]byte{}, false
		}
		loCarry, loProd := bits.Mul64(lo, 62)
		hiNext, c1 := bits.Add64(hiProd, loCarry, 0)
		if c1 != 0 {
			return [16]byte{}, false
		}
		loNext, c2 := bits.Add64(loProd, d, 0)
		hiNext, c3 := bits.Add64(hiNext, 0, c2)
		if c3 != 0 {
			return [16]byte{}, false
		}
		hi, lo = hiNext, loNext
	}
	var gid [16]byte
	binary.BigEndian.PutUint64(gid[0:8], hi)
	binary.BigEndian.PutUint64(gid[8:16], lo)
	return gid, true
}

// Spotify image URL & URI helpers (matches crates/spotify/src/wire.rs).

const imageCDN = "https://image-cdn-fa.spotifycdn.com/image/"

func imageURL(fileID []byte) string {
	if len(fileID) == 0 {
		return ""
	}
	return imageCDN + hex.EncodeToString(fileID)
}

func fetchableURL(u string) bool {
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")
}

func isHex40(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func playlistImageURL(addr string) string {
	if ids, ok := strings.CutPrefix(addr, "spotify:mosaic:"); ok {
		parts := strings.Split(ids, ":")
		if len(parts) != 4 {
			return ""
		}
		for _, p := range parts {
			if !isHex40(p) {
				return ""
			}
		}
		return "https://mosaic.scdn.co/640/" + parts[0] + parts[1] + parts[2] + parts[3]
	}
	if id, ok := strings.CutPrefix(addr, "spotify:image:"); ok {
		if isHex40(id) {
			return imageCDN + id
		}
		return ""
	}
	if fetchableURL(addr) {
		return addr
	}
	return ""
}

func shareURL(kind, id string) string {
	if id == "" {
		return ""
	}
	return "https://open.spotify.com/" + kind + "/" + id
}
