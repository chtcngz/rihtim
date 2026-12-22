package explorer

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

type brokenAgent struct{ count int }

func (b *brokenAgent) RoundTrip(*http.Request) (*http.Response, error) { b.count++; return nil, io.EOF }
func TestAgentOnlyRetriesReads(t *testing.T) {
	for method, n := range map[string]int{"GET": 3, "POST": 1} {
		b := &brokenAgent{}
		_, err := (agentTransport{b}).RoundTrip(httptest.NewRequest(method, "/", nil))
		if err == nil || b.count != n {
			t.Fatalf("%s attempts=%d", method, b.count)
		}
	}
}
