package server

// End-to-end test of approval protection against real PostgreSQL and Redis.
// It skips without ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"
)

type approvalRef struct {
	Approval *struct {
		Number int    `json:"number"`
		Status string `json:"status"`
	} `json:"approval"`
	Changed   int    `json:"changed"`
	Signature string `json:"signature"`
}

type approvalRequest struct {
	Number    int    `json:"number"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	Note      string `json:"note"`
	Submitter struct {
		Type string `json:"type"`
		Name string `json:"name"`
	} `json:"submitter"`
	Decision *struct {
		By           string `json:"by"`
		SelfApproved bool   `json:"self_approved"`
		Reason       string `json:"reason"`
		Failure      string `json:"failure"`
	} `json:"decision"`
	Items []struct {
		Op  string `json:"op"`
		Key string `json:"key"`
	} `json:"items"`
	Digest    string `json:"digest"`
	Signature string `json:"signature"`
	Can       struct {
		Approve, Reject, Withdraw, Values bool
	} `json:"can"`
}

func (c *client) approval(o string, n int) approvalRequest {
	c.t.Helper()
	var r approvalRequest
	c.must("GET", o+"/approval-requests/"+strconv.Itoa(n), nil, &r)
	return r
}

func (c *client) approvals(o, view string) []int {
	c.t.Helper()
	var out struct {
		Requests []approvalRequest `json:"requests"`
	}
	c.must("GET", o+"/approval-requests?view="+view, nil, &out)
	ns := make([]int, len(out.Requests))
	for i, r := range out.Requests {
		ns[i] = r.Number
	}
	return ns
}

func TestIntegrationApprovals(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	a, b, o := f.alice, f.bob, f.o
	prod := f.env("payment-api", "prod")
	before := time.Now()
	time.Sleep(20 * time.Millisecond)

	// Protection is set by whoever holds 审批保护.
	b.expect(http.StatusForbidden, "forbidden", "PUT", o+"/approval-protection/environments/payment-api/prod", map[string]bool{"protected": true})
	a.must("PUT", o+"/approval-protection/environments/payment-api/prod", map[string]bool{"protected": true}, nil)
	var prot struct {
		Environments []struct {
			Project, Environment string
			Protected            bool
		} `json:"environments"`
	}
	a.must("GET", o+"/approval-protection", nil, &prot)
	if i := slices.IndexFunc(prot.Environments, func(e struct {
		Project, Environment string
		Protected            bool
	}) bool {
		return e.Project == "payment-api" && e.Environment == "prod"
	}); i < 0 || !prot.Environments[i].Protected {
		t.Fatalf("protection %+v", prot.Environments)
	}

	// bob may write prod; his change waits for approval and nothing changes yet.
	f.grant("user", f.bobID, "prod:/*", "list", "read", "write", "delete")
	update := func(c *client, key, value string) approvalRef {
		c.t.Helper()
		var view envView
		c.must("GET", prod, nil, &view)
		id, v := view.secret(key)
		var ref approvalRef
		status, code := c.do("POST", prod+"/changes", map[string]any{"note": "rotate " + key, "changes": []map[string]any{
			{"op": "update", "secret_id": id, "expected_version": v, "value_type": "text", "value": value},
		}}, &ref)
		if status != http.StatusAccepted || ref.Approval == nil {
			t.Fatalf("update %s: %d %s %+v", key, status, code, ref)
		}
		return ref
	}
	value := func(key string) string {
		var view envView
		a.must("GET", prod, nil, &view)
		id, _ := view.secret(key)
		return a.reveal(f.org, id)
	}
	first := update(b, "STRIPE_KEY", "sk-prod-2").Approval.Number
	if got := value("STRIPE_KEY"); got != "sk-prod-1" {
		t.Fatalf("held change applied: %s", got)
	}
	var marked struct {
		Secrets []struct {
			Key            string `json:"key"`
			PendingRequest *int   `json:"pending_request"`
		} `json:"secrets"`
	}
	a.must("GET", prod, nil, &marked)
	if marked.Secrets[0].PendingRequest == nil || *marked.Secrets[0].PendingRequest != first {
		t.Fatalf("pending mark %+v", marked.Secrets)
	}

	// Approvers see the waiting list; bob sees only his own requests.
	var sum struct {
		Pending int  `json:"pending"`
		Review  bool `json:"review"`
	}
	a.must("GET", o+"/approval-requests-summary", nil, &sum)
	if sum.Pending != 1 || !sum.Review {
		t.Fatalf("alice summary %+v", sum)
	}
	b.must("GET", o+"/approval-requests-summary", nil, &sum)
	if sum.Pending != 0 || sum.Review {
		t.Fatalf("bob summary %+v", sum)
	}
	b.expect(http.StatusForbidden, "forbidden", "GET", o+"/approval-requests?view=pending", nil)
	if got := b.approvals(o, "mine"); !slices.Equal(got, []int{first}) {
		t.Fatalf("bob mine %v", got)
	}
	req := b.approval(o, first)
	if req.Kind != "secret_change" || req.Note != "rotate STRIPE_KEY" || len(req.Items) != 1 || req.Items[0].Key != "STRIPE_KEY" ||
		req.Can.Approve || !req.Can.Withdraw || req.Submitter.Name != "bob" {
		t.Fatalf("bob sees %+v", req)
	}
	b.expect(http.StatusForbidden, "forbidden", "POST", o+"/approval-requests/"+strconv.Itoa(first)+"/approve", nil)

	// The values before and after, for whoever may read the key.
	var vals struct {
		Items []struct {
			Before, After *struct {
				Value *string `json:"value"`
			}
		} `json:"items"`
	}
	a.must("POST", o+"/approval-requests/"+strconv.Itoa(first)+"/values", nil, &vals)
	if len(vals.Items) != 1 || *vals.Items[0].Before.Value != "sk-prod-1" || *vals.Items[0].After.Value != "sk-prod-2" {
		t.Fatalf("values %+v", vals)
	}

	// Approving applies the change as bob.
	a.must("POST", o+"/approval-requests/"+strconv.Itoa(first)+"/approve", nil, &req)
	if req.Status != "approved" || req.Decision == nil || req.Decision.By != "alice" || req.Decision.SelfApproved {
		t.Fatalf("approved %+v", req)
	}
	if got := value("STRIPE_KEY"); got != "sk-prod-2" {
		t.Fatalf("after approval %s", got)
	}
	a.expect(http.StatusConflict, "request_decided", "POST", o+"/approval-requests/"+strconv.Itoa(first)+"/approve", nil)

	// Two requests on the same version: the second can no longer apply.
	stale := update(b, "STRIPE_KEY", "sk-prod-3").Approval.Number
	own := update(a, "STRIPE_KEY", "sk-prod-4").Approval.Number
	a.must("POST", o+"/approval-requests/"+strconv.Itoa(own)+"/approve", nil, &req)
	if req.Status != "approved" || !req.Decision.SelfApproved {
		t.Fatalf("self approval %+v", req)
	}
	a.must("POST", o+"/approval-requests/"+strconv.Itoa(stale)+"/approve", nil, &req)
	if req.Status != "failed" || req.Decision.Failure != "stale" {
		t.Fatalf("stale request %+v", req)
	}
	if got := value("STRIPE_KEY"); got != "sk-prod-4" {
		t.Fatalf("after stale approval %s", got)
	}

	// Rejecting needs a reason, which bob reads.
	var ref approvalRef
	status, _ := b.do("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "NEW_KEY", "value_type": "text", "value": "new"},
	}}, &ref)
	if status != http.StatusAccepted {
		t.Fatalf("create: %d", status)
	}
	rejected := strconv.Itoa(ref.Approval.Number)
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.reason", "reason_required", "POST", o+"/approval-requests/"+rejected+"/reject", map[string]string{"reason": " "})
	a.must("POST", o+"/approval-requests/"+rejected+"/reject", map[string]string{"reason": "not before the release"}, nil)
	req = b.approval(o, ref.Approval.Number)
	if req.Status != "rejected" || req.Decision.Reason != "not before the release" || req.Can.Withdraw {
		t.Fatalf("rejected %+v", req)
	}

	// Only the submitter withdraws.
	withdrawn := update(b, "STRIPE_KEY", "sk-prod-5").Approval.Number
	a.expect(http.StatusForbidden, "forbidden", "POST", o+"/approval-requests/"+strconv.Itoa(withdrawn)+"/withdraw", nil)
	b.must("POST", o+"/approval-requests/"+strconv.Itoa(withdrawn)+"/withdraw", nil, &req)
	if req.Status != "withdrawn" {
		t.Fatalf("withdrawn %+v", req)
	}
	if got := a.approvals(o, "pending"); len(got) != 0 {
		t.Fatalf("still pending %v", got)
	}
	if got := a.approvals(o, "done"); len(got) != 5 {
		t.Fatalf("done %v", got)
	}

	// Rolling the environment back waits as well, and applies once approved.
	ref = approvalRef{}
	status, _ = a.do("POST", prod+"/rollback", map[string]any{"at": before, "note": "undo"}, &ref)
	if status != http.StatusAccepted || ref.Approval == nil || ref.Changed != 1 {
		t.Fatalf("rollback: %d %+v", status, ref)
	}
	a.must("POST", o+"/approval-requests/"+strconv.Itoa(ref.Approval.Number)+"/approve", nil, &req)
	if req.Status != "approved" {
		t.Fatalf("rollback approval %+v", req)
	}
	if got := value("STRIPE_KEY"); got != "sk-prod-1" {
		t.Fatalf("after rollback %s", got)
	}

	// A protected environment, and its project, are not deleted.
	a.expect(http.StatusConflict, "environment_protected", "DELETE", prod, nil)
	a.expect(http.StatusConflict, "environment_protected", "DELETE", o+"/projects/payment-api", nil)

	// A protected signing key: the machine gets a request, then the signature.
	keys := o + "/projects/payment-api/kms/keys"
	var key kmsKey
	a.must("POST", keys, map[string]string{"name": "release", "algorithm": "ecdsa-p256"}, &key)
	a.must("POST", keys, map[string]string{"name": "data", "algorithm": "aes-256-gcm"}, nil)
	a.expect(http.StatusConflict, "not_signing_key", "PUT", o+"/approval-protection/kms-keys/payment-api/data", map[string]bool{"protected": true})
	a.must("PUT", o+"/approval-protection/kms-keys/payment-api/release", map[string]bool{"protected": true}, nil)
	token := f.approle("release-ci")
	var roles struct {
		AppRoles []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"approles"`
	}
	a.must("GET", o+"/machines", nil, &roles)
	f.grant("machine", roles.AppRoles[0].ID, "kms:release", "sign")
	machine := machineClient(t, f.srv, token)
	sum256 := sha256.Sum256([]byte("app-release.apk"))
	ref = approvalRef{}
	status, _ = machine.do("POST", keys+"/release/sign", map[string]string{"digest": hex.EncodeToString(sum256[:]), "note": "v1.2.0"}, &ref)
	if status != http.StatusAccepted || ref.Approval == nil || ref.Signature != "" {
		t.Fatalf("protected sign: %d %+v", status, ref)
	}
	n := ref.Approval.Number
	if req = machine.approval(o, n); req.Status != "pending" || req.Signature != "" || req.Digest != hex.EncodeToString(sum256[:]) {
		t.Fatalf("machine sees %+v", req)
	}
	machine.expect(http.StatusNotFound, "not_found", "GET", o+"/approval-requests/"+strconv.Itoa(first), nil)
	// The machine lists only its own requests, whatever view it asks for.
	var mine struct {
		Requests []struct {
			Number int `json:"number"`
		} `json:"requests"`
	}
	for _, view := range []string{"", "?view=mine", "?view=done"} {
		machine.must("GET", o+"/approval-requests"+view, nil, &mine)
		if len(mine.Requests) != 1 || mine.Requests[0].Number != n {
			t.Fatalf("the machine lists %+v with %q", mine.Requests, view)
		}
	}
	// It withdraws a request of its own, not someone else's.
	machine.expect(http.StatusNotFound, "not_found", "POST", o+"/approval-requests/"+strconv.Itoa(first)+"/withdraw", nil)
	status, _ = machine.do("POST", keys+"/release/sign", map[string]string{"digest": hex.EncodeToString(sum256[:]), "note": "v1.2.0 again"}, &ref)
	if status != http.StatusAccepted {
		t.Fatalf("second protected sign: %d", status)
	}
	machine.must("POST", o+"/approval-requests/"+strconv.Itoa(ref.Approval.Number)+"/withdraw", nil, nil)
	if w := machine.approval(o, ref.Approval.Number); w.Status != "withdrawn" {
		t.Fatalf("withdrawn request %+v", w)
	}
	a.must("POST", o+"/approval-requests/"+strconv.Itoa(n)+"/approve", nil, nil)
	req = machine.approval(o, n)
	sig, _ := base64.StdEncoding.DecodeString(req.Signature)
	a.must("GET", keys+"/release", nil, &key)
	block, _ := pem.Decode([]byte(key.PublicKey))
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != "approved" || !ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), sum256[:], sig) {
		t.Fatalf("approved signature %+v", req)
	}
	if len(key.Usage) != 1 || key.Usage[0].Actor != "release-ci" {
		t.Fatalf("usage %+v", key.Usage)
	}
	a.expect(http.StatusConflict, "kms_key_protected", "DELETE", keys+"/release", nil)
}

// A request that relied on a single-use grant fails when the grant was used
// before the approval, and says so.
func TestIntegrationApprovalSingleUseSpent(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	a, b, o := f.alice, f.bob, f.o
	prod := f.env("payment-api", "prod")
	f.create("payment-api", "prod", "/", "API_KEY", "v1")
	a.must("PUT", o+"/approval-protection/environments/payment-api/prod", map[string]bool{"protected": true}, nil)
	a.must("POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": f.bobID, "project": "payment-api", "scope": "prod:/API_KEY",
		"actions": []string{"list", "read", "write"}, "single_use": true,
	}, nil)

	var view envView
	b.must("GET", prod, nil, &view)
	id, v := view.secret("API_KEY")
	var ref approvalRef
	if status, code := b.do("POST", prod+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "update", "secret_id": id, "expected_version": v, "value_type": "text", "value": "v2"},
	}}, &ref); status != http.StatusAccepted || ref.Approval == nil {
		t.Fatalf("submit: %d %s", status, code)
	}
	// Reading the key uses the grant up before the approval.
	if got := b.reveal(f.o[len("/orgs/"):], id); got != "v1" {
		t.Fatalf("bob reads %q", got)
	}
	var req approvalRequest
	a.must("POST", o+"/approval-requests/"+strconv.Itoa(ref.Approval.Number)+"/approve", nil, &req)
	if req.Status != "failed" || req.Decision == nil || req.Decision.Failure != "single_use_spent" {
		t.Fatalf("approved request = %+v %+v", req.Status, req.Decision)
	}
}
