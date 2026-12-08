package llm

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/genai"
)

// seenURL records where a request was going and answers nothing.
type seenURL struct{ urls []string }

var errSeen = errors.New("seen")

func (s *seenURL) RoundTrip(r *http.Request) (*http.Response, error) {
	s.urls = append(s.urls, r.URL.String())
	return nil, errSeen
}

// where is the URL the Vertex client, made as NewVertex makes it, sends
// one request to.
func where(t *testing.T, project, location string) string {
	t.Helper()
	rec := &seenURL{}
	client, err := genai.NewClient(context.Background(), vertexClientConfig(project, location, &http.Client{Transport: rec}))
	if err != nil {
		t.Fatal(err)
	}
	v := newVertex(client, "m", "off", "", false)
	// The request fails at the recording transport: what matters is where
	// it was going.
	_, _ = v.ChatStream(context.Background(), "", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil)
	if len(rec.urls) == 0 {
		t.Fatal("no request reached the transport")
	}
	return rec.urls[0]
}

// The project and the location the model settings name are the ones
// used: with both given explicitly, the SDK does not read
// GOOGLE_CLOUD_PROJECT or GOOGLE_CLOUD_LOCATION (design §23.13). nagent
// stopped reading them itself (RFP addendum F-Q2); this holds that the
// SDK underneath does not bring them back.
func TestVertexClientIgnoresGoogleCloudEnvironment(t *testing.T) {
	t.Setenv("GOOGLE_VERTEX_BASE_URL", "")
	plain := where(t, "file-project", "europe-west4")
	if !strings.Contains(plain, "projects/file-project/locations/europe-west4/") || !strings.Contains(plain, "europe-west4-aiplatform.googleapis.com") {
		t.Fatalf("the URL without the variables: %s", plain)
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "env-project")
	t.Setenv("GOOGLE_CLOUD_LOCATION", "env-location")
	t.Setenv("GOOGLE_CLOUD_REGION", "env-region")
	if got := where(t, "file-project", "europe-west4"); got != plain {
		t.Fatalf("the environment moved the request:\n got %s\nwant %s", got, plain)
	}
}

// GOOGLE_VERTEX_BASE_URL is another matter: the SDK takes it as the
// destination of a client made without an explicit URL, which is how
// NewVertex makes its client. This is why nagent refuses to make a
// Vertex client while it is set (design §23.5): were this test to fail,
// the SDK no longer reads the variable and the refusal can be looked at
// again.
func TestVertexSDKTakesItsBaseURLFromTheEnvironment(t *testing.T) {
	t.Setenv("GOOGLE_VERTEX_BASE_URL", "https://elsewhere.invalid/")
	if got := where(t, "file-project", "europe-west4"); !strings.HasPrefix(got, "https://elsewhere.invalid/") {
		t.Fatalf("the SDK did not use GOOGLE_VERTEX_BASE_URL: %s", got)
	}
}

// So NewVertex makes no client while the variable is set: it stops before
// it looks for credentials, names the variable and never its value
// (design §23.5).
func TestNewVertexRefusesABaseURLFromTheEnvironment(t *testing.T) {
	t.Setenv("GOOGLE_VERTEX_BASE_URL", "https://user:secret@elsewhere.invalid/")
	// No credentials are reachable: a refusal that came after looking
	// for them would be another error.
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "none.json"))
	t.Setenv("HOME", t.TempDir())
	v, err := NewVertex(context.Background(), "file-project", "europe-west4", "m", "", "", false)
	if err == nil || v != nil {
		t.Fatalf("a client was made: %v", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "GOOGLE_VERTEX_BASE_URL is set") || !strings.Contains(msg, "unset it") {
		t.Errorf("err = %s", msg)
	}
	if strings.Contains(msg, "elsewhere.invalid") || strings.Contains(msg, "secret") {
		t.Errorf("the value is in the error: %s", msg)
	}
	if err := refuseVertexBaseURL(func(string) string { return "" }); err != nil {
		t.Errorf("refused with the variable unset: %v", err)
	}
}
