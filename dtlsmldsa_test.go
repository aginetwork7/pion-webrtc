// SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

//go:build !js && go1.27

package webrtc

import (
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"

	"github.com/pion/dtls/v4/pkg/crypto/signaturehash"
	"github.com/pion/dtls/v4/pkg/protocol"
	"github.com/pion/transport/v5/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mldsa87Certificate returns a self-signed ML-DSA-87 certificate. NewCertificate only knows RSA
// and ECDSA keys, so the x509 certificate is built here and handed over through CertificateFromX509,
// the way a caller supplies its own certificate.
func mldsa87Certificate(t *testing.T) Certificate {
	t.Helper()

	key, err := mldsa.GenerateKey(mldsa.MLDSA87())
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "pion-mldsa87"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
			x509.ExtKeyUsageClientAuth,
		},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	return CertificateFromX509(key, leaf)
}

// mldsa87API returns an API that offers and accepts ML-DSA-87 over DTLS 1.3.
func mldsa87API(enabled bool) *API {
	settingEngine := SettingEngine{}
	settingEngine.SetDTLSMinVersion(protocol.Version1_3)
	if enabled {
		settingEngine.SetDTLSSignatureSchemes(signaturehash.SchemeMLDSA87, tls.ECDSAWithP256AndSHA256)
	}

	return NewAPI(WithSettingEngine(settingEngine))
}

func mldsa87Pair(t *testing.T, enabled bool) (*PeerConnection, *PeerConnection) {
	t.Helper()

	offerer, err := mldsa87API(enabled).NewPeerConnection(Configuration{
		Certificates: []Certificate{mldsa87Certificate(t)},
	})
	require.NoError(t, err)
	answerer, err := mldsa87API(enabled).NewPeerConnection(Configuration{
		Certificates: []Certificate{mldsa87Certificate(t)},
	})
	require.NoError(t, err)

	return offerer, answerer
}

// TestMLDSA87PeerConnection connects two pion peers that both present an ML-DSA-87 certificate.
// pion/dtls refuses an ML-DSA private key unless 0x0906 was passed to WithSignatureSchemes, so a
// completed handshake proves SetDTLSSignatureSchemes reached the DTLS configuration.
func TestMLDSA87PeerConnection(t *testing.T) {
	defer test.CheckRoutines(t)()
	defer test.TimeOut(time.Second * 30).Stop()

	offerer, answerer := mldsa87Pair(t, true)

	connected := untilConnectionState(PeerConnectionStateConnected, offerer, answerer)
	require.NoError(t, signalPair(offerer, answerer))
	<-connected

	for _, peer := range []*PeerConnection{offerer, answerer} {
		state, ok := peer.dtlsTransport.dtlsConn.ConnectionState()
		require.True(t, ok)
		assert.Equal(t, protocol.Version1_3, state.NegotiatedVersion(), "ML-DSA-87 is DTLS 1.3 only")
	}

	closePairNow(t, offerer, answerer)
}

// Without the opt-in the ML-DSA-87 certificate is refused by pion/dtls, exactly as on upstream,
// while the generated ECDSA certificate keeps connecting over the same settings.
func TestMLDSA87PeerConnectionDefaultOff(t *testing.T) {
	defer test.CheckRoutines(t)()
	defer test.TimeOut(time.Second * 30).Stop()

	t.Run("ECDSA connects", func(t *testing.T) {
		offerer, err := mldsa87API(false).NewPeerConnection(Configuration{})
		require.NoError(t, err)
		answerer, err := mldsa87API(false).NewPeerConnection(Configuration{})
		require.NoError(t, err)

		connected := untilConnectionState(PeerConnectionStateConnected, offerer, answerer)
		require.NoError(t, signalPair(offerer, answerer))
		<-connected

		closePairNow(t, offerer, answerer)
	})

	t.Run("ML-DSA-87 refused", func(t *testing.T) {
		offerer, answerer := mldsa87Pair(t, false)

		failed := untilConnectionState(PeerConnectionStateFailed, offerer, answerer)
		require.NoError(t, signalPair(offerer, answerer))
		<-failed

		closePairNow(t, offerer, answerer)
	})
}
