package station_test

import (
	"testing"

	"github.com/nookarin/waystation/internal/station"
)

// The Settings page shows the running release so an update can be confirmed.
// Only signed-in users get it; the sign-in page learns nothing about the build.
func TestStateReportsVersionToSignedInUsersOnly(t *testing.T) {
	e := startWith(t, func(c *station.Config) { c.Version = "9.8.7" })
	admin := e.setupAdmin()

	if got, _ := admin.mustOK("GET", "/api/state", nil)["version"].(string); got != "9.8.7" {
		t.Fatalf("signed-in state version = %q, want 9.8.7", got)
	}
	anon := e.newClient()
	if v, ok := anon.mustOK("GET", "/api/state", nil)["version"]; ok {
		t.Fatalf("signed-out state leaks the version: %v", v)
	}
}
