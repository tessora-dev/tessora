//go:build !unix

package issuer

import (
	"errors"
	"net"
)

func dialAgent(string, func(string, string) (net.Conn, error)) (net.Conn, error) {
	return nil, errors.New("issuer signing requires Unix")
}
