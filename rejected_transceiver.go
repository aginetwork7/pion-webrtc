// SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

//go:build !js

package webrtc

import (
	"github.com/pion/sdp/v3"
)

// Removal of rejected transceivers (aginetwork7 fork).
//
// A remote offer that rejects an m-section (port 0, as libwebrtc does for a stopped
// transceiver) stops the local transceiver of that m-section, and once the answer is
// applied the stopped transceivers of the rejected m-sections are removed from the
// PeerConnection (W3C webrtc-pc, "set the session description": stopped transceivers are
// removed). Without it a long-lived PeerConnection whose remote side keeps adding and
// stopping tracks keeps every transceiver, with its sender, receiver and interceptors,
// until it is closed.
//
// A rejected m-section whose transceiver is gone stays rejected in later offers and
// answers, so a remote description that still carries it (it is not recycled yet)
// negotiates as before.

// isRejectedMediaSection tells whether media is a rejected m-section: port 0 without
// a=bundle-only (RFC 9143 Section 7.1.3: a zero port with bundle-only is not a rejection).
func isRejectedMediaSection(media *sdp.MediaDescription) bool {
	if media.MediaName.Port.Value != 0 {
		return false
	}
	_, bundleOnly := media.Attribute("bundle-only")

	return !bundleOnly
}

// rejectedMediaSection is the m-section generated for a rejected remote m-section whose
// transceiver was removed: rejected, with a transceiver of its kind that stands in for it.
func (pc *PeerConnection) rejectedMediaSection(mid string, kind RTPCodecType) mediaSection {
	placeholder := &RTPTransceiver{kind: kind, api: pc.api}
	placeholder.stopped.Store(true)
	placeholder.setDirection(RTPTransceiverDirectionInactive)

	return mediaSection{id: mid, transceivers: []*RTPTransceiver{placeholder}, rejected: true}
}

// removeRejectedTransceivers removes the stopped transceivers whose m-sections answer
// rejects. A transceiver that is not stopped stays: one rejected for lack of a common
// codec, say, is still the caller's to stop or reuse.
func (pc *PeerConnection) removeRejectedTransceivers(answer *sdp.SessionDescription) {
	rejected := make(map[string]struct{})
	for _, media := range answer.MediaDescriptions {
		if media.MediaName.Media == mediaSectionApplication || !isRejectedMediaSection(media) {
			continue
		}
		if mid := getMidValue(media); mid != "" {
			rejected[mid] = struct{}{}
		}
	}
	if len(rejected) == 0 {
		return
	}

	pc.mu.Lock()
	defer pc.mu.Unlock()

	kept := make([]*RTPTransceiver, 0, len(pc.rtpTransceivers))
	for _, transceiver := range pc.rtpTransceivers {
		if _, ok := rejected[transceiver.Mid()]; ok && transceiver.stopped.Load() {
			continue
		}
		kept = append(kept, transceiver)
	}
	pc.rtpTransceivers = kept
}
