package widevine

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func makeBox(kind string, body []byte) []byte {
	out := make([]byte, 0, len(body)+8)
	out = binary.BigEndian.AppendUint32(out, uint32(len(body)+8))
	out = append(out, kind...)
	out = append(out, body...)
	return out
}

func joinBytes(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func makeInitSegment(track uint32, ivSize uint8) []byte {
	tenc := makeBox("tenc", []byte{0, 0, 0, 0, 0, 0, 1, ivSize, 0})
	schi := makeBox("schi", tenc)
	sinf := makeBox("sinf", schi)

	entry := append(make([]byte, 28), sinf...)
	enca := makeBox("enca", entry)

	stsdBody := append([]byte{0, 0, 0, 0, 0, 0, 0, 1}, enca...)
	stsd := makeBox("stsd", stsdBody)
	stbl := makeBox("stbl", stsd)
	minf := makeBox("minf", stbl)

	mdhdBody := make([]byte, 12)
	mdhdBody = binary.BigEndian.AppendUint32(mdhdBody, 44100)
	mdhdBody = append(mdhdBody, make([]byte, 8)...)
	mdhd := makeBox("mdhd", mdhdBody)
	mdia := makeBox("mdia", joinBytes(mdhd, minf))

	tkhdBody := make([]byte, 12)
	tkhdBody = binary.BigEndian.AppendUint32(tkhdBody, track)
	tkhdBody = append(tkhdBody, make([]byte, 60)...)
	tkhd := makeBox("tkhd", tkhdBody)

	trak := makeBox("trak", joinBytes(tkhd, mdia))
	moov := makeBox("moov", trak)
	return joinBytes(makeBox("ftyp", []byte("isom")), moov)
}

func makeFragment(track uint32, sizes []uint32, ivs [][16]byte) []byte {
	tfhdBody := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 0}, track)
	tfhd := makeBox("tfhd", tfhdBody)

	tfdtBody := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 0}, 88200)
	tfdt := makeBox("tfdt", tfdtBody)

	sencBody := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 0}, uint32(len(ivs)))
	for _, iv := range ivs {
		sencBody = append(sencBody, iv[:]...)
	}
	senc := makeBox("senc", sencBody)

	// flags 0x000201: data_offset + sample_size
	trunBody := []byte{0, 0, 0x02, 0x01}
	trunBody = binary.BigEndian.AppendUint32(trunBody, uint32(len(sizes)))
	offsetAt := len(trunBody)
	trunBody = binary.BigEndian.AppendUint32(trunBody, 0)
	for _, sz := range sizes {
		trunBody = binary.BigEndian.AppendUint32(trunBody, sz)
	}
	trun := makeBox("trun", trunBody)
	trunLen := len(trun)

	moof := makeBox("moof", makeBox("traf", joinBytes(tfhd, tfdt, senc, trun)))
	offset := uint32(len(moof) + 8)
	at := len(moof) - trunLen + 8 + offsetAt
	binary.BigEndian.PutUint32(moof[at:at+4], offset)

	var payload []byte
	for idx, sz := range sizes {
		payload = append(payload, bytes.Repeat([]byte{byte(idx + 1)}, int(sz))...)
	}
	return joinBytes(moof, makeBox("mdat", payload))
}

func TestReadInitAndUnlock(t *testing.T) {
	data := makeInitSegment(7, 16)
	init, ok, err := ReadInit(data)
	if err != nil || !ok {
		t.Fatalf("ReadInit = (%v, %v, %v), want ok", init, ok, err)
	}
	if init.End != len(data) {
		t.Fatalf("init.End = %d, want %d", init.End, len(data))
	}
	if init.Timescale != 44100 {
		t.Fatalf("init.Timescale = %d, want 44100", init.Timescale)
	}
	if len(init.Tracks) != 1 || init.Tracks[0] != (Encrypted{Track: 7, IVSize: 16}) {
		t.Fatalf("init.Tracks = %+v, want [{7 16}]", init.Tracks)
	}
	if len(init.Entries) != 1 {
		t.Fatalf("init.Entries = %v, want 1 entry", init.Entries)
	}
	at := init.Entries[0]
	if string(data[at+4:at+8]) != "enca" {
		t.Fatalf("entry kind = %q, want enca", data[at+4:at+8])
	}

	unlocked := Unlock(data, init.Entries)
	if string(data[at+4:at+8]) != "enca" {
		t.Fatal("Unlock mutated input slice")
	}
	if string(unlocked[at+4:at+8]) != "mp4a" {
		t.Fatalf("unlocked kind = %q, want mp4a", unlocked[at+4:at+8])
	}
	reinit, ok, err := ReadInit(unlocked)
	if err != nil || !ok || reinit.End != init.End {
		t.Fatalf("ReadInit(unlocked) = (%+v, %v, %v)", reinit, ok, err)
	}
	if len(reinit.Entries) != 0 {
		t.Fatalf("unlocked still has encrypted entries: %v", reinit.Entries)
	}
}

func TestTruncatedAndMalformedInit(t *testing.T) {
	data := makeInitSegment(1, 16)
	if init, ok, err := ReadInit(data[:len(data)-20]); init != nil || ok || err != nil {
		t.Fatalf("truncated init = (%v, %v, %v), want (nil, false, nil)", init, ok, err)
	}
	if init, ok, err := ReadInit(nil); init != nil || ok || err != nil {
		t.Fatalf("empty init = (%v, %v, %v), want (nil, false, nil)", init, ok, err)
	}
	if _, ok, err := ReadInit([]byte{0, 0, 0, 3, 'f', 't', 'y', 'p'}); ok || !errors.Is(err, ErrMalformedBox) {
		t.Fatalf("size=3 box = (ok=%v, err=%v), want ErrMalformedBox", ok, err)
	}
	if _, ok, err := ReadInit([]byte{0, 0, 0, 0, 'f', 't', 'y', 'p'}); ok || !errors.Is(err, ErrMalformedBox) {
		t.Fatalf("size=0 box = (ok=%v, err=%v), want ErrMalformedBox", ok, err)
	}
}

func TestReadFragmentSamplesAndPartial(t *testing.T) {
	ivs := [][16]byte{
		{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1},
		{2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2},
		{3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3},
	}
	sizes := []uint32{10, 20, 30}
	initBytes := makeInitSegment(1, 16)
	fragBytes := makeFragment(1, sizes, ivs)
	stream := joinBytes(initBytes, fragBytes)

	init, ok, err := ReadInit(stream)
	if err != nil || !ok {
		t.Fatalf("ReadInit failed: %v", err)
	}

	step, err := ReadFragment(stream[init.End:], init.End, init)
	if err != nil {
		t.Fatalf("ReadFragment err = %v", err)
	}
	if step.Kind != StepFragment {
		t.Fatalf("step.Kind = %v, want StepFragment", step.Kind)
	}
	if step.Next != len(stream) {
		t.Fatalf("step.Next = %d, want %d", step.Next, len(stream))
	}
	if !step.HasDecode || step.Decode != 88200 {
		t.Fatalf("decode = (%d, %v), want (88200, true)", step.Decode, step.HasDecode)
	}
	if len(step.Samples) != 3 {
		t.Fatalf("samples = %d, want 3", len(step.Samples))
	}
	for i, s := range step.Samples {
		want := bytes.Repeat([]byte{byte(i + 1)}, s.Len)
		if !bytes.Equal(stream[s.Start:s.End()], want) {
			t.Fatalf("sample %d payload mismatch", i)
		}
		if s.IV != ivs[i] {
			t.Fatalf("sample %d IV mismatch", i)
		}
	}

	// Half-arrived mdat waits as StepPartial.
	partial, err := ReadFragment(stream[init.End:len(stream)-5], init.End, init)
	if err != nil || partial.Kind != StepPartial {
		t.Fatalf("partial mdat = (%+v, %v), want StepPartial", partial, err)
	}
	// Half-arrived moof waits as StepPartial.
	partial, err = ReadFragment(stream[init.End:init.End+12], init.End, init)
	if err != nil || partial.Kind != StepPartial {
		t.Fatalf("partial moof = (%+v, %v), want StepPartial", partial, err)
	}
}

func TestReadFragmentSkipsNonFragmentBox(t *testing.T) {
	data := joinBytes(makeBox("free", make([]byte, 16)), makeBox("moof", nil))
	step, err := ReadFragment(data, 0, &Init{})
	if err != nil || step.Kind != StepOther || step.Next != 24 {
		t.Fatalf("step = (%+v, %v), want StepOther next=24", step, err)
	}
}

func TestReadSencInferredIVSizeAndSubsamples(t *testing.T) {
	// 8-byte IVs when tenc declared 16.
	sencBody := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 0}, 2)
	sencBody = append(sencBody, bytes.Repeat([]byte{9}, 8)...)
	sencBody = append(sencBody, bytes.Repeat([]byte{8}, 8)...)
	raw := makeBox("senc", sencBody)
	b, state := readBox(raw, 0, len(raw))
	if state != boxOK {
		t.Fatalf("readBox state = %v", state)
	}
	ivs, subs := readSenc(raw, b, 16, 2)
	if len(ivs) != 2 || len(subs) != 2 {
		t.Fatalf("ivs=%d subs=%d, want 2/2", len(ivs), len(subs))
	}
	if !bytes.Equal(ivs[0][:8], bytes.Repeat([]byte{9}, 8)) || !bytes.Equal(ivs[0][8:], make([]byte, 8)) {
		t.Fatalf("inferred 8-byte iv not zero-padded: %x", ivs[0])
	}

	// Subsample encryption flag (0x02).
	subBody := []byte{0, 0, 0, 0x02}
	subBody = binary.BigEndian.AppendUint32(subBody, 1)
	subBody = append(subBody, bytes.Repeat([]byte{7}, 16)...)
	subBody = binary.BigEndian.AppendUint16(subBody, 1)
	subBody = binary.BigEndian.AppendUint16(subBody, 16)
	subBody = binary.BigEndian.AppendUint32(subBody, 64)
	subRaw := makeBox("senc", subBody)
	sb, state := readBox(subRaw, 0, len(subRaw))
	if state != boxOK {
		t.Fatalf("readBox state = %v", state)
	}
	ivs, subs = readSenc(subRaw, sb, 16, 1)
	if len(ivs) != 1 || len(subs) != 1 || len(subs[0]) != 1 {
		t.Fatalf("unexpected subsampled senc result: ivs=%v subs=%v", ivs, subs)
	}
	if subs[0][0] != (Subsample{Clear: 16, Cipher: 64}) {
		t.Fatalf("subsample = %+v, want {16 64}", subs[0][0])
	}
}

func TestReadTrunRefusesOversizedSampleCount(t *testing.T) {
	trunBody := []byte{0, 0, 0x02, 0x00}
	trunBody = binary.BigEndian.AppendUint32(trunBody, 0xffffffff)
	raw := makeBox("trun", trunBody)
	b, state := readBox(raw, 0, len(raw))
	if state != boxOK {
		t.Fatalf("readBox state = %v", state)
	}
	if _, err := readTrun(raw, b, tfhdInfo{}); !errors.Is(err, ErrOversizedSampleCount) {
		t.Fatalf("readTrun err = %v, want ErrOversizedSampleCount", err)
	}
}

func TestExtent(t *testing.T) {
	b := makeBox("moof", make([]byte, 8))
	kind, total, ok := Extent(b[:8])
	if !ok || string(kind[:]) != "moof" || total != 16 {
		t.Fatalf("Extent = (%q, %d, %v), want (moof, 16, true)", kind, total, ok)
	}
	// 64-bit extended size.
	ext := make([]byte, 16)
	binary.BigEndian.PutUint32(ext[0:4], 1)
	copy(ext[4:8], "mdat")
	binary.BigEndian.PutUint64(ext[8:16], 1024)
	kind, total, ok = Extent(ext)
	if !ok || string(kind[:]) != "mdat" || total != 1024 {
		t.Fatalf("Extent(64-bit) = (%q, %d, %v), want (mdat, 1024, true)", kind, total, ok)
	}
	// Invalid size 0 / 4.
	if _, _, ok := Extent([]byte{0, 0, 0, 0, 'm', 'o', 'o', 'f'}); ok {
		t.Fatal("Extent accepted size 0")
	}
	if _, _, ok := Extent([]byte{0, 0, 0, 4, 'm', 'o', 'o', 'f'}); ok {
		t.Fatal("Extent accepted size 4")
	}
}
