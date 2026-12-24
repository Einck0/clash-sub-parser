package platform

import "testing"

func TestDevelopmentMetadataDefaults(t *testing.T) {
	if Version != "dev" || Commit != "unknown" || BuildDate != "unknown" {
		t.Fatalf("unexpected development metadata: %q %q %q", Version, Commit, BuildDate)
	}
}
