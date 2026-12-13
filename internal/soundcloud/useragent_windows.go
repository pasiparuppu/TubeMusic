package soundcloud

// UserAgent is the browser the source says it is, to the API, to SoundCloud's
// media and to the sign-in window: the bot check scores a request against the
// browser its cookie came from, so the window should present it too. It's
// the browser the window's engine is on each system: Edge's Chromium here.
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36 Edg/141.0.0.0"
