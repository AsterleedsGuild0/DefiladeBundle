package network

import (
	"testing"
	"time"
)

func TestBodyWindowExcludesFirstBlockAndEmptyReads(t *testing.T) {
	var w BodyWindow
	var start time.Time
	p := Phases{Protocol: "HTTP/2.0"}
	w.Add(0, start.Add(-time.Second))
	w.Add(8192, start)
	w.Add(0, start.Add(time.Millisecond))
	w.Apply(&p)
	if p.BodyNS != 0 || p.BodyBytes != 0 {
		t.Fatalf("single read produced a rate sample: %+v", p)
	}
	w.Add(1000, start.Add(3*time.Millisecond))
	w.Add(500, start.Add(7*time.Millisecond))
	w.Add(0, start.Add(time.Second))
	w.Apply(&p)
	if p.BodyNS != int64(7*time.Millisecond) || p.BodyBytes != 1500 || p.Protocol != "HTTP/2.0" {
		t.Fatalf("wrong body interval or lost metadata: %+v", p)
	}
}
