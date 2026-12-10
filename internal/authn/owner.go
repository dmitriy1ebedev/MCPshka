package authn

import "context"

// Owner identifies a tool caller, with one stable identity for local stdio.
func Owner(ctx context.Context) string {
	if identity, ok := IdentityFromContext(ctx); ok {
		return identity.ID
	}
	return "local-stdio"
}

// AdminOwner binds a Face ID window to the registry identity that granted access.
func AdminOwner(ctx context.Context) string {
	if identity, ok := IdentityFromContext(ctx); ok && identity.Source == "oauth" && identity.OAuthClientID != "" {
		return identity.ID
	}
	return ClientOwner(ctx)
}
