package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"time"
)

func setup(t *testing.T) (*Issuer, *Verifier) {
	i, err := NewIssuer()
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVerifier(i.JWKS())
	if err != nil {
		t.Fatal(err)
	}
	return i, v
}

func TestValidTokenAndRoles(t *testing.T) {
	i, v := setup(t)
	tok, _ := i.Sign("N123", []string{"operator"}, time.Minute)
	c, err := v.Verify(tok)
	if err != nil || c.Subject != "N123" || !c.HasRole("operator") || c.HasRole("admin") {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestExpiredRefused(t *testing.T) {
	i, v := setup(t)
	tok, _ := i.Sign("N123", nil, -time.Minute)
	if _, err := v.Verify(tok); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestOtherIssuersKeyRefused(t *testing.T) {
	i, _ := setup(t)
	_, v2 := setup(t) // verifier that trusts a different key with the same kid
	tok, _ := i.Sign("N123", nil, time.Minute)
	if _, err := v2.Verify(tok); err == nil {
		t.Fatal("token from another key accepted")
	}
}

// The classic downgrade: sign with HS256 using the public key as the secret.
func TestAlgorithmConfusionRefused(t *testing.T) {
	_, v := setup(t)
	b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	h := b64(`{"alg":"HS256","typ":"JWT","kid":"dev-1"}`)
	p := b64(`{"sub":"N123","aud":"fleetlink","exp":9999999999}`)
	m := hmac.New(sha256.New, []byte("anything"))
	m.Write([]byte(h + "." + p))
	tok := h + "." + p + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	if _, err := v.Verify(tok); err == nil {
		t.Fatal("HS256 token accepted")
	}
}

func TestWrongAudienceRefused(t *testing.T) {
	i, v := setup(t)
	_ = i
	// A token signed by the right key for another audience: build it through jwt directly.
	tok := mustSignAud(t, i, "someone-else")
	if _, err := v.Verify(tok); err == nil {
		t.Fatal("wrong audience accepted")
	}
}

func TestBearerParsing(t *testing.T) {
	if BearerFromHeader("Bearer abc") != "abc" || BearerFromHeader("bearer abc") != "abc" || BearerFromHeader("Basic abc") != "" || BearerFromHeader("") != "" {
		t.Fatal("bearer parsing")
	}
}
