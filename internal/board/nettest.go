package board

import (
	"context"
	"math"
	"net/http"
	"time"

	"github.com/nookarin/waystation/internal/devices"
)

// ProbeResult is what the Station learned by testing one device's mesh path.
type ProbeResult struct {
	// Path is "direct", "relayed" (through the Signal Box) or "none".
	Path string `json:"path"`
	// Endpoint is the address WireGuard currently sends to ("" if none).
	Endpoint string `json:"endpoint,omitempty"`
	// LastHandshake is the last WireGuard handshake; nil if there has been none.
	LastHandshake *time.Time `json:"last_handshake,omitempty"`
	// Replies and Sent count the probe packets answered out of those sent.
	Sent    int `json:"sent"`
	Replies int `json:"replies"`
	// RTTMillis is the average round trip over the replies (0 when none).
	RTTMillis float64 `json:"rtt_ms"`
	// RTTMinMillis and RTTMaxMillis are the fastest and slowest replies (0 when none).
	RTTMinMillis float64 `json:"rtt_min_ms"`
	RTTMaxMillis float64 `json:"rtt_max_ms"`
	// JitterMillis is the mean change in round trip between consecutive replies (0 with fewer than two).
	JitterMillis float64 `json:"jitter_ms"`
	// LossPercent is the share of probes that got no answer, 0-100.
	LossPercent float64 `json:"loss_pct"`
}

// SetRTTs fills in the round-trip statistics from the replies, in the order they arrived.
// Sent must already be set; it is the number of probes, answered or not.
func (p *ProbeResult) SetRTTs(rtts []time.Duration) {
	p.Replies = len(rtts)
	p.RTTMillis, p.RTTMinMillis, p.RTTMaxMillis, p.JitterMillis, p.LossPercent = 0, 0, 0, 0, 0
	if p.Sent > 0 {
		p.LossPercent = math.Round(float64(p.Sent-len(rtts))/float64(p.Sent)*1000) / 10
	}
	if len(rtts) == 0 {
		return
	}
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	var sum time.Duration
	lo, hi := rtts[0], rtts[0]
	var swing float64
	for i, r := range rtts {
		sum += r
		lo, hi = min(lo, r), max(hi, r)
		if i > 0 {
			swing += math.Abs(ms(r) - ms(rtts[i-1]))
		}
	}
	p.RTTMillis = ms(sum) / float64(len(rtts))
	p.RTTMinMillis, p.RTTMaxMillis = ms(lo), ms(hi)
	if len(rtts) > 1 {
		p.JitterMillis = swing / float64(len(rtts)-1)
	}
}

// Streaming rates the path for game or desktop streaming (Moonlight, Steam Link): "good", "fair",
// "poor" or "unreachable". It judges latency, jitter and loss only; it does not measure bandwidth.
func (p *ProbeResult) Streaming() string {
	switch {
	case p.Sent > 0 && p.Replies == 0:
		return "unreachable"
	case p.LossPercent > 2 || p.RTTMillis > 60 || p.JitterMillis > 20:
		return "poor"
	case p.LossPercent > 0 || p.RTTMillis > 30 || p.JitterMillis > 8:
		return "fair"
	default:
		return "good"
	}
}

// Verdict summarises a probe for the UI: "ok", "slow", "degraded" or "unreachable".
func (p *ProbeResult) Verdict() string {
	switch {
	case p.Sent > 0 && p.Replies == 0:
		return "unreachable"
	case p.Replies < p.Sent:
		return "degraded"
	case p.RTTMillis > 300:
		return "slow"
	default:
		return "ok"
	}
}

type nettestView struct {
	*ProbeResult
	Verdict string `json:"verdict"`
	// Streaming is how suitable the path is for streaming: "good", "fair", "poor" or "unreachable".
	Streaming string `json:"streaming"`
	// StreamingNote explains the streaming rating in plain words.
	StreamingNote string `json:"streaming_note"`
	// ControlOnline is whether the device holds its control connection.
	ControlOnline bool `json:"control_online"`
	// Note explains the result in plain words.
	Note string `json:"note"`
}

// handleDeviceTest probes a device's mesh path (the dashboard's "Test network").
func (b *Board) handleDeviceTest(w http.ResponseWriter, r *http.Request, a *authCtx) {
	d := b.ownDevice(w, r, a)
	if d == nil {
		return
	}
	if b.cfg.Probe == nil {
		writeErr(w, http.StatusServiceUnavailable, "network testing is unavailable: the mesh is off on this Station")
		return
	}
	if !b.testLimiter.Allow(a.User.ID) {
		writeErr(w, http.StatusTooManyRequests, "too many network tests; wait a moment")
		return
	}
	online := b.cfg.Control.Online()[d.ID]
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res := b.cfg.Probe(ctx, d)
	if res == nil {
		writeErr(w, http.StatusServiceUnavailable, "network testing is unavailable: the mesh is off on this Station")
		return
	}
	writeJSON(w, http.StatusOK, describeProbe(d, res, online))
}

func describeProbe(d *devices.Device, res *ProbeResult, online bool) nettestView {
	v := nettestView{ProbeResult: res, Verdict: res.Verdict(), Streaming: res.Streaming(), ControlOnline: online}
	v.StreamingNote = streamingNote(res)
	switch {
	case !online && res.Replies == 0:
		v.Note = "The device is offline: it has no control connection and did not answer. Check that it is on and running Waystation."
	case v.Verdict == "unreachable":
		v.Note = "The device is connected to the Station but did not answer over the mesh. A firewall on the device or on its network may be blocking mesh traffic."
	case v.Verdict == "degraded":
		v.Note = "Some test packets were lost. The connection works but is unreliable."
	case v.Verdict == "slow":
		v.Note = "The connection works but is slow."
	case res.Path == "relayed":
		v.Note = "The connection works, through the Signal Box relay. Direct connections are faster; this happens behind strict NATs."
	default:
		v.Note = "The connection works."
	}
	return v
}

func streamingNote(res *ProbeResult) string {
	switch res.Streaming() {
	case "good":
		return "Good for streaming: low delay, steady, no loss. Bandwidth is not measured here."
	case "fair":
		return "Fair for streaming: playable, but you may notice some delay or occasional stutter."
	case "poor":
		if res.Path == "relayed" {
			return "Poor for streaming. This path goes through the Signal Box relay, which adds delay; a direct connection would help."
		}
		return "Poor for streaming: too much delay, jitter or packet loss. Wired connections and 5 GHz Wi-Fi help."
	default:
		return ""
	}
}
