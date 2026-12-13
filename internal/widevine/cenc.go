package widevine

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
)

// ISO-BMFF / CENC (ISO/IEC 23001-7) constants.
const (
	// sampleLimit caps per-fragment sample count to guard against malformed trun/senc boxes.
	sampleLimit = 1 << 20

	fullBoxFlagsMask = 0x00ff_ffff

	// tfhd flags (ISO/IEC 14496-12).
	tfhdBaseDataOffset         = 0x000001
	tfhdSampleDescriptionIndex = 0x000002
	tfhdDefaultSampleDuration  = 0x000008
	tfhdDefaultSampleSize      = 0x000010

	// trun flags (ISO/IEC 14496-12).
	trunDataOffset        = 0x000001
	trunFirstSampleFlags  = 0x000004
	trunSampleDuration    = 0x000100
	trunSampleSize        = 0x000200
	trunSampleFlags       = 0x000400
	trunCompositionOffset = 0x000800

	// senc flags (ISO/IEC 23001-7).
	sencUseSubsampleEncryption = 0x000002
)

var (
	boxENCA = [4]byte{'e', 'n', 'c', 'a'}
	boxMP4A = [4]byte{'m', 'p', '4', 'a'}
	boxMOOV = [4]byte{'m', 'o', 'o', 'v'}
	boxTRAK = [4]byte{'t', 'r', 'a', 'k'}
	boxTKHD = [4]byte{'t', 'k', 'h', 'd'}
	boxMDIA = [4]byte{'m', 'd', 'i', 'a'}
	boxMDHD = [4]byte{'m', 'd', 'h', 'd'}
	boxSTSD = [4]byte{'s', 't', 's', 'd'}
	boxSINF = [4]byte{'s', 'i', 'n', 'f'}
	boxSCHI = [4]byte{'s', 'c', 'h', 'i'}
	boxTENC = [4]byte{'t', 'e', 'n', 'c'}
	boxMOOF = [4]byte{'m', 'o', 'o', 'f'}
	boxMDAT = [4]byte{'m', 'd', 'a', 't'}
	boxTRAF = [4]byte{'t', 'r', 'a', 'f'}
	boxTFHD = [4]byte{'t', 'f', 'h', 'd'}
	boxTFDT = [4]byte{'t', 'f', 'd', 't'}
	boxTRUN = [4]byte{'t', 'r', 'u', 'n'}
	boxSENC = [4]byte{'s', 'e', 'n', 'c'}

	// ErrMalformedBox is returned when an ISO-BMFF box header declares an impossible size.
	ErrMalformedBox = errors.New("widevine: malformed ISO-BMFF box")
	// ErrOversizedSampleCount is returned when a trun or senc box claims more samples than allowed.
	ErrOversizedSampleCount = errors.New("widevine: oversized sample count in fragment")
)

// Encrypted describes an encrypted track found in the init segment.
type Encrypted struct {
	Track  uint32
	IVSize uint8
}

// Init describes the parsed ISO-BMFF init segment (ftyp + moov).
type Init struct {
	// End is one past the last byte of moov, where the first fragment begins.
	End int
	// Entries holds the byte offsets of each enca sample entry box within the init segment.
	Entries []int
	// Tracks lists each encrypted track and its declared default IV size from tenc.
	Tracks []Encrypted
	// Timescale is the media timescale from mdia/mdhd (ticks per second).
	Timescale uint32
}

// Subsample is one (clear, cipher) byte run within a CENC encrypted sample.
// Layout matches cdm::SubsampleEntry verbatim.
type Subsample struct {
	Clear  uint32
	Cipher uint32
}

// Sample locates one encrypted sample in the stream and carries its IV and subsample layout.
type Sample struct {
	Start int
	Len   int
	IV    [16]byte
	// Subs holds (clear, cipher) subsample runs; empty means the entire sample is encrypted.
	Subs []Subsample
}

// End returns one past the last byte of the sample.
func (s Sample) End() int { return s.Start + s.Len }

// StepKind classifies what ReadFragment found at the start of a window.
type StepKind int

const (
	// StepPartial means the box (or its trailing mdat) has not arrived completely yet.
	StepPartial StepKind = iota
	// StepOther means a complete non-fragment box was found and can be skipped/copied verbatim.
	StepOther
	// StepFragment means a complete moof+mdat pair was parsed.
	StepFragment
)

// Step is the result of parsing the next top-level box in a fragmented MP4 stream.
type Step struct {
	Kind      StepKind
	Samples   []Sample
	Next      int
	Decode    uint64
	HasDecode bool
}

type box struct {
	kind  [4]byte
	body  int
	end   int
	total int
}

type boxReadState int

const (
	boxOK boxReadState = iota
	boxPartial
	boxMalformed
)

func be16(data []byte, at int) (uint16, bool) {
	if at < 0 || at+2 > len(data) {
		return 0, false
	}
	return binary.BigEndian.Uint16(data[at : at+2]), true
}

func be32(data []byte, at int) (uint32, bool) {
	if at < 0 || at+4 > len(data) {
		return 0, false
	}
	return binary.BigEndian.Uint32(data[at : at+4]), true
}

func be64(data []byte, at int) (uint64, bool) {
	if at < 0 || at+8 > len(data) {
		return 0, false
	}
	return binary.BigEndian.Uint64(data[at : at+8]), true
}

// readBox reads the ISO-BMFF box header at offset at, bounded by limit.
// Size 0 ("to EOF") and sizes < 8 (except 1 for 64-bit size) are rejected as malformed.
func readBox(data []byte, at, limit int) (box, boxReadState) {
	if at < 0 || at+8 > limit {
		return box{}, boxPartial
	}
	size32 := binary.BigEndian.Uint32(data[at : at+4])
	var kind [4]byte
	copy(kind[:], data[at+4:at+8])

	var body, total int
	switch {
	case size32 == 1:
		if at+16 > limit {
			return box{}, boxPartial
		}
		size64 := binary.BigEndian.Uint64(data[at+8 : at+16])
		if size64 < 16 || size64 > uint64(math.MaxInt) {
			return box{}, boxMalformed
		}
		body = at + 16
		total = int(size64)
	case size32 < 8:
		return box{}, boxMalformed
	default:
		body = at + 8
		total = int(size32)
	}

	if total > limit-at {
		return box{}, boxPartial
	}
	end := at + total
	if body > end {
		return box{}, boxMalformed
	}
	return box{kind: kind, body: body, end: end, total: total}, boxOK
}

// Extent parses the kind and total length of a box from its first 8-16 bytes.
func Extent(head []byte) ([4]byte, int, bool) {
	if len(head) < 8 {
		return [4]byte{}, 0, false
	}
	size32 := binary.BigEndian.Uint32(head[0:4])
	var kind [4]byte
	copy(kind[:], head[4:8])
	var total int
	switch {
	case size32 == 1:
		if len(head) < 16 {
			return [4]byte{}, 0, false
		}
		size64 := binary.BigEndian.Uint64(head[8:16])
		if size64 < 16 || size64 > uint64(math.MaxInt) {
			return [4]byte{}, 0, false
		}
		total = int(size64)
	case size32 < 8:
		return [4]byte{}, 0, false
	default:
		total = int(size32)
	}
	return kind, total, true
}

func eachChild(data []byte, body, end int, fn func(at int, b box) bool) {
	at := body
	for at+8 <= end {
		b, state := readBox(data, at, end)
		if state != boxOK {
			return
		}
		if !fn(at, b) {
			return
		}
		at += b.total
	}
}

func findChild(data []byte, body, end int, kind [4]byte) (box, bool) {
	var found box
	var ok bool
	eachChild(data, body, end, func(_ int, b box) bool {
		if b.kind == kind {
			found, ok = b, true
			return false
		}
		return true
	})
	return found, ok
}

func findDescendant(data []byte, body, end int, kind [4]byte) (box, bool) {
	var found box
	var ok bool
	eachChild(data, body, end, func(_ int, b box) bool {
		if b.kind == kind {
			found, ok = b, true
			return false
		}
		if sub, subOK := findDescendant(data, b.body, b.end, kind); subOK {
			found, ok = sub, true
			return false
		}
		return true
	})
	return found, ok
}

// ReadInit scans the front of data for the complete init segment ending at moov.
// Returns (nil, false, nil) if moov has not arrived completely yet.
// Returns (nil, false, ErrMalformedBox) if a box header is invalid.
func ReadInit(data []byte) (*Init, bool, error) {
	at := 0
	var moov box
	for {
		b, state := readBox(data, at, len(data))
		switch state {
		case boxPartial:
			return nil, false, nil
		case boxMalformed:
			return nil, false, ErrMalformedBox
		}
		if b.kind == boxMOOV {
			moov = b
			break
		}
		at += b.total
	}

	init := &Init{End: moov.end}
	eachChild(data, moov.body, moov.end, func(_ int, trak box) bool {
		if trak.kind != boxTRAK {
			return true
		}
		trackID := readTrackID(data, trak.body, trak.end)
		if ts := readTimescale(data, trak.body, trak.end); ts > 0 {
			init.Timescale = ts
		}
		stsd, ok := findDescendant(data, trak.body, trak.end, boxSTSD)
		if !ok || stsd.body+8 > stsd.end {
			return true
		}
		// stsd body: 4-byte version+flags, 4-byte entry_count, then sample entries.
		eachChild(data, stsd.body+8, stsd.end, func(entryAt int, entry box) bool {
			if entry.kind != boxENCA {
				return true
			}
			// Audio sample entry has 28 bytes of fixed header before child boxes.
			ivSize := uint8(16)
			if entry.body+28 <= entry.end {
				if sz, ok := readIVSize(data, entry.body+28, entry.end); ok {
					ivSize = sz
				}
			}
			init.Entries = append(init.Entries, entryAt)
			init.Tracks = append(init.Tracks, Encrypted{Track: trackID, IVSize: ivSize})
			return true
		})
		return true
	})
	return init, true, nil
}

func readTrackID(data []byte, body, end int) uint32 {
	tkhd, ok := findChild(data, body, end, boxTKHD)
	if !ok || tkhd.body >= tkhd.end {
		return 0
	}
	at := tkhd.body + 12
	if data[tkhd.body] != 0 {
		at = tkhd.body + 20
	}
	if at+4 > tkhd.end {
		return 0
	}
	id, _ := be32(data, at)
	return id
}

func readTimescale(data []byte, body, end int) uint32 {
	mdia, ok := findChild(data, body, end, boxMDIA)
	if !ok {
		return 0
	}
	mdhd, ok := findChild(data, mdia.body, mdia.end, boxMDHD)
	if !ok || mdhd.body >= mdhd.end {
		return 0
	}
	at := mdhd.body + 12
	if data[mdhd.body] != 0 {
		at = mdhd.body + 20
	}
	if at+4 > mdhd.end {
		return 0
	}
	ts, _ := be32(data, at)
	return ts
}

func readIVSize(data []byte, body, end int) (uint8, bool) {
	sinf, ok := findChild(data, body, end, boxSINF)
	if !ok {
		return 0, false
	}
	schi, ok := findChild(data, sinf.body, sinf.end, boxSCHI)
	if !ok {
		return 0, false
	}
	tenc, ok := findChild(data, schi.body, schi.end, boxTENC)
	if !ok || tenc.body+8 > tenc.end {
		return 0, false
	}
	// tenc body: 4-byte version+flags, 1 reserved, 1 default_isProtected, 1 default_Per_Sample_IV_Size at +7.
	return data[tenc.body+7], true
}

// Unlock returns a copy of init with every enca sample entry at entries relabeled
// to mp4a so standard MP4/AAC decoders read the decrypted fragments as clear fMP4.
func Unlock(init []byte, entries []int) []byte {
	out := bytes.Clone(init)
	for _, at := range entries {
		if at >= 0 && at+8 <= len(out) {
			copy(out[at+4:at+8], boxMP4A[:])
		}
	}
	return out
}

// ReadFragment parses the top-level box at the start of data (which sits at stream
// byte offset origin). When data starts with a complete moof followed by its complete
// mdat, StepFragment is returned with every encrypted sample's byte range (relative
// to stream start, i.e., origin + offset-in-data), IV, and subsample runs.
func ReadFragment(data []byte, origin int, init *Init) (Step, error) {
	moof, state := readBox(data, 0, len(data))
	switch state {
	case boxPartial:
		return Step{Kind: StepPartial}, nil
	case boxMalformed:
		return Step{}, ErrMalformedBox
	}
	if moof.kind != boxMOOF {
		return Step{Kind: StepOther, Next: origin + moof.end}, nil
	}
	mdat, state := readBox(data, moof.end, len(data))
	switch state {
	case boxPartial:
		return Step{Kind: StepPartial}, nil
	case boxMalformed:
		return Step{}, ErrMalformedBox
	}
	if mdat.kind != boxMDAT {
		return Step{Kind: StepOther, Next: origin + moof.end}, nil
	}

	var tracks []Encrypted
	if init != nil {
		tracks = init.Tracks
	}

	var samples []Sample
	var decode uint64
	var hasDecode bool
	var parseErr error

	eachChild(data, moof.body, moof.end, func(_ int, traf box) bool {
		if traf.kind != boxTRAF {
			return true
		}
		if !hasDecode {
			if d, ok := readDecodeTime(data, traf); ok {
				decode, hasDecode = d, true
			}
		}
		found, err := readTraf(data, origin, mdat, traf, tracks)
		if err != nil {
			parseErr = err
			return false
		}
		if len(samples) == 0 {
			samples = found
		} else {
			samples = append(samples, found...)
		}
		return true
	})
	if parseErr != nil {
		return Step{}, parseErr
	}

	return Step{
		Kind:      StepFragment,
		Samples:   samples,
		Next:      origin + mdat.end,
		Decode:    decode,
		HasDecode: hasDecode,
	}, nil
}

func readDecodeTime(data []byte, traf box) (uint64, bool) {
	tfdt, ok := findChild(data, traf.body, traf.end, boxTFDT)
	if !ok || tfdt.body >= tfdt.end {
		return 0, false
	}
	if data[tfdt.body] == 0 {
		if tfdt.body+8 > tfdt.end {
			return 0, false
		}
		v, ok := be32(data, tfdt.body+4)
		return uint64(v), ok
	}
	if tfdt.body+12 > tfdt.end {
		return 0, false
	}
	return be64(data, tfdt.body+4)
}

type tfhdInfo struct {
	hasBase     bool
	base        uint64
	hasDefSize  bool
	defaultSize uint32
}

func readTfhd(data []byte, tfhd box) tfhdInfo {
	word, ok := be32(data, tfhd.body)
	if !ok || tfhd.body+8 > tfhd.end {
		return tfhdInfo{}
	}
	flags := word & fullBoxFlagsMask
	at := tfhd.body + 8
	var info tfhdInfo
	if flags&tfhdBaseDataOffset != 0 {
		if at+8 > tfhd.end {
			return info
		}
		if b, ok := be64(data, at); ok {
			info.hasBase, info.base = true, b
		}
		at += 8
	}
	if flags&tfhdSampleDescriptionIndex != 0 {
		at += 4
	}
	if flags&tfhdDefaultSampleDuration != 0 {
		at += 4
	}
	if flags&tfhdDefaultSampleSize != 0 {
		if at+4 <= tfhd.end {
			if sz, ok := be32(data, at); ok && sz > 0 {
				info.hasDefSize, info.defaultSize = true, sz
			}
		}
	}
	return info
}

type trunInfo struct {
	offset int64
	sizes  []uint32
}

func readTrun(data []byte, trun box, tfhd tfhdInfo) (*trunInfo, error) {
	if trun.body+8 > trun.end {
		return nil, nil
	}
	word, _ := be32(data, trun.body)
	flags := word & fullBoxFlagsMask
	count32, _ := be32(data, trun.body+4)
	count := int(count32)
	if count > sampleLimit {
		return nil, ErrOversizedSampleCount
	}
	at := trun.body + 8
	var offset int64
	if flags&trunDataOffset != 0 {
		if at+4 > trun.end {
			return nil, nil
		}
		v, _ := be32(data, at)
		offset = int64(int32(v))
		at += 4
	}
	if flags&trunFirstSampleFlags != 0 {
		at += 4
	}

	capHint := count
	if capHint > 4096 {
		capHint = 4096
	}
	sizes := make([]uint32, 0, capHint)
	for i := 0; i < count; i++ {
		if flags&trunSampleDuration != 0 {
			at += 4
		}
		if flags&trunSampleSize != 0 {
			if at+4 > trun.end {
				return nil, nil
			}
			sz, _ := be32(data, at)
			sizes = append(sizes, sz)
			at += 4
		} else {
			if !tfhd.hasDefSize {
				return nil, nil
			}
			sizes = append(sizes, tfhd.defaultSize)
		}
		if flags&trunSampleFlags != 0 {
			at += 4
		}
		if flags&trunCompositionOffset != 0 {
			at += 4
		}
		if at > trun.end {
			return nil, nil
		}
	}
	return &trunInfo{offset: offset, sizes: sizes}, nil
}

func readTraf(data []byte, origin int, mdat, traf box, tracks []Encrypted) ([]Sample, error) {
	head, hasHead := findChild(data, traf.body, traf.end, boxTFHD)
	var trackID uint32
	if hasHead && head.body+8 <= head.end {
		trackID, _ = be32(data, head.body+4)
	}

	var enc *Encrypted
	for i := range tracks {
		if tracks[i].Track == trackID {
			enc = &tracks[i]
			break
		}
	}
	if enc == nil && len(tracks) == 1 {
		enc = &tracks[0]
	}
	if enc == nil {
		return nil, nil
	}

	trunBox, ok := findChild(data, traf.body, traf.end, boxTRUN)
	if !ok {
		return nil, nil
	}
	var tfhd tfhdInfo
	if hasHead {
		tfhd = readTfhd(data, head)
	}
	run, err := readTrun(data, trunBox, tfhd)
	if err != nil {
		return nil, err
	}
	if run == nil {
		return nil, nil
	}

	var base int64
	if tfhd.hasBase {
		if tfhd.base < uint64(origin) {
			return nil, nil
		}
		diff := tfhd.base - uint64(origin)
		if diff > uint64(math.MaxInt64) {
			return nil, nil
		}
		base = int64(diff)
	}
	start64 := base + run.offset
	if start64 < int64(mdat.body) || start64 > int64(mdat.end) {
		return nil, nil
	}
	start := int(start64)

	var ivs [][16]byte
	var subs [][]Subsample
	if sencBox, ok := findChild(data, traf.body, traf.end, boxSENC); ok {
		ivs, subs = readSenc(data, sencBox, enc.IVSize, len(run.sizes))
	}
	if len(ivs) == 0 && enc.IVSize != 0 {
		return nil, nil
	}

	samples := make([]Sample, 0, len(run.sizes))
	at := start
	var iv [16]byte
	for i, sz := range run.sizes {
		n := int(sz)
		if i < len(ivs) {
			iv = ivs[i]
		}
		if n < 0 || at+n > mdat.end {
			break
		}
		if n > 0 {
			var sampleSubs []Subsample
			if i < len(subs) {
				sampleSubs = subs[i]
			}
			samples = append(samples, Sample{
				Start: origin + at,
				Len:   n,
				IV:    iv,
				Subs:  sampleSubs,
			})
		}
		at += n
	}
	return samples, nil
}

func readSenc(data []byte, senc box, declared uint8, samples int) ([][16]byte, [][]Subsample) {
	if senc.body+8 > senc.end {
		return nil, nil
	}
	word, _ := be32(data, senc.body)
	flags := word & fullBoxFlagsMask
	count32, _ := be32(data, senc.body+4)
	count := int(count32)
	maxCount := samples
	if maxCount < 1 {
		maxCount = 1
	}
	maxCount *= 2
	if maxCount > sampleLimit {
		maxCount = sampleLimit
	}
	if count > maxCount {
		return nil, nil
	}
	raw := data[senc.body+8 : senc.end]
	subsampled := flags&sencUseSubsampleEncryption != 0

	for _, sz := range [4]uint8{declared, 16, 8, 0} {
		if ivs, subs, ok := fitSenc(raw, sz, count, subsampled); ok {
			return ivs, subs
		}
	}
	return nil, nil
}

func fitSenc(raw []byte, ivSize uint8, count int, subsampled bool) ([][16]byte, [][]Subsample, bool) {
	at := 0
	var ivs [][16]byte
	if ivSize > 0 {
		ivs = make([][16]byte, 0, count)
	}
	subs := make([][]Subsample, 0, count)
	for i := 0; i < count; i++ {
		if ivSize > 0 {
			sz := int(ivSize)
			if at+sz > len(raw) {
				return nil, nil, false
			}
			var iv [16]byte
			copyLen := sz
			if copyLen > 16 {
				copyLen = 16
			}
			copy(iv[:copyLen], raw[at:at+copyLen])
			ivs = append(ivs, iv)
			at += sz
		}
		if subsampled {
			runs16, ok := be16(raw, at)
			if !ok {
				return nil, nil, false
			}
			at += 2
			runs := int(runs16)
			if at+runs*6 > len(raw) {
				return nil, nil, false
			}
			pattern := make([]Subsample, 0, runs)
			for j := 0; j < runs; j++ {
				clearBytes, _ := be16(raw, at)
				cipherBytes, _ := be32(raw, at+2)
				pattern = append(pattern, Subsample{
					Clear:  uint32(clearBytes),
					Cipher: cipherBytes,
				})
				at += 6
			}
			subs = append(subs, pattern)
		} else {
			subs = append(subs, nil)
		}
	}
	if at != len(raw) {
		return nil, nil, false
	}
	return ivs, subs, true
}
