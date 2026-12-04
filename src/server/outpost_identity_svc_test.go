package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nkanaev/yarr/src/storage"
)

// The gateway signs every service's tokens with the same keys, so the guard
// tells yarr's from a sibling's by svc alone; the Host a request names is the
// caller's choice and carries no weight.
func TestOutpostIdentityGuardService(t *testing.T) {
	now := time.Now()
	key := newTestKey(t, "k1")
	jwks := newFakeJWKS(t, key)
	db, err := storage.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(db, "127.0.0.1:8000")
	s.OutpostGateway = true
	s.OutpostVerifier = NewOutpostVerifier(testIssuer, jwks.srv.URL, testService, "")
	h := s.handler()
	do := func(host string, claims map[string]interface{}) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, identityRequest(host, sign(t, key, nil, claims)))
		return rec.Code
	}

	wrong := claimsFor("yarr.tail.ts.net", now)
	wrong["svc"] = "plumbline"
	if code := do("yarr.tail.ts.net", wrong); code != http.StatusUnauthorized {
		t.Errorf("token for another service: got %d, want 401", code)
	}

	none := claimsFor("yarr.tail.ts.net", now)
	delete(none, "svc")
	if code := do("yarr.tail.ts.net", none); code != http.StatusUnauthorized {
		t.Errorf("token with no svc: got %d, want 401", code)
	}

	for _, host := range []string{"yarr.tail.ts.net", "yarr-1.tail.ts.net", "127.0.0.1:7070", "plumbline.tail.ts.net"} {
		if code := do(host, claimsFor("yarr.tail.ts.net", now)); code != http.StatusOK {
			t.Errorf("yarr's token at Host %s: got %d, want 200", host, code)
		}
	}
}

// A verifier that was never told its service name accepts nothing.
func TestOutpostVerifierNoService(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	key := newTestKey(t, "k1")
	jwks := newFakeJWKS(t, key)
	v := NewOutpostVerifier(testIssuer, jwks.srv.URL, "", "")
	v.now = func() time.Time { return now }
	for _, svc := range []interface{}{nil, ""} {
		c := claimsFor("yarr.tail.ts.net", now)
		if svc == nil {
			delete(c, "svc")
		} else {
			c["svc"] = svc
		}
		if _, err := v.Verify(identityRequest("yarr.tail.ts.net", sign(t, key, nil, c))); err == nil {
			t.Errorf("svc %v accepted by a verifier with no service", svc)
		}
	}
}
