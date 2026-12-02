package llm

import (
	"net"
	"net/url"
	"sync/atomic"
)

// Spend is one model call's spend as the client saw it return (design
// §16.2): what a worker's child counts its tokens from, apart from the
// usage records, which a call with nothing spent never reaches and a
// failed transcript stops writing (J3).
type Spend struct {
	Usage Usage
	// WebSearch says the call was a grounded search, billed per request
	// apart from its tokens (J20).
	WebSearch bool
	// Local says the call went to a server inside this machine (a
	// loopback host), where an answer without usage costs nothing (Q16-6).
	Local bool
}

// Amount is the tokens a call is counted as: the server's total, or the
// sum of its buckets when that is larger — a server that leaves out its
// total still counts (J5).
func (u Usage) Amount() int64 {
	sum := int64(u.Prompt) + int64(u.Output) + int64(u.Thoughts) + int64(u.ToolPrompt)
	return max(int64(u.Total), sum)
}

// meterSink is the meter a client and every copy of it share, made
// before or after it was set, as the retry recorder is: a slot's calls
// are the same session's spend.
type meterSink = atomic.Pointer[func(Spend)]

func meterOf(p *meterSink, s Spend) {
	if p == nil {
		return
	}
	if fn := p.Load(); fn != nil {
		(*fn)(s)
	}
}

// loopbackHost says whether a base URL's host is this machine: a
// loopback address, or the name localhost.
func loopbackHost(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// SetMeter installs the meter on this backend and every copy of it.
// fn runs on whichever goroutine made the call.
func (v *Vertex) SetMeter(fn func(Spend)) {
	if v.meter != nil {
		v.meter.Store(&fn)
	}
}

// SetMeter installs the meter on this backend and every copy of it.
// fn runs on whichever goroutine made the call.
func (o *OpenAI) SetMeter(fn func(Spend)) {
	if o.meter != nil {
		o.meter.Store(&fn)
	}
}
