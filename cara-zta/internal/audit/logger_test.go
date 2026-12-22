package audit

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestMemoryAndJSONLLogger(t *testing.T) {
	mem := NewMemoryLogger()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mem.Log(Entry{EventType: "INITIAL_AUTH", SessionID: "s1", Decision: "ALLOW", ContextVersion: 7, PolicyVersion: 1})
		}()
	}
	wg.Wait()
	if got := len(mem.Entries()); got != 16 {
		t.Fatalf("got %d entries want 16", got)
	}

	var buf bytes.Buffer
	jl := NewJSONLLogger(&buf)
	jl.Log(Entry{EventType: "PEP_ENFORCE", SessionID: "s2", Decision: "DENY", ContextVersion: 3, PolicyVersion: 2})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d jsonl lines", len(lines))
	}
	var dec Entry
	if err := json.Unmarshal([]byte(lines[0]), &dec); err != nil {
		t.Fatal(err)
	}
	if dec.Decision != "DENY" || dec.ContextVersion != 3 || dec.PolicyVersion != 2 {
		t.Fatalf("unexpected decoded entry: %+v", dec)
	}
}
