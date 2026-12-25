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

// countingNodeLister counts the reads a push to every node starts with, and
// fails one whose context has ended, as the real store does. The read happens
// inside the request, so a zero after the response is final.
type countingNodeLister struct {
	fakeNodeLister
	reads       int
	hasDeadline bool
}

func (l *countingNodeLister) Snapshot(ctx context.Context, now time.Time) ([]inventory.NodeView, error) {
	l.reads++
	_, l.hasDeadline = ctx.Deadline()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return l.fakeNodeLister.Snapshot(ctx, now)
}

// afterWriteIdentity runs after once a write transaction has ended.
type afterWriteIdentity struct {
	identity.Service
	after func()
}

func (a *afterWriteIdentity) AuditedWrite(ctx context.Context, fn func(context.Context, *store.Tx) (identity.AuditEntry, error)) error {
	err := a.Service.AuditedWrite(ctx, fn)
	if a.after != nil {
		a.after()
	}
	return err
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
	hook  *afterWriteIdentity
	token string
}

// newShowDeleteFixture stores two shows, the first of them active and each
// with a surface on render-01, through an API that publishes nothing, then
// returns one that publishes to pub.
func newShowDeleteFixture(t *testing.T, pub RenderPublisher) showDeleteFixture {
	t.Helper()
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	opts := Options{Clock: fixedClock(testNow), Logger: testLogger()}
	setup := New(showObjectsTestDeps(svc, st), opts)
	mustPutShow(t, setup, token, "halloween-2026", `{"name":"Halloween 2026"}`)
	mustPutShow(t, setup, token, "christmas-2026", `{"name":"Christmas 2026"}`)
	mustPutShowActive(t, setup, token, "halloween-2026")
	mustDeclareNode(t, st, "render-01")
	putSurfaceBody(t, setup, token, validSurfaceBodyNDI)
	christmasSurface := strings.NewReplacer("halloween-2026", "christmas-2026", `"startChannel": 1`, `"startChannel": 5001`,
		"ShowMesh Garage", "ShowMesh Porch").Replace(validSurfaceBodyNDI)
	req := newJSONRequest(t, http.MethodPut, "/api/v1/config/show.surface/porch", christmasSurface, map[string]string{"Authorization": "Bearer " + token})
	if resp, body := doRawRequest(t, setup.Handler, req); resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT porch: status = %d, want 200; body: %s", resp.StatusCode, body)
	}

	nodes := &countingNodeLister{}
	nodes.setViews([]inventory.NodeView{{NodeID: "render-01"}, {NodeID: "render-02"}})
	hook := &afterWriteIdentity{Service: svc}
	deps := showObjectsTestDeps(hook, st)
	deps.RenderPublisher = pub
	deps.Nodes = nodes
	return showDeleteFixture{api: New(deps, opts), st: st, nodes: nodes, hook: hook, token: token}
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

// A show delete removes the show's name and leaves its surfaces, so their
// channel ranges stay.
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
	wantRanges := map[string]string{"render-01": "0-3599,5000-8599", "render-02": ""}
	for i, env := range pub.payload {
		node := strings.Split(pub.topics[i], "/")[2]
		if got := env.Payload.Params["channelRanges"]; got != wantRanges[node] {
			t.Errorf("push to %s: channelRanges = %v, want %q", node, got, wantRanges[node])
		}
		names, err := json.Marshal(env.Payload.Params["showNames"])
		if err != nil {
			t.Fatal(err)
		}
		if string(names) != `["Halloween 2026"]` {
			t.Errorf("push %d: showNames = %s, want only Halloween 2026", i, names)
		}
	}
}

func TestDeleteShowPushesWhenTheRequestEndsAfterTheCommit(t *testing.T) {
	pub := &fakeRenderPublisher{}
	f := newShowDeleteFixture(t, pub)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.hook.after = cancel

	req := newJSONRequest(t, http.MethodDelete, "/api/v1/config/show/christmas-2026", `{"confirm":true}`, map[string]string{"Authorization": "Bearer " + f.token})
	doRawRequest(t, f.api.Handler, req.WithContext(ctx))
	if ctx.Err() == nil {
		t.Fatal("the request was never cancelled")
	}
	if _, err := f.st.GetConfigObject(context.Background(), config.ShowConfigKind, "christmas-2026"); !errors.Is(err, store.ErrConfigObjectNotFound) {
		t.Fatalf("read deleted show: err = %v, want not found", err)
	}
	waitForPublishCount(t, pub, "fppconnect.configure", 2)
	if !f.nodes.hasDeadline {
		t.Error("the node list read has no time limit")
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
