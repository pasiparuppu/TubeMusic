//go:build windows

package app

import "testing"

func TestPlayTrayUIDAndExeMatch(t *testing.T) {
	if got := playTrayUID("tubemusic-play"); got != 3267230043 {
		t.Errorf("playTrayUID = %d, want 3267230043", got)
	}
	exe := `C:\Users\Test\AppData\Local\Temp\go-build222\b001\exe\bitchord.exe`
	if !matchesTrayExe(exe, exe, `\bitchord.exe`) {
		t.Error("exact match failed")
	}
	if matchesTrayExe(`C:\Users\Test\AppData\Local\Temp\go-build111\b001\exe\bitchord.exe`, exe, `\bitchord.exe`) {
		t.Error("different temp build path should not match")
	}
	if !matchesTrayExe(`{6D809377-6AF0-444B-8957-A3773F02200E}\TubeMusic\TubeMusic.exe`, `C:\Program Files\TubeMusic\TubeMusic.exe`, `\tubemusic.exe`) {
		t.Error("KnownFolder GUID path should match")
	}
}
