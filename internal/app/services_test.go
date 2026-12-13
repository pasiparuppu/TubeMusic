package app

import (
	"slices"
	"testing"

	"bitchord/internal/apple"
	"bitchord/internal/deezer"
	"bitchord/internal/spotify"
	"bitchord/internal/tidal"
)

// A built-in service is off until the listener turns it on, and off again
// when they turn it off, where any other source is on until turned off.
func TestServicesAreOffUntilTurnedOn(t *testing.T) {
	a := newTestApp()
	svc := newLibrary(newFakeSource(tidal.SourceID))
	a.allLibs = append(a.allLibs, svc)
	a.enabledChanged()
	if slices.Contains(a.libs, svc) {
		t.Fatal("a service is on before the listener turned it on")
	}
	if !slices.Contains(a.libs, a.allLibs[0]) {
		t.Fatal("a source other than a service is off")
	}

	a.setPluginEnabled(svc, true)
	if !slices.Contains(a.libs, svc) || !slices.Contains(a.settings.EnabledServices, tidal.SourceID) {
		t.Fatalf("turned on, the service is off: %v", a.settings.EnabledServices)
	}
	if slices.Contains(a.settings.DisabledPlugins, tidal.SourceID) {
		t.Error("turning a service on marked it disabled")
	}

	a.setPluginEnabled(svc, false)
	if slices.Contains(a.libs, svc) || len(a.settings.EnabledServices) != 0 {
		t.Fatalf("turned off, the service is on: %v", a.settings.EnabledServices)
	}
}

func TestStreamingServicesRegisteredOptIn(t *testing.T) {
	for _, id := range []string{spotify.SourceID, apple.SourceID, deezer.SourceID, tidal.SourceID} {
		if !optInService(id) {
			t.Errorf("%s should be registered as an opt-in service", id)
		}
	}
}
