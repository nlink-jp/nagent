package llm

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"
)

// A server that is not there is said with what to check; any other
// failure keeps its own words, and the cause stays reachable either way.
func TestUnreachableSaysWhatToCheck(t *testing.T) {
	o := &OpenAI{origin: "http://localhost:1234"}
	cause := errors.New("connection refused")
	dial := &url.Error{Op: "Post", URL: "http://localhost:1234/v1", Err: &net.OpError{Op: "dial", Net: "tcp", Err: cause}}
	got := o.unreachable(fmt.Errorf("wrapped: %w", dial))
	for _, want := range []string{"cannot connect to the server at http://localhost:1234", "check that it is running", "base_url"} {
		if !strings.Contains(got.Error(), want) {
			t.Errorf("error lacks %q: %v", want, got)
		}
	}
	if !errors.Is(got, cause) {
		t.Errorf("the cause is lost: %v", got)
	}
	for _, other := range []error{
		&net.OpError{Op: "read", Net: "tcp", Err: cause},
		&APIError{Status: 404, Body: "no such model"},
	} {
		if got := o.unreachable(other); got != other {
			t.Errorf("unreachable(%v) = %v", other, got)
		}
	}
}
