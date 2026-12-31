package network

import (
	"testing"
	"time"
)

func TestAverageRateSingleRead(t *testing.T) {
	// A complete HTTP/2 attachment can already be waiting on the first read.
	v := Measurement{MS: 1207, Bytes: 28454, ElapsedNS: 1207881300, Phases: Phases{FirstByteNS: 1207881300}}
	if v.AverageRate() != "23.0 KiB/s" || v.BodyRate() != "样本不足" {
		t.Fatalf("whole file rate must not rely on body reads: %s / %s", v.AverageRate(), v.BodyRate())
	}
	v.Bytes, v.MS, v.ElapsedNS = 1024, 1, 1500000
	if v.AverageRate() != "666.7 KiB/s" {
		t.Fatal("rounded elapsed time distorted a short transfer")
	}
	v.ElapsedNS, v.MS = 0, 500
	if v.AverageRate() != "2.0 KiB/s" {
		t.Fatal("older record with only milliseconds lost its average")
	}
	v.Err = "HTTP 503"
	if v.AverageRate() != "—" || (Measurement{Bytes: 1024}).AverageRate() != "—" {
		t.Fatal("failed or untimed transfer returned a speed")
	}
}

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
