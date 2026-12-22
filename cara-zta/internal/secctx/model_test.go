package secctx

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func ob(v string, ver uint64) Observation {
	return Observation{Value: v, Status: Observed, Timestamp: t0, Version: ver, Source: "s"}
}

func TestMissingIsUnknown(t *testing.T) {
	if got := NewSnapshot().Get("x").Status; got != Unknown {
		t.Fatalf("got %v", got)
	}
	var z Status
	if z != Unknown {
		t.Fatal("zero Status must be Unknown")
	}
}

func TestApplyMonotonicVersion(t *testing.T) {
	s := NewSnapshot()
	if !s.Apply("a", ob("ok", 2)) {
		t.Fatal("first apply")
	}
	v := s.Version
	if s.Apply("a", ob("bad", 2)) || s.Apply("a", ob("bad", 1)) {
		t.Fatal("duplicate/old must be refused")
	}
	if s.Version != v || s.Get("a").Value != "ok" {
		t.Fatal("state changed by refused apply")
	}
	if !s.Apply("a", ob("bad", 3)) || s.Get("a").Value != "bad" || s.Version != v+1 {
		t.Fatal("newer apply")
	}
}

func TestExpireBoundary(t *testing.T) {
	s := NewSnapshot()
	o := ob("ok", 1)
	o.Freshness = time.Minute
	s.Apply("a", o)
	if len(s.Expire(t0.Add(time.Minute))) != 0 { // t - tau == Delta is still fresh
		t.Fatal("boundary must be fresh")
	}
	ch := s.Expire(t0.Add(time.Minute + time.Nanosecond))
	if len(ch) != 1 || s.Get("a").Status != Stale {
		t.Fatalf("got %v", ch)
	}
	if len(s.Expire(t0.Add(time.Hour))) != 0 {
		t.Fatal("already stale must not be reported twice")
	}
}

func TestNoFreshnessNeverExpires(t *testing.T) {
	s := NewSnapshot()
	s.Apply("a", ob("ok", 1))
	if len(s.Expire(t0.Add(1000*time.Hour))) != 0 {
		t.Fatal("Freshness 0 means no expiry")
	}
}

func TestValidate(t *testing.T) {
	cases := map[string]Observation{
		"zero version": {Value: "ok", Status: Observed, Timestamp: t0, Source: "s"},
		"no source":    {Value: "ok", Status: Observed, Timestamp: t0, Version: 1},
		"no value":     {Status: Observed, Timestamp: t0, Version: 1, Source: "s"},
		"no timestamp": {Value: "ok", Status: Observed, Version: 1, Source: "s"},
	}
	for n, o := range cases {
		if ValidateObservation(o) == nil {
			t.Errorf("%s should be invalid", n)
		}
	}
	if ValidateObservation(ob("ok", 1)) != nil {
		t.Error("valid observation rejected")
	}
	if ValidateObservation(Observation{Status: Invalid, Version: 1}) != nil {
		t.Error("INVALID report from a source must be accepted")
	}
}

func TestCloneIsIndependent(t *testing.T) {
	s := NewSnapshot()
	s.Apply("a", ob("ok", 1))
	c := s.Clone()
	c.Apply("a", ob("bad", 2))
	if s.Get("a").Value != "ok" {
		t.Fatal("clone shares state")
	}
}
