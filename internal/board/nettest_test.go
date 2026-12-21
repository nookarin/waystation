package board

import (
	"strings"
	"testing"
	"time"

	"github.com/nookarin/waystation/internal/devices"
)

func TestProbeVerdict(t *testing.T) {
	for name, tc := range map[string]struct {
		res  ProbeResult
		want string
	}{
		"all answered":  {ProbeResult{Sent: 4, Replies: 4, RTTMillis: 20}, "ok"},
		"none answered": {ProbeResult{Sent: 4, Replies: 0}, "unreachable"},
		"some lost":     {ProbeResult{Sent: 4, Replies: 2, RTTMillis: 20}, "degraded"},
		"slow":          {ProbeResult{Sent: 4, Replies: 4, RTTMillis: 450}, "slow"},
	} {
		if got := tc.res.Verdict(); got != tc.want {
			t.Errorf("%s: verdict %q, want %q", name, got, tc.want)
		}
	}
}

func TestDescribeProbe(t *testing.T) {
	d := &devices.Device{}
	off := describeProbe(d, &ProbeResult{Path: "none", Sent: 4}, false)
	if off.Verdict != "unreachable" || !strings.Contains(off.Note, "offline") {
		t.Fatalf("offline device: %+v", off)
	}
	blocked := describeProbe(d, &ProbeResult{Path: "direct", Sent: 4}, true)
	if !strings.Contains(blocked.Note, "firewall") {
		t.Fatalf("online but silent device should point at a firewall: %q", blocked.Note)
	}
	relayed := describeProbe(d, &ProbeResult{Path: "relayed", Sent: 4, Replies: 4, RTTMillis: 30}, true)
	if relayed.Verdict != "ok" || !strings.Contains(relayed.Note, "relay") {
		t.Fatalf("relayed device: %+v", relayed)
	}
}

func TestSetRTTs(t *testing.T) {
	ms := time.Millisecond
	p := ProbeResult{Sent: 5}
	p.SetRTTs([]time.Duration{10 * ms, 14 * ms, 10 * ms, 20 * ms})
	if p.Replies != 4 || p.RTTMillis != 13.5 || p.RTTMinMillis != 10 || p.RTTMaxMillis != 20 {
		t.Fatalf("basic stats wrong: %+v", p)
	}
	// |14-10| + |10-14| + |20-10| = 18 over 3 steps.
	if p.JitterMillis != 6 {
		t.Fatalf("jitter = %v, want 6", p.JitterMillis)
	}
	if p.LossPercent != 20 {
		t.Fatalf("loss = %v, want 20", p.LossPercent)
	}

	one := ProbeResult{Sent: 1}
	one.SetRTTs([]time.Duration{7 * ms})
	if one.JitterMillis != 0 || one.LossPercent != 0 || one.RTTMillis != 7 {
		t.Fatalf("single reply: %+v", one)
	}

	none := ProbeResult{Sent: 3, RTTMillis: 99, JitterMillis: 9}
	none.SetRTTs(nil)
	if none.RTTMillis != 0 || none.JitterMillis != 0 || none.LossPercent != 100 || none.Replies != 0 {
		t.Fatalf("no replies must clear stale stats: %+v", none)
	}
}

func TestStreamingRating(t *testing.T) {
	for name, tc := range map[string]struct {
		res  ProbeResult
		want string
	}{
		"clean lan":    {ProbeResult{Sent: 10, Replies: 10, RTTMillis: 4, JitterMillis: 1}, "good"},
		"edge of good": {ProbeResult{Sent: 10, Replies: 10, RTTMillis: 30, JitterMillis: 8}, "good"},
		"some delay":   {ProbeResult{Sent: 10, Replies: 10, RTTMillis: 45, JitterMillis: 3}, "fair"},
		"some jitter":  {ProbeResult{Sent: 10, Replies: 10, RTTMillis: 10, JitterMillis: 12}, "fair"},
		"one lost":     {ProbeResult{Sent: 100, Replies: 99, LossPercent: 1, RTTMillis: 10}, "fair"},
		"laggy":        {ProbeResult{Sent: 10, Replies: 10, RTTMillis: 90}, "poor"},
		"very jittery": {ProbeResult{Sent: 10, Replies: 10, RTTMillis: 20, JitterMillis: 40}, "poor"},
		"lossy":        {ProbeResult{Sent: 10, Replies: 8, LossPercent: 20, RTTMillis: 10}, "poor"},
		"nothing back": {ProbeResult{Sent: 10, LossPercent: 100}, "unreachable"},
	} {
		if got := tc.res.Streaming(); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	relayed := describeProbe(&devices.Device{}, &ProbeResult{Path: "relayed", Sent: 10, Replies: 10, RTTMillis: 120}, true)
	if relayed.Streaming != "poor" || !strings.Contains(relayed.StreamingNote, "relay") {
		t.Fatalf("relayed and slow: %+v", relayed)
	}
}
