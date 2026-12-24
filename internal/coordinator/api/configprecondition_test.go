package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/config"
	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
)

func TestCheckRevisionPrecondition(t *testing.T) {
	none := revisionPrecondition{}
	ifMatch := func(rev int64) revisionPrecondition {
		return revisionPrecondition{Mode: revisionPreconditionIfMatch, Revision: rev}
	}
	createOnly := revisionPrecondition{Mode: revisionPreconditionIfNoneMatchCreate}

	tests := []struct {
		name         string
		current      int64
		deleted      bool
		precondition revisionPrecondition
		wantRefused  bool
		wantActual   int64
	}{
		{"live, no header", 3, false, none, false, 0},
		{"live, If-Match equal", 3, false, ifMatch(3), false, 0},
		{"live, If-Match different", 3, false, ifMatch(2), true, 3},
		{"live, If-None-Match", 3, false, createOnly, true, 3},
		{"deleted, no header", 3, true, none, false, 0},
		{"deleted, If-Match equal", 3, true, ifMatch(3), true, 0},
		{"deleted, If-Match different", 3, true, ifMatch(2), true, 0},
		{"deleted, If-None-Match", 3, true, createOnly, false, 0},
		{"never existed, no header", 0, false, none, false, 0},
		// No equal case: a parsed If-Match is always 1 or more.
		{"never existed, If-Match", 0, false, ifMatch(1), true, 0},
		{"never existed, If-None-Match", 0, false, createOnly, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkRevisionPrecondition(config.ShowActionConfigKind, "a", tt.precondition, tt.current, tt.deleted)
			if !tt.wantRefused {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			var conflict *errConfigRevisionPreconditionFailed
			if !errors.As(err, &conflict) {
				t.Fatalf("err = %v, want errConfigRevisionPreconditionFailed", err)
			}
			if conflict.actualRevision != tt.wantActual || conflict.deleted != tt.deleted {
				t.Errorf("actualRevision, deleted = %d, %v, want %d, %v", conflict.actualRevision, conflict.deleted, tt.wantActual, tt.deleted)
			}
		})
	}
}

const deletedActionPath = "/api/v1/config/show.action/start-main-show"

// newDeletedShowAction creates an action twice and deletes it, so its last
// revision is 2, and returns a function that sends requests to its path.
func newDeletedShowAction(t *testing.T) func(method, body string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	svc, st, _ := newTestIdentityServiceWithStore(t, fixedClock(testNow))
	admin := mustCreatePrincipal(t, svc, "admin-1", identity.RoleAdmin)
	token := mustIssueToken(t, svc, admin.ID)
	api := New(showConfigTestDeps(svc, st), Options{Clock: fixedClock(testNow), Logger: testLogger()})
	mustPutShow(t, api, token, "halloween-2026", `{"name":"halloween-2026"}`)

	send := func(method, body string, headers map[string]string) (*http.Response, []byte) {
		h := map[string]string{"Authorization": "Bearer " + token}
		for k, v := range headers {
			h[k] = v
		}
		return doRawRequest(t, api.Handler, newJSONRequest(t, method, deletedActionPath, body, h))
	}
	for range 2 {
		if resp, body := send(http.MethodPut, validShowActionFPPBody, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("setup PUT: status = %d, want 200; body: %s", resp.StatusCode, body)
		}
	}
	if resp, body := send(http.MethodDelete, `{"confirm":true}`, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("setup DELETE: status = %d, want 204; body: %s", resp.StatusCode, body)
	}
	return send
}

func TestPutDeletedShowActionCreateOnlySucceeds(t *testing.T) {
	send := newDeletedShowAction(t)

	resp, body := send(http.MethodPut, validShowActionFPPBody, map[string]string{"If-None-Match": "*"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create-only PUT: status = %d, want 200; body: %s", resp.StatusCode, body)
	}
	if got := decodeMap(t, body)["revision"]; got != float64(3) {
		t.Errorf("revision = %v, want 3", got)
	}
	if resp, body := send(http.MethodGet, "", nil); resp.StatusCode != http.StatusOK {
		t.Errorf("GET after re-create: status = %d, want 200; body: %s", resp.StatusCode, body)
	}
	if resp, body := send(http.MethodPut, validShowActionFPPBody, map[string]string{"If-None-Match": "*"}); resp.StatusCode != http.StatusConflict {
		t.Errorf("second create-only PUT: status = %d, want 409; body: %s", resp.StatusCode, body)
	}
}

func TestPutDeletedShowActionIfMatchIsRefused(t *testing.T) {
	send := newDeletedShowAction(t)

	resp, body := send(http.MethodPut, validShowActionFPPBody, map[string]string{"If-Match": `"2"`})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("If-Match PUT: status = %d, want 409; body: %s", resp.StatusCode, body)
	}
	problem := decodeMap(t, body)
	if problem["type"] != ProblemTypeConfigRevisionPreconditionFailed {
		t.Errorf("type = %v, want %v", problem["type"], ProblemTypeConfigRevisionPreconditionFailed)
	}
	if want := "The action start-main-show has been deleted. Create it again if you still need it."; problem["detail"] != want {
		t.Errorf("detail = %v, want %q", problem["detail"], want)
	}
	if resp, body := send(http.MethodGet, "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET after refused PUT: status = %d, want 404; body: %s", resp.StatusCode, body)
	}
}

func TestDeleteDeletedShowActionIfMatchIsNotFound(t *testing.T) {
	send := newDeletedShowAction(t)

	for _, rev := range []string{`"1"`, `"2"`} {
		if resp, body := send(http.MethodDelete, `{"confirm":true}`, map[string]string{"If-Match": rev}); resp.StatusCode != http.StatusNotFound {
			t.Errorf("DELETE with If-Match %s: status = %d, want 404; body: %s", rev, resp.StatusCode, body)
		}
	}
}

func TestPreviewConflictProblemForDeletedObjectDoesNotSuggestRetry(t *testing.T) {
	err := checkRevisionPrecondition(config.IntegrationBrokerConfigKind, "b",
		revisionPrecondition{Mode: revisionPreconditionIfMatch, Revision: 3}, 3, true)
	var conflict *errConfigRevisionPreconditionFailed
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want errConfigRevisionPreconditionFailed", err)
	}
	p := previewConflictProblem(conflict)
	if p.Status != http.StatusConflict || !strings.Contains(p.Detail, "deleted") || strings.Contains(p.Detail, "retry") {
		t.Errorf("problem = %+v, want a 409 that says it was deleted and does not suggest a retry", p)
	}
}
