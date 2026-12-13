package deezer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"bitchord/internal/music"
)

// parseARL extracts the arl value from a full Cookie header, a lone "arl=..."
// pair, or a bare hex token. It returns an error if no valid arl is present.
func parseARL(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", errors.New("deezer: the cookies carry no arl; sign in to deezer.com first")
	}
	for _, pair := range strings.Split(trimmed, ";") {
		pair = strings.TrimSpace(pair)
		name, value, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(name) == "arl" {
			value = strings.Trim(strings.TrimSpace(value), `"`)
			if validARL(value) {
				return value, nil
			}
			return "", errors.New("deezer: the arl cookie does not look like one")
		}
	}
	bare := strings.Trim(trimmed, `"`)
	if validARL(bare) {
		return bare, nil
	}
	return "", errors.New("deezer: the cookies carry no arl; sign in to deezer.com first")
}

// validARL reports whether value looks like a Deezer arl token: at least 32
// ASCII hex characters (in practice around 192).
func validARL(value string) bool {
	if len(value) < 32 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

// familyProfile is a Deezer Family account member that the session can switch to.
type familyProfile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Caption string `json:"caption,omitempty"`
}

// saved is what the Deezer source persists in session.json (0o600).
type saved struct {
	ARL      string          `json:"arl,omitempty"`
	Profile  string          `json:"profile,omitempty"`
	User     string          `json:"user,omitempty"`
	Name     string          `json:"name,omitempty"`
	ImageURL string          `json:"imageUrl,omitempty"`
	Profiles []familyProfile `json:"profiles,omitempty"`
	Recent   []music.Track   `json:"recent,omitempty"`
}

func loadSaved(path string) (saved, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return saved{}, false
	}
	var st saved
	if json.Unmarshal(data, &st) != nil {
		return saved{}, false
	}
	if st.ARL != "" && !validARL(st.ARL) {
		st.ARL = ""
	}
	return st, true
}

func saveState(path string, st saved) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

// writeFile writes data atomically with 0o600 permissions so credentials stay
// readable only by the current user.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
