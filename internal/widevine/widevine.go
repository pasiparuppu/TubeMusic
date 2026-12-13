// Package widevine hosts the system Widevine Content Decryption Module (CDM)
// in pure Go (CGO_ENABLED=0) through the public Chromium cdm::ContentDecryptionModule_11
// and _10 ABI, and parses ISO-BMFF CENC fragmented MP4 streams for in-memory playback.
//
// No Widevine binary is bundled and no device or content keys are ever extracted:
// the system module keeps its keys sealed inside itself and performs challenge
// generation and sample decryption internally.
package widevine

import (
	"encoding/binary"
	"errors"
	"sync"
)

const (
	// EnvCDMPath is the primary environment variable naming an explicit CDM library path.
	EnvCDMPath = "TUBEMUSIC_WIDEVINE_CDM"
	// EnvLegacyCDMPath is Sonora's environment variable naming an explicit CDM library path.
	EnvLegacyCDMPath = "SONORA_WIDEVINE_CDM"
	// EnvSkipBrowsers skips browser discovery when set to a non-empty value.
	EnvSkipBrowsers = "TUBEMUSIC_WIDEVINE_SKIP_BROWSERS"
	// EnvLegacySkipBrowsers is Sonora's environment variable to skip browser discovery.
	EnvLegacySkipBrowsers = "SONORA_WIDEVINE_SKIP_BROWSERS"

	// KeyFormat is the HLS EXT-X-KEY KEYFORMAT URI identifying Widevine.
	KeyFormat = "urn:uuid:edef8ba9-79d6-4ace-a3c8-27dcd51d21ed"
)

// SystemID is the 16-byte Widevine DRM system ID used in PSSH boxes.
var SystemID = [16]byte{
	0xed, 0xef, 0x8b, 0xa9, 0x79, 0xd6, 0x4a, 0xce,
	0xa3, 0xc8, 0x27, 0xdc, 0xd5, 0x1d, 0x21, 0xed,
}

var licensingMu sync.Mutex

// Licensing returns the global mutex that serializes CDM license challenge ->
// license accept exchanges. A Widevine CDM session can only have one pending
// license challenge in flight at a time, while decryption of already-licensed
// keys needs no such lock.
func Licensing() *sync.Mutex {
	return &licensingMu
}

// PSSH builds the ISO-BMFF pssh box containing a WidevineCencHeader protobuf
// naming keyID, as expected by cdm::ContentDecryptionModule::CreateSessionAndGenerateRequest.
func PSSH(keyID []byte) []byte {
	payload := cencHeader(keyID)
	total := 4 + 4 + 4 + len(SystemID) + 4 + len(payload)
	out := make([]byte, 0, total)
	out = binary.BigEndian.AppendUint32(out, uint32(total))
	out = append(out, 'p', 's', 's', 'h')
	out = append(out, 0, 0, 0, 0) // version 0, flags 0
	out = append(out, SystemID[:]...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(payload)))
	out = append(out, payload...)
	return out
}

// cencHeader encodes WidevineCencHeader protobuf:
//   - field 1 (varint): algorithm = 1 (AESCTR)
//   - field 2 (bytes):  key_id = keyID
//   - field 3 (bytes):  provider = ""
//   - field 6 (bytes):  policy = ""
func cencHeader(keyID []byte) []byte {
	out := make([]byte, 0, len(keyID)+12)
	out = append(out, 0x08, 0x01)
	out = append(out, 0x12)
	out = appendVarint(out, uint64(len(keyID)))
	out = append(out, keyID...)
	out = append(out, 0x1a, 0x00)
	out = append(out, 0x32, 0x00)
	return out
}

func appendVarint(out []byte, v uint64) []byte {
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	return append(out, byte(v))
}

// Available reports whether this platform supports hosting a Widevine CDM
// and a CDM module is currently present on the machine.
func Available() bool {
	return Supported() && Find() != nil
}

// Require verifies that this platform supports hosting a Widevine CDM and that
// a module can be located on this machine.
func Require() error {
	if !Supported() {
		return errors.New("widevine: this platform is not supported by the pure-Go CDM host")
	}
	if Find() == nil {
		return errors.New("widevine: no Widevine CDM module was found on this machine")
	}
	return nil
}
