package toolcontract

import "strings"

// TransportTimeout reports that a stored handler error is a transport
// timeout: the request may have reached the service and taken effect, so
// the outcome is UNKNOWN until observed, not a refusal (MCP-301: an HA
// backup.create timed out awaiting headers, was called "no effect", and
// the archive had in fact been created).
func TransportTimeout(msg string) bool {
	timeouts := []string{
		"client.timeout exceeded",
		"timeout awaiting response headers",
		"awaiting headers",
		"context deadline exceeded",
		"i/o timeout",
		"tls handshake timeout",
		"connection reset by peer",
		"unexpected eof",
	}
	msgLower := strings.ToLower(msg)
	for _, t := range timeouts {
		if strings.Contains(msgLower, t) {
			return true
		}
	}
	return false
}
