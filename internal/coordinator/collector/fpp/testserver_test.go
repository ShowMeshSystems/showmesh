package fpp

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// testLogger discards output: these tests assert behavior, not log
// content.
func testLogger(t *testing.T) *slog.Logger {
	t.Helper()
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// loadTestdata reads a file from testdata/, failing the test immediately if
// it is missing — a missing fixture should never be silently treated as an
// empty response.
func loadTestdata(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("loadTestdata(%q): %v", name, err)
	}
	return body
}

// fppServer is a minimal httptest-backed stand-in for a real fppd's HTTP
// API. It records every request it receives (path and method), which is
// what TestMultiSyncEnabledNeverReadsTheSettingsEndpoint uses to prove the
// collector never requests /api/settings/MultiSyncEnabled at all — a
// stronger assertion than checking the decoded value, since it holds
// regardless of what that endpoint happens to return.
type fppServer struct {
	mu    sync.Mutex
	hits  map[string][]string // path -> methods observed, in order
	route map[string]http.HandlerFunc

	// trapPrefixes are path prefixes that panic the server the instant any
	// request path starts with one — see trapPrefix's doc comment.
	trapPrefixes []string

	// trapFired records a trapped request for start's t.Cleanup to assert on. net/http recovers
	// a handler panic and only logs it, so the panic alone would not fail the test.
	trapFired  atomic.Bool
	trapDetail atomic.Value // string, set at most once, first trap wins
}

func newFPPServer() *fppServer {
	return &fppServer{
		hits:  make(map[string][]string),
		route: make(map[string]http.HandlerFunc),
	}
}

// trapPrefix panics on any request whose path starts with prefix. A whole family is trapped
// so that a request to "/api/settings" or any other leaf under it cannot slip past.
func (s *fppServer) trapPrefix(prefix string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trapPrefixes = append(s.trapPrefixes, prefix)
}

// serveBody registers path to respond 200 with body and the given content
// type.
func (s *fppServer) serveBody(path string, body []byte) {
	s.route[path] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}
}

// serveStatus registers path to respond with a fixed HTTP status and no
// meaningful body, simulating an FPP-side error.
func (s *fppServer) serveStatus(path string, status int) {
	s.route[path] = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
	}
}

// serveRedirect answers path with 302 to location, standing in for an FPP that redirects
// to another host's command URL.
func (s *fppServer) serveRedirect(path, location string) {
	s.route[path] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	}
}

func (s *fppServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path] = append(s.hits[r.URL.Path], r.Method)
		var trapped string
		for _, prefix := range s.trapPrefixes {
			if strings.HasPrefix(r.URL.Path, prefix) {
				trapped = prefix
				break
			}
		}
		h, ok := s.route[r.URL.Path]
		s.mu.Unlock()

		if trapped != "" {
			detail := "request to " + r.URL.Path + " trapped under forbidden prefix " + trapped
			s.trapDetail.CompareAndSwap(nil, detail)
			s.trapFired.Store(true)
			panic("fppServer: " + detail + " — see doc.go for why")
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		srv.Close()
		if s.trapFired.Load() {
			detail, _ := s.trapDetail.Load().(string)
			t.Errorf("fppServer: %s. net/http recovers a handler panic per connection, so it never reaches this test's own goroutine — this assertion, not the panic, is what actually fails the test. See trapPrefix's doc comment.", detail)
		}
	})
	return srv
}

// hitCount reports how many requests path received.
func (s *fppServer) hitCount(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.hits[path])
}

// pathSet returns the sorted, deduplicated set of every distinct path this
// server has ever received a request for.
func (s *fppServer) pathSet() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	paths := make([]string, 0, len(s.hits))
	for p := range s.hits {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// assertExactPathSet fails t unless the distinct requested paths are exactly want, so an
// unexpected extra request is caught as well as a missing one.
func (s *fppServer) assertExactPathSet(t *testing.T, want ...string) {
	t.Helper()
	sort.Strings(want)
	got := s.pathSet()
	if len(got) != len(want) {
		t.Fatalf("fppServer: paths requested = %v, want exactly %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("fppServer: paths requested = %v, want exactly %v", got, want)
		}
	}
}

// assertOnlyGET fails the test if any recorded request used a method other
// than GET — the mechanical check behind the Step 3 contract's "the
// collector issues GET requests and nothing else."
func (s *fppServer) assertOnlyGET(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for path, methods := range s.hits {
		for _, m := range methods {
			if m != http.MethodGet {
				t.Errorf("fppServer: %s %s: collector must issue GET only", m, path)
			}
		}
	}
}
