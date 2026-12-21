package station

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/nookarin/waystation/internal/board"
	"github.com/nookarin/waystation/internal/devices"
	"github.com/nookarin/waystation/internal/identity"
)

const (
	probePort     = 9  // the discard port; nothing listens, so a live device refuses at once
	probeAttempts = 10 // enough samples to measure jitter
	probeGap      = 50 * time.Millisecond
	probeTimeout  = time.Second // 10 x (1s + 50ms) stays inside the handler's 15s limit
)

// probeDevice tests the mesh path to one device for the dashboard. It sends a
// series of TCP connection attempts to a closed port on the device's mesh address:
// a refusal or an accepted connection proves the packet crossed the mesh and
// came back, and the time it took is the round trip. The spread of those times gives jitter. It returns nil when the
// mesh is off.
func (s *Station) probeDevice(ctx context.Context, d *devices.Device) *board.ProbeResult {
	m := s.mesh
	if m == nil {
		return nil
	}
	res := &board.ProbeResult{Path: "none"}
	if key, err := identity.DecodeKey32(d.WGPublic); err == nil {
		if st, ok := m.Paths()[key]; ok {
			res.Endpoint = st.Endpoint
			if !st.LastHandshake.IsZero() {
				t := st.LastHandshake
				res.LastHandshake = &t
				res.Path = "direct"
				if st.Relayed() {
					res.Path = "relayed"
				}
			}
		}
	}
	ip, err := netip.ParseAddr(d.MeshIP)
	if err != nil {
		return res
	}
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(probePort))
	var rtts []time.Duration
	for i := 0; i < probeAttempts && ctx.Err() == nil; i++ {
		if i > 0 {
			select {
			case <-time.After(probeGap):
			case <-ctx.Done():
			}
			if ctx.Err() != nil {
				break
			}
		}
		res.Sent++
		actx, cancel := context.WithTimeout(ctx, probeTimeout)
		start := time.Now()
		c, err := m.DialContext(actx, "tcp", addr)
		rtt := time.Since(start)
		cancel()
		if err == nil {
			c.Close()
		}
		if err == nil || strings.Contains(err.Error(), "refused") {
			rtts = append(rtts, rtt)
		}
	}
	res.SetRTTs(rtts)
	if res.Replies > 0 {
		if res.Path == "none" {
			res.Path = "direct" // it answered, so a path exists even before the first handshake is reported
		}
	}
	return res
}
