//go:build !windows && !darwin

package soundcloud

// UserAgent is the browser the source says it is, to the API, to SoundCloud's
// media and to the sign-in window: the bot check scores a request against the
// browser its cookie came from, so the window should present it too. It's
// the browser the window's engine is on each system: WebKitGTK here.
const UserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15"
