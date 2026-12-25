package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/inventory"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// countingNodeLister counts the reads a push to every node starts with. The
// read happens inside the request, so a zero after the response is final.
type countingNodeLister struct {
	fakeNodeLister
	reads int
}

func (l *countingNodeLister) Snapshot(ctx context.Context, now time.Time) ([]inventory.NodeView, error) {
	l.reads++
	return l.fakeNodeLister.Snapshot(ctx, now)
}

// refusingPublisher fails every publish and reports each attempt's topic.
type refusingPublisher struct {
	fakeRenderPublisher
	attempts chan string
}

func (p *refusingPublisher) Publish(_ context.Context, topic string, _ byte, _ bool, _ []byte) error {
	p.attempts <- topic
	return errors.New("broker unavailable")
}

type showDeleteFixture struct {
	api   *API
	st    *store.Store
	nodes *countingNodeLister
	token string
}

// newShowDeleteFixture stores two shows, the first of them active, through an
// API that publishes nothing, then returns one that publishes to pub.
func newShowDeleteFixture(t *testing.T, pub RenderPublisher) showDeleteFixture {
	t.Helper()
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	opts := Options{Clock: fixedClock(testNow), Logger: testLogger()}
	setup := New(showObjectsTestDeps(svc, st), opts)
	mustPutShow(t, setup, token, "halloween-2026", `{"name":"Halloween 2026"}`)
	mustPutShow(t, setup, token, "christmas-2026", `{"name":"Christmas 2026"}`)
	mustPutShowActive(t, setup, token, "halloween-2026")

	nodes := &countingNodeLister{}
	nodes.setViews([]inventory.NodeView{{NodeID: "render-01"}, {NodeID: "render-02"}})
	deps := showObjectsTestDeps(svc, st)
	deps.RenderPublisher = pub
	deps.Nodes = nodes
	return showDeleteFixture{api: New(deps, opts), st: st, nodes: nodes, token: token}
}

func (f showDeleteFixture) deleteShow(t *testing.T, id, ifMatch string) int {
	t.Helper()
	headers := map[string]string{"Authorization": "Bearer " + f.token}
	if ifMatch != "" {
		headers["If-Match"] = ifMatch
	}
	resp, _ := doRawRequest(t, f.api.Handler, newJSONRequest(t, http.MethodDelete, "/api/v1/config/show/"+id, `{"confirm":true}`, headers))
	return resp.StatusCode
}

func TestDeleteShowPushesTheRemainingShowsToEveryNode(t *testing.T) {
	pub := &fakeRenderPublisher{}
	f := newShowDeleteFixture(t, pub)

	if status := f.deleteShow(t, "christmas-2026", ""); status != http.StatusNoContent {
		t.Fatalf("delete: status = %d, want 204", status)
	}
	waitForPublishCount(t, pub, "fppconnect.configure", 2)
	got := fppConnectConfigureTargetNodeIDs(t, pub)
	sort.Strings(got)
	if strings.Join(got, ",") != "render-01,render-02" {
		t.Fatalf("pushed nodes = %v, want render-01 and render-02 once each", got)
	}
	for i, env := range pub.payload {
		names, err := json.Marshal(env.Payload.Params["showNames"])
		if err != nil {
			t.Fatal(err)
		}
		if string(names) != `["Halloween 2026"]` {
			t.Errorf("push %d: showNames = %s, want only Halloween 2026", i, names)
		}
	}
}

func TestRefusedShowDeletePushesNothing(t *testing.T) {
	for name, tt := range map[string]struct{ id, ifMatch string }{
		"active show":  {id: "halloween-2026"},
		"stale delete": {id: "christmas-2026", ifMatch: `"7"`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newShowDeleteFixture(t, &fakeRenderPublisher{})
			if status := f.deleteShow(t, tt.id, tt.ifMatch); status != http.StatusConflict {
				t.Fatalf("delete: status = %d, want 409", status)
			}
			if f.nodes.reads != 0 {
				t.Errorf("a refused delete started %d pushes to every node, want none", f.nodes.reads)
			}
		})
	}
}

func TestDeleteShowSucceedsWhenThePushFails(t *testing.T) {
	assertDeleted := func(t *testing.T, f showDeleteFixture) {
		t.Helper()
		if status := f.deleteShow(t, "christmas-2026", ""); status != http.StatusNoContent {
			t.Fatalf("delete: status = %d, want 204", status)
		}
		if _, err := f.st.GetConfigObject(context.Background(), config.ShowConfigKind, "christmas-2026"); !errors.Is(err, store.ErrConfigObjectNotFound) {
			t.Errorf("read deleted show: err = %v, want not found", err)
		}
	}
	t.Run("publish fails", func(t *testing.T) {
		pub := &refusingPublisher{attempts: make(chan string, 2)}
		assertDeleted(t, newShowDeleteFixture(t, pub))
		for range 2 {
			select {
			case <-pub.attempts:
			case <-time.After(10 * time.Second):
				t.Fatal("a node was never pushed")
			}
		}
	})
	t.Run("node list fails", func(t *testing.T) {
		f := newShowDeleteFixture(t, &fakeRenderPublisher{})
		f.nodes.err = errors.New("simulated read failure")
		assertDeleted(t, f)
		if f.nodes.reads != 1 {
			t.Errorf("node list reads = %d, want 1", f.nodes.reads)
		}
	})
}
