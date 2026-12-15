package mcp

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/ReignBock/myfi/internal/auth"
)

// metadataPath is where the protected resource metadata for /mcp lives
// (RFC 9728, section 3.1). The same document is also served at the root
// path, for clients that look there.
const (
	metadataPath     = "/.well-known/oauth-protected-resource/mcp"
	metadataRootPath = "/.well-known/oauth-protected-resource"
)

// permissionKeys are the scopes the tools use, the API's four keys (design
// section 5). The 401 challenge and the metadata list them in this order.
var permissionKeys = []string{"read:splits", "write:splits", "read:accounts", "write:accounts"}

// resourceMetadata is the RFC 9728 document (M4).
type resourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
	ResourceName           string   `json:"resource_name"`
}

// metadataHandler serves the document. The issuer is used exactly as
// configured, as sign-in uses it.
func metadataHandler(d Deps) http.Handler {
	body, err := json.Marshal(resourceMetadata{
		Resource:               auth.MCPResource(d.PublicURL),
		AuthorizationServers:   []string{d.Issuer},
		ScopesSupported:        permissionKeys,
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "myFi",
	})
	if err != nil {
		panic("mcp: encode resource metadata: " + err.Error())
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
}

// challenge is the WWW-Authenticate value of a 401 (M3): where the metadata
// is, and the scopes to ask for.
func challenge(d Deps) string {
	base := strings.TrimSuffix(d.PublicURL.String(), "/")
	return `Bearer resource_metadata="` + base + metadataPath + `", scope="` + strings.Join(permissionKeys, " ") + `"`
}
