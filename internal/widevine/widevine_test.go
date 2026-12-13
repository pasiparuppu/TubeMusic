package widevine

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestCencHeaderProtobuf(t *testing.T) {
	got := cencHeader([]byte{0xaa, 0xaa, 0xaa, 0xaa})
	want := []byte{
		0x08, 0x01, 0x12, 0x04, 0xaa, 0xaa, 0xaa, 0xaa, 0x1a, 0x00, 0x32, 0x00,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("cencHeader = %x, want %x", got, want)
	}
}

func TestCencHeaderLongKeyIDMultibyteVarint(t *testing.T) {
	keyID := make([]byte, 200)
	got := cencHeader(keyID)
	wantPrefix := []byte{0x08, 0x01, 0x12, 0xc8, 0x01}
	if !bytes.HasPrefix(got, wantPrefix) {
		t.Fatalf("prefix = %x, want %x", got[:5], wantPrefix)
	}
	if wantLen := 2 + 3 + 200 + 2 + 2; len(got) != wantLen {
		t.Fatalf("len = %d, want %d", len(got), wantLen)
	}
}

func TestPSSHBoxStructure(t *testing.T) {
	keyID := bytes.Repeat([]byte{0x11}, 16)
	boxed := PSSH(keyID)
	declared := int(binary.BigEndian.Uint32(boxed[0:4]))
	if declared != len(boxed) {
		t.Fatalf("declared size = %d, actual = %d", declared, len(boxed))
	}
	if string(boxed[4:8]) != "pssh" {
		t.Fatalf("box type = %q, want pssh", boxed[4:8])
	}
	if !bytes.Equal(boxed[8:12], []byte{0, 0, 0, 0}) {
		t.Fatalf("version/flags = %x, want 00000000", boxed[8:12])
	}
	if !bytes.Equal(boxed[12:28], SystemID[:]) {
		t.Fatalf("system id = %x, want %x", boxed[12:28], SystemID)
	}
	payloadLen := int(binary.BigEndian.Uint32(boxed[28:32]))
	if payloadLen != len(boxed)-32 {
		t.Fatalf("payload size = %d, actual = %d", payloadLen, len(boxed)-32)
	}
	if !bytes.Contains(boxed[32:], keyID) {
		t.Fatalf("payload %x does not contain keyID %x", boxed[32:], keyID)
	}
}

func TestLicensingLock(t *testing.T) {
	mu := Licensing()
	if mu == nil {
		t.Fatal("Licensing() returned nil")
	}
	mu.Lock()
	mu.Unlock()
}
