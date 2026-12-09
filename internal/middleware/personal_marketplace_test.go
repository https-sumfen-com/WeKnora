package middleware

import "testing"

func TestPersonalMarketplaceNeverBuffersCredentialBodies(t *testing.T) {
	for _, path := range []string{
		"/api/v1/marketplace/personal/mcp/example",
		"/api/v1/marketplace/personal/skill/example",
		"/api/v1/marketplace/personal",
	} {
		if !skipsBodyLogging(path) {
			t.Fatalf("personal resource request body must not be logged: %s", path)
		}
	}
}
