package backend

import (
	"net"
	"net/url"
	"strings"
)

// Dest is where a use sends what it is given (nagent design §14.5): the
// profile's kind and, for Vertex, the project and location — and for
// main the bucket attachments are uploaded to — or, for an
// OpenAI-compatible server, the base URL's scheme, host and port. A
// runbook's fingerprint holds it, so a change of where data goes sends
// approved work back to review; nothing else about a use is in it.
type Dest struct {
	Kind     Kind
	Project  string
	Location string
	// Bucket is main's only; "" when none is set.
	Bucket string
	// Origin is scheme://host:port, lowercased, the port written out;
	// userinfo, path and query are left out and never shown.
	Origin string
}

// DestOf is the destination of u. withBucket is true for main, whose
// profile's bucket takes attachments (cmd/startup.go mediaUpload).
func DestOf(u Use, withBucket bool) Dest {
	p := u.Profile
	d := Dest{Kind: p.Kind}
	switch p.Kind {
	case Vertex:
		d.Project, d.Location = p.Project, p.Location
		if withBucket {
			d.Bucket = p.Bucket
		}
	case OpenAI:
		d.Origin = Origin(p.BaseURL)
	}
	return d
}

// Origin normalizes a base URL to scheme://host:port. A URL that does not
// parse keeps its text without userinfo: any difference is a change, the
// safe side.
func Origin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		if i := strings.LastIndex(raw, "@"); i >= 0 {
			raw = raw[i+1:]
		}
		return strings.ToLower(strings.TrimSpace(raw))
	}
	scheme := strings.ToLower(u.Scheme)
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		switch scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	if port == "" {
		if strings.Contains(host, ":") {
			return scheme + "://[" + host + "]"
		}
		return scheme + "://" + host
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// Key is d as one line for the fingerprint: every field, named.
func (d Dest) Key() string {
	switch d.Kind {
	case Vertex:
		return "vertex project=" + d.Project + " location=" + d.Location + " bucket=" + d.Bucket
	case OpenAI:
		return "openai origin=" + d.Origin
	}
	return string(d.Kind)
}

// Dests is each use's destination in the order main, risk, summary,
// librarian; a use riding another has that use's profile, and so its
// destination.
func (a Assignment) Dests() []Dest {
	out := make([]Dest, 0, 4)
	for _, u := range a.Uses() {
		out = append(out, DestOf(u, u.Purpose == Main))
	}
	return out
}

// ShownURL is a base URL as nagent may show it, in an error or on
// /settings: without the user name and password, the query and the
// fragment, which may hold a key. A URL that does not parse keeps
// neither what comes before its last "@" nor what follows a "?".
func ShownURL(raw string) string {
	// An opaque URL ("user:pw@host") keeps its user name in Opaque.
	if u, err := url.Parse(raw); err == nil && u.Opaque == "" {
		u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
		return u.String()
	}
	if i := strings.LastIndex(raw, "@"); i >= 0 {
		raw = raw[i+1:]
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	return raw
}
