// Package auth issues and checks the JWTs the services use: RS256, a key id, audience
// and expiry checked, roles in a claim. The issuer here is a development stand-in for an
// OIDC provider; the verifier only needs the public keys, so it works the same against a
// real provider's JWKS.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const Audience = "fleetlink"

type Claims struct {
	Roles []string `json:"roles,omitempty"`
	jwt.RegisteredClaims
}

func (c *Claims) HasRole(r string) bool {
	for _, x := range c.Roles {
		if x == r {
			return true
		}
	}
	return false
}

type Issuer struct {
	kid string
	key *rsa.PrivateKey
}

func NewIssuer() (*Issuer, error) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return &Issuer{kid: "dev-1", key: k}, nil
}

func (i *Issuer) Sign(sub string, roles []string, ttl time.Duration) (string, error) {
	now := time.Now()
	t := jwt.NewWithClaims(jwt.SigningMethodRS256, Claims{Roles: roles, RegisteredClaims: jwt.RegisteredClaims{
		Subject: sub, Issuer: "fleetlink-dev", Audience: jwt.ClaimStrings{Audience},
		IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
	}})
	t.Header["kid"] = i.kid
	return t.SignedString(i.key)
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// JWKS is the public key set, the same document an OIDC provider serves.
func (i *Issuer) JWKS() []byte {
	e := big.NewInt(int64(i.key.E)).Bytes()
	b, _ := json.Marshal(map[string][]jwk{"keys": {{
		Kty: "RSA", Kid: i.kid, Alg: "RS256", Use: "sig",
		N: base64.RawURLEncoding.EncodeToString(i.key.N.Bytes()), E: base64.RawURLEncoding.EncodeToString(e),
	}}})
	return b
}

type Verifier struct{ keys map[string]*rsa.PublicKey }

func NewVerifier(jwks []byte) (*Verifier, error) {
	var set struct{ Keys []jwk }
	if err := json.Unmarshal(jwks, &set); err != nil {
		return nil, err
	}
	v := &Verifier{keys: map[string]*rsa.PublicKey{}}
	for _, k := range set.Keys {
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || k.Kty != "RSA" {
			return nil, errors.New("bad jwk")
		}
		v.keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return v, nil
}

// Verify checks signature, algorithm (RS256 only, so an HS256 token signed with the
// public key is refused), audience and expiry.
func (v *Verifier) Verify(token string) (*Claims, error) {
	c := &Claims{}
	_, err := jwt.ParseWithClaims(token, c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		k, ok := v.keys[kid]
		if !ok {
			return nil, fmt.Errorf("unknown key id %q", kid)
		}
		return k, nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithAudience(Audience), jwt.WithExpirationRequired())
	if err != nil {
		return nil, err
	}
	return c, nil
}

type ctxKey struct{}

// Subject returns the authenticated caller put there by the gRPC interceptor.
func Subject(ctx context.Context) (string, bool) { s, ok := ctx.Value(ctxKey{}).(string); return s, ok }

func BearerFromHeader(h string) string {
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return h[7:]
	}
	return ""
}

type wrapped struct {
	grpc.ServerStream
	ctx context.Context
}

func (w wrapped) Context() context.Context { return w.ctx }

// StreamInterceptor requires a valid bearer token in the "authorization" metadata.
func (v *Verifier) StreamInterceptor() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, h grpc.StreamHandler) error {
		md, _ := metadata.FromIncomingContext(ss.Context())
		vals := md.Get("authorization")
		if len(vals) == 0 {
			return status.Error(codes.Unauthenticated, "missing token")
		}
		c, err := v.Verify(BearerFromHeader(vals[0]))
		if err != nil {
			return status.Error(codes.Unauthenticated, "invalid token")
		}
		return h(srv, wrapped{ss, context.WithValue(ss.Context(), ctxKey{}, c.Subject)})
	}
}
