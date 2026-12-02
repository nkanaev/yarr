package server

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
	"time"
)

// #316: an unpinned verifier warns once, on the first token it accepts,
// naming the host to pin; a pinned one says nothing.
func TestOutpostUnpinnedWarnsOnce(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	key := newTestKey(t, "k1")
	jwks := newFakeJWKS(t, key)
	token := sign(t, key, nil, claimsFor("yarr.tail.ts.net", now))

	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	v := NewOutpostVerifier(testIssuer, jwks.srv.URL, "")
	v.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if _, err := v.Verify(identityRequest("yarr.tail.ts.net", token)); err != nil {
			t.Fatalf("verify: %v", err)
		}
	}
	if got := strings.Count(buf.String(), "YARR_OUTPOST_HOSTS is unset"); got != 1 {
		t.Fatalf("warned %d times, want once: %s", got, buf.String())
	}
	if !strings.Contains(buf.String(), "YARR_OUTPOST_HOSTS=yarr.tail.ts.net") {
		t.Errorf("warning doesn't name the host to pin: %s", buf.String())
	}

	buf.Reset()
	pinned := NewOutpostVerifier(testIssuer, jwks.srv.URL, "yarr.tail.ts.net")
	pinned.now = func() time.Time { return now }
	if _, err := pinned.Verify(identityRequest("yarr.tail.ts.net", token)); err != nil {
		t.Fatalf("pinned verify: %v", err)
	}
	if strings.Contains(buf.String(), "YARR_OUTPOST_HOSTS") {
		t.Errorf("pinned verifier warned: %s", buf.String())
	}
}
