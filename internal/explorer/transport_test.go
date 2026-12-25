package explorer

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

type brokenTool struct{ count int }

func (b *brokenTool) RoundTrip(*http.Request) (*http.Response, error) { b.count++; return nil, io.EOF }
func TestOnlyReadsAreRetried(t *testing.T) {
	for method, n := range map[string]int{"GET": 3, "POST": 1} {
		b := &brokenTool{}
		_, err := (retryTransport{b}).RoundTrip(httptest.NewRequest(method, "/", nil))
		if err == nil || b.count != n {
			t.Fatalf("%s attempts=%d", method, b.count)
		}
	}
}
