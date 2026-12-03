package authn

import "context"

// Principal identifies the authenticated MCP credential across connections.
// OAuth clients can act for the same registry identity, so their verified
// client ID is part of the principal. Local stdio has no such credential.
func Principal(ctx context.Context) string {
	identity, ok := IdentityFromContext(ctx)
	if !ok {
		return ""
	}
	switch identity.Source {
	case "oauth":
		if identity.OAuthClientID != "" {
			return "oauth-client:" + HashToken(identity.ID+"\x00"+identity.OAuthClientID)
		}
	case "registry":
		return identity.ID
	case "legacy":
		if identity.bearerSHA256 != "" {
			return "legacy-bearer:" + identity.bearerSHA256
		}
	}
	return ""
}

// ClientOwner keeps the legacy caller name on routes without a verified MCP
// principal. Use it for receipts and admin sessions bound to the client.
func ClientOwner(ctx context.Context) string {
	if principal := Principal(ctx); principal != "" {
		return principal
	}
	return Owner(ctx)
}
