// SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

//go:build !js

package webrtc

import (
	"crypto/tls"
	"testing"

	"github.com/pion/dtls/v4/pkg/crypto/signaturehash"
	"github.com/stretchr/testify/assert"
)

// An unset SetDTLSSignatureSchemes must leave the DTLS options untouched, so that the handshake
// stays byte for byte what pion/dtls does on its own.
func TestDTLSSignatureSchemesDefaultOff(t *testing.T) {
	defaults := (&DTLSTransport{api: NewAPI()}).dtlsSharedOptions(tls.Certificate{})

	settingEngine := SettingEngine{}
	settingEngine.SetDTLSSignatureSchemes(signaturehash.SchemeMLDSA87, tls.ECDSAWithP256AndSHA256)
	optedIn := (&DTLSTransport{api: NewAPI(WithSettingEngine(settingEngine))}).dtlsSharedOptions(tls.Certificate{})

	assert.Len(t, optedIn, len(defaults)+1, "opting in adds exactly the signature scheme option")
}
