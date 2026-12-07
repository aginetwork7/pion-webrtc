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
// It must agree with the rejectedMIDs check of SetLocalDescription, which decides the
// senders to start on the same answer; that check is upstream code and is left as it is.
func isRejectedMediaSection(media *sdp.MediaDescription) bool {
	if media.MediaName.Port.Value != 0 {
		return false
	}
	_, bundleOnly := media.Attribute("bundle-only")

	return !bundleOnly
}

// newRejectedMediaSection creates the m-section generated for a rejected remote m-section
// whose transceiver was removed: rejected, with a new stopped transceiver of its kind that
// stands in for it.
func (pc *PeerConnection) newRejectedMediaSection(mid string, kind RTPCodecType) mediaSection {
	placeholder := &RTPTransceiver{kind: kind, api: pc.api}
	placeholder.stopped.Store(true)
	placeholder.setDirection(RTPTransceiverDirectionInactive)

	return mediaSection{id: mid, transceivers: []*RTPTransceiver{placeholder}, rejected: true}
}

// removeRejectedTransceivers removes the stopped transceivers whose m-sections the
// answer rejects. A transceiver that is not stopped stays: one rejected for lack of a
// common codec, say, is still the caller's to stop or reuse.
func (pc *PeerConnection) removeRejectedTransceivers(answer *sdp.SessionDescription) {
	rejected := rejectedMids(answer)
	if len(rejected) == 0 {
		return
	}

	pc.mu.Lock()
	kept := make([]*RTPTransceiver, 0, len(pc.rtpTransceivers))
	var removed []*RTPTransceiver
	for _, transceiver := range pc.rtpTransceivers {
		if _, ok := rejected[transceiver.Mid()]; ok && transceiver.stopped.Load() {
			removed = append(removed, transceiver)

			continue
		}
		kept = append(kept, transceiver)
	}
	pc.rtpTransceivers = kept
	pc.mu.Unlock()

	// Stop sets stopped before it stops the sender and then the receiver, and returns
	// early if the sender fails to stop. Close no longer reaches a removed transceiver,
	// so its receiver is stopped here; stopping a stopped receiver does nothing.
	for _, transceiver := range removed {
		if receiver := transceiver.Receiver(); receiver != nil {
			if err := receiver.Stop(); err != nil {
				pc.log.Warnf("Failed to stop the receiver of removed transceiver %s: %v", transceiver.Mid(), err)
			}
		}
	}
}

// rejectedMids returns the mids of the rejected RTP m-sections of desc.
func rejectedMids(desc *sdp.SessionDescription) map[string]struct{} {
	rejected := make(map[string]struct{})
	for _, media := range desc.MediaDescriptions {
		if media.MediaName.Media == mediaSectionApplication || !isRejectedMediaSection(media) {
			continue
		}
		if mid := getMidValue(media); mid != "" {
			rejected[mid] = struct{}{}
		}
	}

	return rejected
}
