// Package brokerintegration handles the broker's integration and CI preparation actions.
package brokerintegration

import "io"

type Output interface {
	io.Writer
	Bytes() []byte
	Truncated() bool
}

type Broker struct {
	Helper          string
	SocketPath      string
	ValidHex        func(string, int) bool
	SafeOwner       func(string) bool
	ValidRepository func(string) bool
	ValidateHelper  func(string) error
	AuthorizeAdmin  func([]string) error
	NewOutput       func(int) Output
}
