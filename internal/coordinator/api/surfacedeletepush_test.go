package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/fppconnectpush"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
	"github.com/showmeshsystems/showmesh/internal/coordinator/store"
)

// beforeWriteIdentity runs before once, after a request is validated and
// before its write transaction opens.
type beforeWriteIdentity struct {
	identity.Service
	before func()
}

func (b *beforeWriteIdentity) AuditedWrite(ctx context.Context, fn func(context.Context, *store.Tx) (identity.AuditEntry, error)) error {
	if run := b.before; run != nil {
		b.before = nil
		run()
	}
	return b.Service.AuditedWrite(ctx, fn)
}

type surfaceDeleteFixture struct {
	setup *API // publishes nothing
	api   *API // publishes to pub
	st    *store.Store
	pub   *fakeRenderPublisher
	hook  *beforeWriteIdentity
	logs  *bytes.Buffer // read only after waitForPushes
	token string
}

func newSurfaceDeleteFixture(t *testing.T) surfaceDeleteFixture {
	t.Helper()
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	token := mustIssueToken(t, svc, mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin).ID)
	hook := &beforeWriteIdentity{Service: svc}
	pub := &fakeRenderPublisher{}
	deps := showObjectsTestDeps(hook, st)
	deps.RenderPublisher = pub
	deps.FPPConnectStatus = fppconnectpush.NewStatusStore()
	logs := &bytes.Buffer{}
	opts := Options{Clock: fixedClock(testNow), Logger: testLogger()}
	f := surfaceDeleteFixture{setup: New(showObjectsTestDeps(svc, st), opts), st: st, pub: pub, hook: hook, logs: logs, token: token}
	f.api = New(deps, Options{Clock: fixedClock(testNow), Logger: slog.New(slog.NewTextHandler(logs, nil))})
	mustDeclareNode(t, st, "render-01")
	mustDeclareNode(t, st, "render-02")
	mustPutShow(t, f.setup, token, "halloween-2026", `{"name":"Halloween 2026"}`)
	return f
}

func (f surfaceDeleteFixture) deleteGarage(t *testing.T, headers map[string]string) int {
	t.Helper()
	h := map[string]string{"Authorization": "Bearer " + f.token}
	for k, v := range headers {
		h[k] = v
	}
	resp, _ := doRawRequest(t, f.api.Handler, newJSONRequest(t, http.MethodDelete, "/api/v1/config/show.surface/garage", `{"confirm":true}`, h))
	return resp.StatusCode
}

// waitForPushes returns once every push a finished request started has ended.
func (f surfaceDeleteFixture) waitForPushes() { f.api.h.fppConnectPushWG.Wait() }

// assertNoPush checks the push warning as well as the publisher: a push for
// an empty node id fails with that warning before it reaches the publisher.
func (f surfaceDeleteFixture) assertNoPush(t *testing.T) {
	t.Helper()
	f.waitForPushes()
	if got := fppConnectConfigureTargetNodeIDs(t, f.pub); len(got) != 0 {
		t.Errorf("pushed nodes = %v, want none", got)
	}
	for _, node := range []string{"render-01", "render-02"} {
		if obs := f.api.h.deps.FPPConnectStatus.NodeFPPConnectObservations(node); obs != nil {
			t.Errorf("push status for node %q = %v, want none", node, obs)
		}
	}
	if strings.Contains(f.logs.String(), "fppconnect config push failed") {
		t.Errorf("log = %s, want no attempted push", f.logs)
	}
}

func TestDeleteShowSurfacePushesToItsNode(t *testing.T) {
	f := newSurfaceDeleteFixture(t)
	putSurfaceBody(t, f.setup, f.token, validSurfaceBodyNDI)

	if status := f.deleteGarage(t, map[string]string{"If-Match": `"7"`}); status != http.StatusConflict {
		t.Fatalf("stale delete: status = %d, want 409", status)
	}
	f.assertNoPush(t)

	if status := f.deleteGarage(t, nil); status != http.StatusNoContent {
		t.Fatalf("delete: status = %d, want 204", status)
	}
	waitForPublishCount(t, f.pub, "fppconnect.configure", 1)
	if got := fppConnectConfigureTargetNodeIDs(t, f.pub); len(got) != 1 || got[0] != "render-01" {
		t.Fatalf("pushed nodes = %v, want [render-01]", got)
	}
	if got := f.pub.payload[0].Payload.Params["channelRanges"]; got != "" {
		t.Errorf("pushed channelRanges = %v, want empty", got)
	}
}

func TestDeleteShowSurfaceWithNoReadableNodePushesNothing(t *testing.T) {
	for name, payload := range map[string]string{
		"no node":         `{"show":"halloween-2026"}`,
		"unreadable node": `{"show":"halloween-2026","node":5}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newSurfaceDeleteFixture(t)
			ctx := context.Background()
			if _, err := f.st.CreateConfigRevision(ctx, store.ConfigRevisionRecord{
				Kind: config.ShowSurfaceConfigKind, ObjectID: "garage", Revision: 1, PayloadJSON: payload, Source: "test",
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := f.st.ActivateConfigRevision(ctx, config.ShowSurfaceConfigKind, "garage", 1); err != nil {
				t.Fatal(err)
			}
			if status := f.deleteGarage(t, nil); status != http.StatusNoContent {
				t.Fatalf("delete: status = %d, want 204", status)
			}
			f.assertNoPush(t)
		})
	}
}

func TestDeleteShowSurfaceSucceedsWhenThePushFails(t *testing.T) {
	f := newSurfaceDeleteFixture(t)
	putSurfaceBody(t, f.setup, f.token, validSurfaceBodyNDI)
	f.pub.err = errors.New("broker unavailable")
	if status := f.deleteGarage(t, nil); status != http.StatusNoContent {
		t.Fatalf("delete: status = %d, want 204", status)
	}
	if _, err := f.st.GetConfigObject(context.Background(), config.ShowSurfaceConfigKind, "garage"); !errors.Is(err, store.ErrConfigObjectNotFound) {
		t.Errorf("read deleted surface: err = %v, want not found", err)
	}
	f.waitForPushes()
	for _, want := range []string{"fppconnect config push failed", "node_id=render-01", "broker unavailable"} {
		if !strings.Contains(f.logs.String(), want) {
			t.Errorf("log = %s, want the failed push to render-01 (missing %q)", f.logs, want)
		}
	}
}

func TestDeleteShowSurfaceRacingAMovePushesBothNodes(t *testing.T) {
	f := newSurfaceDeleteFixture(t)
	putSurfaceBody(t, f.setup, f.token, validSurfaceBodyNDI)

	f.hook.before = func() {
		putSurfaceBody(t, f.api, f.token, strings.Replace(validSurfaceBodyNDI, "render-01", "render-02", 1))
	}
	if status := f.deleteGarage(t, nil); status != http.StatusNoContent {
		t.Fatalf("delete: status = %d, want 204", status)
	}
	// The move pushes both nodes; the delete pushes the one it moved to.
	waitForPublishCount(t, f.pub, "fppconnect.configure", 3)
	got := fppConnectConfigureTargetNodeIDs(t, f.pub)
	sort.Strings(got)
	if strings.Join(got, ",") != "render-01,render-02,render-02" {
		t.Fatalf("pushed nodes = %v, want render-01 once and render-02 twice", got)
	}
}
