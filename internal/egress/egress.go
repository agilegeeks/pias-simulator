// Package egress is the only sanctioned way for the simulator to open outbound network
// connections. There are none by design: every attempt is counted and refused, which is
// how the demo measures "external requests = 0" from inside the process.
package egress

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
)

var attempts atomic.Int64

var ErrBlocked = errors.New("conexiune externa interzisa (simulator strict local)")

// Dial refuses every connection and records the attempt.
func Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	attempts.Add(1)
	return nil, ErrBlocked
}

// Attempts returns the number of refused outbound attempts since process start.
func Attempts() int64 { return attempts.Load() }
