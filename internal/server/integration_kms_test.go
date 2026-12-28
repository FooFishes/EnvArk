package server

// End-to-end test of KMS keys and remote signing against real PostgreSQL and
// Redis. It skips without ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	stdcrypto "crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"slices"
	"testing"
)

type kmsKey struct {
	Project    string  `json:"project"`
	Name       string  `json:"name"`
	Purpose    string  `json:"purpose"`
	Algorithm  string  `json:"algorithm"`
	LastUsedAt *string `json:"last_used_at"`
	Can        struct {
		Sign, Crypt, Manage bool
	} `json:"can"`
	PublicKey string `json:"public_key"`
	Usage     []struct {
		Operation string `json:"operation"`
		Digest    string `json:"digest"`
		Actor     string `json:"actor"`
		ActorType string `json:"actor_type"`
	} `json:"usage"`
}

func (c *client) kmsKeys(o string, projects ...string) []string {
	c.t.Helper()
	path := o + "/kms/keys"
	for i, p := range projects {
		sep := "&"
		if i == 0 {
			sep = "?"
		}
		path += sep + "project=" + p
	}
	var out struct {
		Keys []kmsKey `json:"keys"`
	}
	c.must("GET", path, nil, &out)
	names := make([]string, len(out.Keys))
	for i, k := range out.Keys {
		names[i] = k.Project + "/" + k.Name
	}
	return names
}

func TestIntegrationKMS(t *testing.T) {
	t.Parallel()
	f := newCLIFixture(t)
	a, o := f.alice, f.o
	keys := o + "/projects/payment-api/kms/keys"
	sum := sha256.Sum256([]byte("app-release.apk"))
	digest := hex.EncodeToString(sum[:])

	// alice created payment-api, so she manages its KMS keys.
	for _, k := range []map[string]string{
		{"name": "android-release", "algorithm": "rsa-2048"},
		{"name": "cosign", "algorithm": "ecdsa-p256"},
		{"name": "data", "algorithm": "aes-256-gcm"},
	} {
		var created kmsKey
		a.must("POST", keys, k, &created)
		if created.Name != k["name"] || !created.Can.Sign || !created.Can.Manage {
			t.Fatalf("created %+v", created)
		}
	}
	a.must("POST", o+"/projects/shared/kms/keys", map[string]string{"name": "shared-sign", "algorithm": "ecdsa-p384"}, nil)
	a.expect(http.StatusConflict, "name_taken", "POST", keys, map[string]string{"name": "cosign", "algorithm": "ecdsa-p256"})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.name", "invalid_key_name", "POST", keys, map[string]string{"name": "Bad Name", "algorithm": "ecdsa-p256"})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.algorithm", "invalid_algorithm", "POST", keys, map[string]string{"name": "x", "algorithm": "ed25519"})

	if got := a.kmsKeys(o); !slices.Equal(got, []string{"payment-api/android-release", "payment-api/cosign", "payment-api/data", "shared/shared-sign"}) {
		t.Fatalf("all keys %v", got)
	}
	if got := a.kmsKeys(o, "shared"); !slices.Equal(got, []string{"shared/shared-sign"}) {
		t.Fatalf("shared keys %v", got)
	}

	// Signing, verifying, and the wrong purpose.
	var sig struct {
		Signature string `json:"signature"`
		Algorithm string `json:"algorithm"`
		Scheme    string `json:"scheme"`
	}
	a.must("POST", keys+"/cosign/sign", map[string]string{"digest": "sha256:" + digest}, &sig)
	var detail kmsKey
	a.must("GET", keys+"/cosign", nil, &detail)
	block, _ := pem.Decode([]byte(detail.PublicKey))
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.StdEncoding.DecodeString(sig.Signature)
	if !ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), sum[:], raw) {
		t.Fatal("the cosign signature does not verify with the public key")
	}
	var valid struct {
		Valid bool `json:"valid"`
	}
	a.must("POST", keys+"/cosign/verify", map[string]string{"digest": digest, "signature": sig.Signature}, &valid)
	if !valid.Valid {
		t.Fatal("verify says invalid")
	}
	other := sha256.Sum256([]byte("tampered"))
	a.must("POST", keys+"/cosign/verify", map[string]string{"digest": hex.EncodeToString(other[:]), "signature": sig.Signature}, &valid)
	if valid.Valid {
		t.Fatal("verify accepts another digest")
	}
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.digest", "invalid_digest", "POST", keys+"/cosign/sign", map[string]string{"digest": "abc"})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.scheme", "invalid_scheme", "POST", keys+"/cosign/sign", map[string]string{"digest": digest, "scheme": "pss"})
	a.expect(http.StatusConflict, "key_purpose_mismatch", "POST", keys+"/data/sign", map[string]string{"digest": digest})

	// Encrypting and decrypting with a context.
	var ct struct {
		Ciphertext string `json:"ciphertext"`
	}
	a.must("POST", keys+"/data/encrypt", map[string]string{"plaintext": base64.StdEncoding.EncodeToString([]byte("hunter2")), "context": "orders"}, &ct)
	var pt struct {
		Plaintext string `json:"plaintext"`
	}
	a.must("POST", keys+"/data/decrypt", map[string]string{"ciphertext": ct.Ciphertext, "context": "orders"}, &pt)
	if got, _ := base64.StdEncoding.DecodeString(pt.Plaintext); string(got) != "hunter2" {
		t.Fatalf("decrypted %q", got)
	}
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.ciphertext", "invalid_ciphertext", "POST", keys+"/data/decrypt", map[string]string{"ciphertext": ct.Ciphertext, "context": "other"})

	// bob has no KMS policy: he sees no key, and his attempt is audited.
	if got := f.bob.kmsKeys(o); len(got) != 0 {
		t.Fatalf("bob sees %v", got)
	}
	f.bob.expect(http.StatusNotFound, "not_found", "GET", keys+"/cosign", nil)
	f.bob.expect(http.StatusNotFound, "not_found", "POST", keys+"/cosign/sign", map[string]string{"digest": digest})
	f.bob.expect(http.StatusForbidden, "forbidden", "POST", keys, map[string]string{"name": "mine", "algorithm": "ecdsa-p256"})

	// Granted signing on cosign, bob sees and signs with it, but cannot delete it.
	f.grant("user", f.bobID, "kms:cosign", "sign")
	if got := f.bob.kmsKeys(o); !slices.Equal(got, []string{"payment-api/cosign"}) {
		t.Fatalf("bob sees %v", got)
	}
	f.bob.must("POST", keys+"/cosign/sign", map[string]string{"digest": digest}, nil)
	f.bob.expect(http.StatusForbidden, "forbidden", "DELETE", keys+"/cosign", nil)
	f.bob.expect(http.StatusNotFound, "not_found", "POST", keys+"/android-release/sign", map[string]string{"digest": digest})

	// Policies on KMS keys: the key must exist, machines may not manage keys.
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.scope", "kms_key_not_found", "POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": f.bobID, "project": "payment-api", "scope": "kms:nope", "actions": []string{"sign"},
	})
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.actions[0]", "invalid_action", "POST", o+"/policies", map[string]any{
		"subject_type": "user", "subject_id": f.bobID, "project": "payment-api", "scope": "kms:cosign", "actions": []string{"read"},
	})

	// A CI pipeline signs the release with an AppRole, PSS and PKCS #1 v1.5.
	token := f.approle("release-ci")
	var roles struct {
		AppRoles []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"approles"`
	}
	a.must("GET", o+"/machines", nil, &roles)
	ci := roles.AppRoles[slices.IndexFunc(roles.AppRoles, func(r struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}) bool {
		return r.Name == "release-ci"
	})].ID
	a.expectField(http.StatusUnprocessableEntity, "validation_failed", "body.actions[1]", "machine_cannot_manage", "POST", o+"/policies", map[string]any{
		"subject_type": "machine", "subject_id": ci, "project": "payment-api", "scope": "kms:android-release", "actions": []string{"sign", "manage"},
	})
	f.grant("machine", ci, "kms:android-release", "sign")
	machine := machineClient(t, f.srv, token)
	var release kmsKey
	machine.must("GET", keys+"/android-release", nil, &release)
	if release.Can.Manage || !release.Can.Sign {
		t.Fatalf("machine can %+v", release.Can)
	}
	block, _ = pem.Decode([]byte(release.PublicKey))
	rsaPub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, scheme := range []string{"", "pss"} {
		body := map[string]string{"digest": digest}
		if scheme != "" {
			body["scheme"] = scheme
		}
		machine.must("POST", keys+"/android-release/sign", body, &sig)
		raw, _ := base64.StdEncoding.DecodeString(sig.Signature)
		var err error
		if scheme == "pss" {
			err = rsa.VerifyPSS(rsaPub.(*rsa.PublicKey), stdcrypto.SHA256, sum[:], raw, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
		} else {
			err = rsa.VerifyPKCS1v15(rsaPub.(*rsa.PublicKey), stdcrypto.SHA256, sum[:], raw)
		}
		if err != nil {
			t.Fatalf("%q signature: %v", scheme, err)
		}
	}
	machine.expect(http.StatusForbidden, "machine_not_allowed", "POST", keys, map[string]string{"name": "ci-made", "algorithm": "ecdsa-p256"})

	// The key page lists each signature with its digest and caller.
	a.must("GET", keys+"/android-release", nil, &detail)
	if len(detail.Usage) != 2 || detail.Usage[0].Digest != digest || detail.Usage[0].Actor != "release-ci" || detail.Usage[0].ActorType != "machine" || detail.LastUsedAt == nil {
		t.Fatalf("usage %+v", detail.Usage)
	}
	var events struct {
		Events []struct {
			Action string `json:"action"`
			Result string `json:"result"`
			Actor  string `json:"actor"`
		} `json:"events"`
	}
	a.must("GET", o+"/audit?action=kms.sign", nil, &events)
	var denied, machineSigns int
	for _, e := range events.Events {
		if e.Result == "denied" && e.Actor == "bob" {
			denied++
		}
		if e.Result == "success" && e.Actor == "release-ci" {
			machineSigns++
		}
	}
	if denied != 2 || machineSigns != 2 {
		t.Fatalf("audit: %d denied by bob, %d signed by the pipeline; %+v", denied, machineSigns, events.Events)
	}

	// Deleting a key removes the grants made on it alone.
	a.must("DELETE", keys+"/cosign", nil, nil)
	var policies struct {
		Policies []struct {
			Scope string `json:"scope"`
		} `json:"policies"`
	}
	a.must("GET", o+"/policies", nil, &policies)
	for _, p := range policies.Policies {
		if p.Scope == "kms:cosign" {
			t.Fatal("the grant on the deleted key is left behind")
		}
	}
	if got := f.bob.kmsKeys(o); len(got) != 0 {
		t.Fatalf("bob still sees %v", got)
	}
}
