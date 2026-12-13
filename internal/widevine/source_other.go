//go:build !windows && !darwin && !linux

package widevine

const Library = "libwidevinecdm.so"
const osTag = ""

func places() []place { return nil }
