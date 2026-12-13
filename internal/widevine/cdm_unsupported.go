//go:build !((windows || darwin || linux) && (amd64 || arm64))

package widevine

import "errors"

var errUnsupportedPlatform = errors.New("widevine: unsupported platform for pure-Go CDM host")

// Supported reports whether this OS/architecture has the pure-Go Widevine CDM host.
func Supported() bool { return false }

// Cdm is a stub on unsupported platforms.
type Cdm struct{}

func Open(string) (*Cdm, error)                                       { return nil, errUnsupportedPlatform }
func (*Cdm) Challenge([]byte) ([]byte, error)                         { return nil, errUnsupportedPlatform }
func (*Cdm) Accept([]byte) error                                      { return errUnsupportedPlatform }
func (*Cdm) Decrypt([]byte, []byte, []byte, []Subsample) ([]byte, error) { return nil, errUnsupportedPlatform }
func (*Cdm) Close()                                                   {}
