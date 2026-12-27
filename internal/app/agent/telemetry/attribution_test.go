package telemetry

import (
	"testing"
	"time"
)

// TestCallIDAttributionAndMCPLiveStart verifies that approval/policy/MCP spans
// carry the owning tool call id and that an MCP live start span is closed by
// AddMCP using the same start timestamp.
func TestCallIDAttributionAndMCPLiveStart(t *testing.T) {
	rec, clock, path := newClockedRecorder(t)
	var phases []string
	var startEv, endEv *Event
	rec.SetSink(func(phase string, ev Event) {
		phases = append(phases, phase+":"+ev.Kind)
		copied := ev
		if ev.Kind == KindMCP && phase == "start" {
			startEv = &copied
		}
		if ev.Kind == KindMCP && phase == "end" {
			endEv = &copied
		}
	})
	turn := rec.NewTurn("sess-attr", "model-x", 1, "8f4c2a1b9d3e4f60a1b2c3d4e5f60718")

	clock.add(time.Millisecond)
	startAt := clock.now()
	turn.StartMCP("mcp__srv__tool", "call-9")
	clock.add(20 * time.Millisecond)
	turn.AddMCP("mcp__srv__tool", 20*time.Millisecond, true, "call-9")
	turn.AddApproval("Bash", 5*time.Millisecond, "allowed", "call-9")
	turn.AddPolicy("authorize_tool", 2*time.Millisecond, "allowed", "call-9")
	turn.End("ok", 0)

	events, err := ReadEvents(path)
	if err != nil {
		t.Fatal(err)
	}
	byKind := map[string]Event{}
	for _, ev := range events {
		switch ev.Kind {
		case KindMCP, KindApproval, KindPolicy:
			byKind[ev.Kind] = ev
		}
	}
	for _, kind := range []string{KindMCP, KindApproval, KindPolicy} {
		if ev := byKind[kind]; ev.CallID != "call-9" {
			t.Errorf("%s call_id = %q, want call-9", kind, ev.CallID)
		}
	}
	if ev := byKind[KindMCP]; ev.Name != "mcp__srv__tool" {
		t.Errorf("mcp name = %q, want full tool name", ev.Name)
	}
	if ev := byKind[KindMCP]; ev.TSUS != startAt.UnixMicro() {
		t.Errorf("mcp end start = %d, want live start %d", ev.TSUS, startAt.UnixMicro())
	}
	if ev := byKind[KindMCP]; ev.DurUS != (20 * time.Millisecond).Microseconds() {
		t.Errorf("mcp dur = %d, want 20ms", ev.DurUS)
	}
	if startEv == nil || endEv == nil {
		t.Fatalf("missing live mcp start/end; phases=%v", phases)
	}
	if startEv.CallID != "call-9" || startEv.Status != "running" {
		t.Errorf("mcp start = %+v", *startEv)
	}
	if endEv.CallID != "call-9" {
		t.Errorf("mcp end = %+v", *endEv)
	}
}

func TestCancelledTurnClosesOpenMCPSpan(t *testing.T) {
	rec, clock, path := newClockedRecorder(t)
	turn := rec.NewTurn("sess-mcp-cancel", "model-x", 1, "8f4c2a1b9d3e4f60a1b2c3d4e5f60718")
	clock.add(time.Millisecond)
	turn.StartMCP("mcp__srv__slow", "call-slow")
	clock.add(50 * time.Millisecond)
	turn.End("cancelled", 0)

	events, err := ReadEvents(path)
	if err != nil {
		t.Fatal(err)
	}
	var mcp *Event
	for i := range events {
		if events[i].Kind == KindMCP {
			mcp = &events[i]
		}
	}
	if mcp == nil || mcp.Status != "cancelled" || mcp.CallID != "call-slow" {
		t.Fatalf("cancelled mcp span = %+v", mcp)
	}
}
