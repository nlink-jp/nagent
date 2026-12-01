package backend

import "testing"

// A destination keeps scheme, host and port, normalized, and never the
// userinfo, path or query (design §14.5, D10).
func TestOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"http://localhost:1234/v1":            "http://localhost:1234",
		"HTTP://LocalHost:1234/v1?x=1":        "http://localhost:1234",
		"https://api.example.com/v1":          "https://api.example.com:443",
		"http://example.com":                  "http://example.com:80",
		"https://user:secret@host.example/v1": "https://host.example:443",
		"http://[::1]:8080/v1":                "http://[::1]:8080",
		"http://[::1]/v1":                     "http://[::1]:80",
		"ftp://host.example/x":                "ftp://host.example",
		"ftp://[fe80::1]/x":                   "ftp://[fe80::1]",
		"user:pw@not a url":                   "not a url",
	} {
		if got := Origin(in); got != want {
			t.Errorf("Origin(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDestOf(t *testing.T) {
	v := Use{Purpose: Main, Model: "m", Thinking: "high", Profile: Profile{Name: "a", Kind: Vertex, Project: "p", Location: "l", Bucket: "b", Safety: "x"}}
	if got := DestOf(v, true).Key(); got != "vertex project=p location=l bucket=b" {
		t.Fatal(got)
	}
	if got := DestOf(v, false).Key(); got != "vertex project=p location=l bucket=" {
		t.Fatal(got)
	}
	o := Use{Purpose: Risk, Profile: Profile{Name: "x", Kind: OpenAI, BaseURL: "http://u:k@h:1/v1", APIKey: "k", Provider: "lmstudio"}}
	if got := DestOf(o, true).Key(); got != "openai origin=http://h:1" {
		t.Fatal(got)
	}
	a := Assignment{Main: v, Risk: o, Summary: v, Librarian: o}
	a.Summary.Purpose, a.Librarian.Purpose = Summary, Librarian
	ds := a.Dests()
	if len(ds) != 4 || ds[0].Bucket != "b" || ds[2].Bucket != "" || ds[1].Origin != "http://h:1" || ds[3].Origin != "http://h:1" {
		t.Fatalf("%+v", ds)
	}
}

// A base URL is shown without what may hold a secret (first pre-release
// pass of addendum B).
func TestShownURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://user:pw@host:1234/v1?key=k#frag": "http://host:1234/v1",
		"https://host.example/v1":                "https://host.example/v1",
		"http://host/v1?":                        "http://host/v1",
		"user:pw@host v1?key=k":                  "host v1",
		"%zz://a:b@h?q":                          "h",
	} {
		if got := ShownURL(in); got != want {
			t.Errorf("ShownURL(%q) = %q, want %q", in, got, want)
		}
	}
}
