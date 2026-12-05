package jwks

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVerifierRefreshesValidMethodsWithJWKS(t *testing.T) {
	t.Parallel()

	rsaPrivateKey, err := rsa.GenerateKey(rand.Reader, 3072)
	require.NoError(t, err)
	_, edPrivateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	const (
		rsaKeyID = "rsa-key"
		edKeyID  = "ed-key"
	)

	var keySet atomic.Value
	keySet.Store(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
		Key:       &rsaPrivateKey.PublicKey,
		KeyID:     rsaKeyID,
		Algorithm: jwt.SigningMethodRS256.Alg(),
		Use:       "sig",
	}}})

	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	mux.HandleFunc(defaultJWKSPath, func(w http.ResponseWriter, _ *http.Request) {
		if encodeErr := json.NewEncoder(w).Encode(keySet.Load().(jose.JSONWebKeySet)); encodeErr != nil {
			t.Errorf("encode JWKS: %v", encodeErr)
		}
	})

	verifier, err := NewVerifierFromIssuerJWKS(t.Context(), Config{
		Issuer: Issuer{
			URL:                 server.URL,
			Audiences:           []string{testAudience},
			AudienceMatchPolicy: AudienceMatchAny,
		},
		CacheDuration: 10 * time.Millisecond,
	}, server.Client())
	require.NoError(t, err)

	rsaToken := signedTestToken(t, jwt.SigningMethodRS256, rsaPrivateKey, rsaKeyID, server.URL)
	_, err = verifier.Verify(t.Context(), rsaToken)
	require.NoError(t, err)

	keySet.Store(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
		Key:       edPrivateKey.Public().(ed25519.PublicKey),
		KeyID:     edKeyID,
		Algorithm: jwt.SigningMethodEdDSA.Alg(),
		Use:       "sig",
	}}})
	edToken := signedTestToken(t, jwt.SigningMethodEdDSA, edPrivateKey, edKeyID, server.URL)

	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		_, verifyErr := verifier.Verify(t.Context(), edToken)
		assert.NoError(collect, verifyErr)
	}, time.Second, 10*time.Millisecond)
}

const testAudience = "test-audience"

type testKey struct {
	id      string
	method  jwt.SigningMethod
	private any
	public  any
}

func newRSATestKey(t *testing.T, id string, method jwt.SigningMethod, bits int) testKey {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, bits)
	require.NoError(t, err)

	return testKey{id: id, method: method, private: key, public: &key.PublicKey}
}

func newECDSATestKey(t *testing.T, id string, method jwt.SigningMethod, curve elliptic.Curve) testKey {
	t.Helper()

	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	require.NoError(t, err)

	return testKey{id: id, method: method, private: key, public: &key.PublicKey}
}

func newEdDSATestKey(t *testing.T, id string) testKey {
	t.Helper()

	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	return testKey{id: id, method: jwt.SigningMethodEdDSA, private: private, public: public}
}

func newTestKeyFor(t *testing.T, id string, method jwt.SigningMethod, rsaBits int) testKey {
	t.Helper()

	switch method {
	case jwt.SigningMethodES256:
		return newECDSATestKey(t, id, method, elliptic.P256())
	case jwt.SigningMethodES384:
		return newECDSATestKey(t, id, method, elliptic.P384())
	case jwt.SigningMethodES512:
		return newECDSATestKey(t, id, method, elliptic.P521())
	case jwt.SigningMethodEdDSA:
		return newEdDSATestKey(t, id)
	default:
		return newRSATestKey(t, id, method, rsaBits)
	}
}

func newStaticJWKSServer(t *testing.T, keys ...testKey) *httptest.Server {
	t.Helper()

	keySet := jose.JSONWebKeySet{}
	for _, key := range keys {
		keySet.Keys = append(keySet.Keys, jose.JSONWebKey{Key: key.public, KeyID: key.id, Algorithm: key.method.Alg(), Use: "sig"})
	}

	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	mux.HandleFunc(defaultJWKSPath, func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(keySet); err != nil {
			t.Errorf("encode JWKS: %v", err)
		}
	})

	return server
}

func newTestVerifier(t *testing.T, server *httptest.Server, strict bool) (*Verifier, error) {
	t.Helper()

	return NewVerifierFromIssuerJWKS(t.Context(), Config{
		Issuer: Issuer{
			URL:                 server.URL,
			Audiences:           []string{testAudience},
			AudienceMatchPolicy: AudienceMatchAny,
		},
		StrictAlgorithms: strict,
	}, server.Client())
}

func TestVerifierRejectsJWKSWithOnlyShortRSAKeys(t *testing.T) {
	t.Parallel()

	server := newStaticJWKSServer(t, newRSATestKey(t, "rsa-2048", jwt.SigningMethodRS256, 2048))

	_, err := newTestVerifier(t, server, false)
	require.ErrorContains(t, err, "2048 bits, below the 3072-bit minimum")
}

func TestVerifierRejectsShortRSAKeyPublishedWithPrivateParameters(t *testing.T) {
	t.Parallel()

	key := newRSATestKey(t, "rsa-2048", jwt.SigningMethodRS256, 2048)
	key.public = key.private
	server := newStaticJWKSServer(t, key)

	_, err := newTestVerifier(t, server, false)
	require.ErrorContains(t, err, "2048 bits, below the 3072-bit minimum")
}

func TestVerifierRejectsTokensFromShortRSAKeyInMixedJWKS(t *testing.T) {
	t.Parallel()

	weak := newRSATestKey(t, "rsa-2048", jwt.SigningMethodRS256, 2048)
	strong := newRSATestKey(t, "rsa-3072", jwt.SigningMethodRS256, 3072)
	server := newStaticJWKSServer(t, weak, strong)

	verifier, err := newTestVerifier(t, server, false)
	require.NoError(t, err)

	_, err = verifier.Verify(t.Context(), signedTestToken(t, strong.method, strong.private, strong.id, server.URL))
	require.NoError(t, err)

	_, err = verifier.Verify(t.Context(), signedTestToken(t, weak.method, weak.private, weak.id, server.URL))
	require.ErrorContains(t, err, "below the 3072-bit minimum")
}

func TestVerifierAlgorithmPolicy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		method        jwt.SigningMethod
		rsaBits       int
		allowedStrict bool
	}{
		{jwt.SigningMethodRS256, 3072, true},
		{jwt.SigningMethodPS384, 3072, true},
		{jwt.SigningMethodES384, 0, true},
		{jwt.SigningMethodES512, 0, true},
		{jwt.SigningMethodES256, 0, false},
		{jwt.SigningMethodEdDSA, 0, false},
	}

	for _, tt := range tests {
		t.Run(tt.method.Alg(), func(t *testing.T) {
			t.Parallel()

			key := newTestKeyFor(t, "k", tt.method, tt.rsaBits)
			server := newStaticJWKSServer(t, key)
			token := signedTestToken(t, key.method, key.private, key.id, server.URL)

			lenient, err := newTestVerifier(t, server, false)
			require.NoError(t, err)
			_, err = lenient.Verify(t.Context(), token)
			require.NoError(t, err)

			strict, err := newTestVerifier(t, server, true)
			if !tt.allowedStrict {
				require.ErrorContains(t, err, "is not allowed")

				return
			}
			require.NoError(t, err)
			_, err = strict.Verify(t.Context(), token)
			require.NoError(t, err)
		})
	}
}

func TestStrictVerifierRejectsES256TokenInMixedJWKS(t *testing.T) {
	t.Parallel()

	p256 := newECDSATestKey(t, "p256", jwt.SigningMethodES256, elliptic.P256())
	p384 := newECDSATestKey(t, "p384", jwt.SigningMethodES384, elliptic.P384())
	ed := newEdDSATestKey(t, "ed")
	server := newStaticJWKSServer(t, p256, p384, ed)

	verifier, err := newTestVerifier(t, server, true)
	require.NoError(t, err)

	_, err = verifier.Verify(t.Context(), signedTestToken(t, p384.method, p384.private, p384.id, server.URL))
	require.NoError(t, err)

	for _, key := range []testKey{p256, ed} {
		_, err = verifier.Verify(t.Context(), signedTestToken(t, key.method, key.private, key.id, server.URL))
		require.Error(t, err, key.method.Alg())
	}
}

func signedTestToken(t *testing.T, method jwt.SigningMethod, privateKey any, keyID, issuer string) string {
	t.Helper()

	token := jwt.NewWithClaims(method, jwt.MapClaims{
		"iss": issuer,
		"aud": testAudience,
		"exp": time.Now().Add(time.Minute).Unix(),
	})
	token.Header["kid"] = keyID
	signed, err := token.SignedString(privateKey)
	require.NoError(t, err)

	return signed
}
