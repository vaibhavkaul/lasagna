package cost

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

const transcript = `{"type":"user","message":{"role":"user","content":"hi"}}
{"type":"assistant","timestamp":"2026-03-02T10:00:00Z","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}
{"type":"assistant","timestamp":"2026-03-02T10:00:01Z","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":1000,"output_tokens":2000,"cache_read_input_tokens":1000000,"cache_creation_input_tokens":100000,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":100000}}}}
{"type":"assistant","timestamp":"2026-03-03T10:00:00Z","message":{"id":"m2","model":"claude-haiku-5-5","usage":{"input_tokens":1000000,"output_tokens":0,"speed":"fast"}}}
{"type":"assistant","timestamp":"2026-03-03T10:00:00Z","message":{"id":"m3","model":"some-other-model","usage":{"input_tokens":7}}}
`

func TestReaderPricesEachMessageOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	var r Reader
	sum := Sum(r.Calls([]string{path}))
	// m1 at its last usage: 1000*4 + 2000*20 + 1e6*0.2 + 1e5*8 = 1,044,000 per million.
	// m2 fast haiku: 1e6*0.1*2 = 200,000 per million. m3 has no price.
	if want := 1.044 + 0.2; math.Abs(sum.USD-want) > 1e-9 {
		t.Fatalf("usd = %v, want %v", sum.USD, want)
	}
	if sum.Calls != 3 || len(sum.Models) != 3 || sum.Models[0].Model != "claude-opus-5-5" || sum.Models[2].Priced {
		t.Fatalf("summary = %+v", sum)
	}
	if len(sum.Days) != 2 {
		t.Fatalf("days = %+v", sum.Days)
	}

	// Lines added later are read on the next call; the earlier ones aren't counted twice.
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"assistant","timestamp":"2026-03-04T10:00:00Z","message":{"id":"m4","model":"claude-sonnet-5-5-20260101","usage":{"output_tokens":100000}}}` + "\n")
	f.Close()
	if got := Sum(r.Calls([]string{path})).USD; math.Abs(got-(1.244+1)) > 1e-9 {
		t.Fatalf("after append usd = %v", got)
	}
}
