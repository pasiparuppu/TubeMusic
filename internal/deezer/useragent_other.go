//go:build !windows && !darwin

package deezer

// UserAgent is the browser the source presents to Deezer's gateway, media,
// and sign-in window. Matching WebKitGTK on Linux avoids anti-bot mismatches.
const UserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15"
