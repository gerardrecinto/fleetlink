package auth

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func mustSignAud(t *testing.T, i *Issuer, aud string) string {
	tk := jwt.NewWithClaims(jwt.SigningMethodRS256, Claims{RegisteredClaims: jwt.RegisteredClaims{
		Subject: "N1", Audience: jwt.ClaimStrings{aud}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	}})
	tk.Header["kid"] = i.kid
	s, err := tk.SignedString(i.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
