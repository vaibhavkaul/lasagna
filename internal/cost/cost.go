// Package cost reads Claude transcripts and prices the tokens they used at
// Anthropic's API list prices. The price is what the same work would cost on
// the API; a plan subscription bills differently, so it is a guide to how much
// work a task took, not a bill.
package cost

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Rates are dollars per million tokens. Cache writes cost 1.25 times input for
// the 5 minute cache and twice input for the hour cache.
type Rates struct {
	Input, Output, CacheRead float64
}

// prices by model id prefix; the longest prefix that matches wins.
var prices = map[string]Rates{
	"claude-fable-5-2":  {8, 40, 0.20},
	"claude-mythos-5-2": {8, 40, 0.20},
	"claude-fable-5-1":  {10, 50, 1},
	"claude-mythos-5-1": {10, 50, 1},
	"claude-fable-5":    {10, 50, 1},
	"claude-mythos-5":   {10, 50, 1},
	"claude-opus-5-5":   {4, 20, 0.20},
	"claude-opus-5":     {5, 25, 0.50},
	"claude-opus-4-8":   {5, 25, 0.50},
	"claude-opus-4-7":   {5, 25, 0.50},
	"claude-opus-4-6":   {5, 25, 0.50},
	"claude-opus-4-5":   {5, 25, 0.50},
	"claude-opus-4":     {15, 75, 1.50},
	"claude-sonnet-5-5": {2, 10, 0.10},
	"claude-sonnet-5":   {2, 10, 0.20},
	"claude-sonnet-4":   {3, 15, 0.30},
	"claude-haiku-5-5":  {0.10, 0.50, 0.01},
	"claude-haiku-4-5":  {1, 5, 0.10},
	"claude-3-5-haiku":  {0.80, 4, 0.08},
}

// RatesFor gives a model's prices, and false for a model it doesn't know.
func RatesFor(model string) (Rates, bool) {
	model = strings.TrimPrefix(model, "anthropic.")
	if i := strings.IndexByte(model, '['); i >= 0 {
		model = model[:i]
	}
	best, found := "", Rates{}
	for prefix, r := range prices {
		if strings.HasPrefix(model, prefix) && len(prefix) > len(best) {
			best, found = prefix, r
		}
	}
	return found, best != ""
}

// Usage is the tokens of one or more model calls.
type Usage struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cache_read"`
	CacheWrite5m int64 `json:"cache_write_5m"`
	CacheWrite1h int64 `json:"cache_write_1h"`
}

// Add sums two usages.
func (u Usage) Add(o Usage) Usage {
	return Usage{u.Input + o.Input, u.Output + o.Output, u.CacheRead + o.CacheRead,
		u.CacheWrite5m + o.CacheWrite5m, u.CacheWrite1h + o.CacheWrite1h}
}

// Tokens is every token the usage counts.
func (u Usage) Tokens() int64 {
	return u.Input + u.Output + u.CacheRead + u.CacheWrite5m + u.CacheWrite1h
}

// USD prices the usage at r.
func (u Usage) USD(r Rates) float64 {
	return (float64(u.Input)*r.Input + float64(u.Output)*r.Output + float64(u.CacheRead)*r.CacheRead +
		float64(u.CacheWrite5m)*r.Input*1.25 + float64(u.CacheWrite1h)*r.Input*2) / 1e6
}

// Call is one model call found in a transcript.
type Call struct {
	Day   string // local date, 2006-01-02
	Model string
	Fast  bool
	Usage Usage
}

// USD prices the call, and false when its model has no known price.
func (c Call) USD() (float64, bool) {
	r, ok := RatesFor(c.Model)
	if !ok {
		return 0, false
	}
	usd := c.Usage.USD(r)
	if c.Fast {
		usd *= 2
	}
	return usd, true
}

type line struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			Input         int64  `json:"input_tokens"`
			Output        int64  `json:"output_tokens"`
			CacheRead     int64  `json:"cache_read_input_tokens"`
			CacheCreation int64  `json:"cache_creation_input_tokens"`
			Speed         string `json:"speed"`
			Split         *struct {
				FiveMin int64 `json:"ephemeral_5m_input_tokens"`
				OneHour int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
		} `json:"usage"`
	} `json:"message"`
}

// parse reads one transcript line, and false when it isn't a model call.
func parse(b []byte) (id string, c Call, ok bool) {
	if !bytes.Contains(b, []byte(`"usage"`)) {
		return "", Call{}, false
	}
	var l line
	if json.Unmarshal(b, &l) != nil || l.Type != "assistant" || l.Message.Usage == nil || l.Message.ID == "" {
		return "", Call{}, false
	}
	u := l.Message.Usage
	c = Call{Model: l.Message.Model, Fast: u.Speed == "fast"}
	c.Usage = Usage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite5m: u.CacheCreation}
	if u.Split != nil && u.Split.FiveMin+u.Split.OneHour == u.CacheCreation {
		c.Usage.CacheWrite5m, c.Usage.CacheWrite1h = u.Split.FiveMin, u.Split.OneHour
	}
	if t, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
		c.Day = t.Local().Format("2006-01-02")
	}
	return l.Message.ID, c, true
}

// file is what has been read of one transcript so far.
type file struct {
	offset int64
	calls  map[string]Call // message id -> its last usage line
}

// Reader keeps what it has read of each transcript, so reading one again only
// reads what was added since. The zero Reader is ready to use.
type Reader struct {
	mu    sync.Mutex
	files map[string]*file
}

// Calls gives the model calls in the transcripts at paths. A message's usage
// repeats on each of its content blocks, so each message counts once, at the
// last usage written for it.
func (r *Reader) Calls(paths []string) []Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Call
	for _, p := range paths {
		f := r.read(p)
		if f == nil {
			continue
		}
		for _, c := range f.calls {
			out = append(out, c)
		}
	}
	return out
}

func (r *Reader) read(path string) *file {
	h, err := os.Open(path)
	if err != nil {
		delete(r.files, path)
		return nil
	}
	defer h.Close()
	info, err := h.Stat()
	if err != nil {
		return nil
	}
	if r.files == nil {
		r.files = map[string]*file{}
	}
	f := r.files[path]
	if f == nil || info.Size() < f.offset {
		f = &file{calls: map[string]Call{}}
		r.files[path] = f
	}
	if info.Size() == f.offset {
		return f
	}
	if _, err := h.Seek(f.offset, io.SeekStart); err != nil {
		return f
	}
	br := bufio.NewReaderSize(h, 1<<20)
	for {
		b, err := br.ReadBytes('\n')
		if err != nil {
			break // a line not yet ended is read next time
		}
		f.offset += int64(len(b))
		if id, c, ok := parse(b); ok {
			f.calls[id] = c
		}
	}
	return f
}

// ModelCost is what one model cost.
type ModelCost struct {
	Model  string  `json:"model"`
	USD    float64 `json:"usd"`
	Calls  int     `json:"calls"`
	Usage  Usage   `json:"usage"`
	Priced bool    `json:"priced"`
}

// DayCost is what one day cost.
type DayCost struct {
	Day string  `json:"day"`
	USD float64 `json:"usd"`
}

// Summary totals calls.
type Summary struct {
	USD    float64     `json:"usd"`
	Tokens int64       `json:"tokens"`
	Calls  int         `json:"calls"`
	Models []ModelCost `json:"models,omitempty"`
	Days   []DayCost   `json:"days,omitempty"`
}

// Sum totals calls by model and by day, the dearest model first and the
// days in order.
func Sum(calls []Call) Summary {
	var s Summary
	models, days := map[string]*ModelCost{}, map[string]float64{}
	for _, c := range calls {
		if c.Usage.Tokens() == 0 {
			continue
		}
		usd, priced := c.USD()
		m := models[c.Model]
		if m == nil {
			m = &ModelCost{Model: c.Model, Priced: priced}
			models[c.Model] = m
		}
		m.USD += usd
		m.Calls++
		m.Usage = m.Usage.Add(c.Usage)
		s.USD += usd
		s.Tokens += c.Usage.Tokens()
		s.Calls++
		if c.Day != "" {
			days[c.Day] += usd
		}
	}
	for _, m := range models {
		s.Models = append(s.Models, *m)
	}
	sort.Slice(s.Models, func(i, j int) bool {
		if s.Models[i].USD != s.Models[j].USD {
			return s.Models[i].USD > s.Models[j].USD
		}
		return s.Models[i].Model < s.Models[j].Model
	})
	for d, usd := range days {
		s.Days = append(s.Days, DayCost{d, usd})
	}
	sort.Slice(s.Days, func(i, j int) bool { return s.Days[i].Day < s.Days[j].Day })
	return s
}
