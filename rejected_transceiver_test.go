// SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

//go:build !js

package webrtc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/pion/sdp/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rejectMids returns offer as libwebrtc sends it once the transceivers of mids are
// stopped: their m-sections rejected (port 0, a=inactive) and out of the BUNDLE group.
func rejectMids(t *testing.T, offer string, mids map[string]bool) string {
	t.Helper()

	var parsed sdp.SessionDescription
	require.NoError(t, parsed.UnmarshalString(offer))
	for _, media := range parsed.MediaDescriptions {
		if !mids[getMidValue(media)] {
			continue
		}
		media.MediaName.Port = sdp.RangedPort{Value: 0}
		attributes := []sdp.Attribute{}
		for _, attribute := range media.Attributes {
			switch attribute.Key {
			case "sendrecv", "sendonly", "recvonly", "inactive", "bundle-only":
				continue
			}
			attributes = append(attributes, attribute)
		}
		attributes = append(attributes, sdp.Attribute{Key: "inactive"})
		media.Attributes = attributes
	}
	for i, attribute := range parsed.Attributes {
		if attribute.Key != sdp.AttrKeyGroup || !strings.HasPrefix(attribute.Value, "BUNDLE") {
			continue
		}
		bundle := []string{"BUNDLE"}
		for _, mid := range strings.Fields(attribute.Value)[1:] {
			if !mids[mid] {
				bundle = append(bundle, mid)
			}
		}
		parsed.Attributes[i].Value = strings.Join(bundle, " ")
	}
	out, err := parsed.Marshal()
	require.NoError(t, err)

	return string(out)
}

// negotiateRejecting runs one offer/answer from offerer to answerer, rejecting the
// m-sections of mids in the offer the answerer gets; beforeAnswer runs on the answerer
// between SetRemoteDescription and CreateAnswer. It returns the answer.
func negotiateRejecting(
	t *testing.T, offerer, answerer *PeerConnection, mids map[string]bool, beforeAnswer func(),
) *sdp.SessionDescription {
	t.Helper()

	offer, err := offerer.CreateOffer(nil)
	require.NoError(t, err)
	require.NoError(t, offerer.SetLocalDescription(offer))
	require.NoError(t, answerer.SetRemoteDescription(SessionDescription{
		Type: SDPTypeOffer, SDP: rejectMids(t, offer.SDP, mids),
	}))
	if beforeAnswer != nil {
		beforeAnswer()
	}
	answer, err := answerer.CreateAnswer(nil)
	require.NoError(t, err)
	require.NoError(t, answerer.SetLocalDescription(answer))
	require.NoError(t, offerer.SetRemoteDescription(answer))

	parsed := &sdp.SessionDescription{}
	require.NoError(t, parsed.UnmarshalString(answer.SDP))

	return parsed
}

func requireRejected(t *testing.T, answer *sdp.SessionDescription, mids map[string]bool) {
	t.Helper()

	for _, media := range answer.MediaDescriptions {
		mid := getMidValue(media)
		assert.Equal(t, mids[mid], isRejectedMediaSection(media), "m-section %s", mid)
	}
}

// The remote side adds a track, stops it, adds another one... while the rejected
// m-sections stay in its offers next to the new ones: the answerer keeps no transceiver
// of a stopped track and answers every rejected m-section rejected.
func TestRejectedTransceiversRemoved(t *testing.T) {
	offerer, err := NewPeerConnection(Configuration{})
	require.NoError(t, err)
	answerer, err := NewPeerConnection(Configuration{})
	require.NoError(t, err)
	defer closePairNow(t, offerer, answerer)

	_, err = offerer.CreateDataChannel("data", nil)
	require.NoError(t, err)
	rejected := map[string]bool{}
	negotiateRejecting(t, offerer, answerer, rejected, nil)

	for i := range 5 {
		offererTransceiver, err := offerer.AddTransceiverFromKind(
			RTPCodecTypeVideo, RTPTransceiverInit{Direction: RTPTransceiverDirectionRecvonly},
		)
		require.NoError(t, err)
		track, err := NewTrackLocalStaticSample(
			RTPCodecCapability{MimeType: MimeTypeVP8}, fmt.Sprintf("video%d", i), fmt.Sprintf("stream%d", i),
		)
		require.NoError(t, err)

		var sender *RTPSender
		answer := negotiateRejecting(t, offerer, answerer, rejected, func() {
			sender, err = answerer.AddTrack(track)
			require.NoError(t, err)
		})
		requireRejected(t, answer, rejected)
		require.Len(t, answerer.GetTransceivers(), 1)
		assert.Equal(t, offererTransceiver.Mid(), answerer.GetTransceivers()[0].Mid())
		assert.Equal(t, sender, answerer.GetTransceivers()[0].Sender())

		rejected[offererTransceiver.Mid()] = true
		require.NoError(t, offererTransceiver.Stop())
		answer = negotiateRejecting(t, offerer, answerer, rejected, nil)
		requireRejected(t, answer, rejected)
		assert.Empty(t, answerer.GetTransceivers())
		assert.Error(t, answerer.RemoveTrack(sender), "the sender went with its transceiver")
		assert.Nil(t, sender.Track(), "the track of a removed sender is released")
	}

	// once more, with nothing new: the rejected m-sections alone
	answer := negotiateRejecting(t, offerer, answerer, rejected, nil)
	requireRejected(t, answer, rejected)
	assert.Empty(t, answerer.GetTransceivers())
}

// libwebrtc recycles a rejected m-section for the next transceiver: the m-line keeps its
// place with a new mid. The answerer keeps only the transceiver of the current one.
func TestRejectedTransceiversRecycledMediaSection(t *testing.T) {
	template, err := NewPeerConnection(Configuration{})
	require.NoError(t, err)
	_, err = template.CreateDataChannel("data", nil)
	require.NoError(t, err)
	_, err = template.AddTransceiverFromKind(RTPCodecTypeVideo, RTPTransceiverInit{Direction: RTPTransceiverDirectionRecvonly})
	require.NoError(t, err)
	templateOffer, err := template.CreateOffer(nil)
	require.NoError(t, err)
	require.NoError(t, template.Close())

	// offer is templateOffer with the video m-section as mid, rejected or not
	offer := func(mid string, isRejected bool) SessionDescription {
		var parsed sdp.SessionDescription
		require.NoError(t, parsed.UnmarshalString(templateOffer.SDP))
		var dataMid string
		for _, media := range parsed.MediaDescriptions {
			if media.MediaName.Media == mediaSectionApplication {
				dataMid = getMidValue(media)

				continue
			}
			for i, attribute := range media.Attributes {
				if attribute.Key == sdp.AttrKeyMID {
					media.Attributes[i].Value = mid
				}
			}
		}
		for i, attribute := range parsed.Attributes {
			if attribute.Key == sdp.AttrKeyGroup {
				parsed.Attributes[i].Value = "BUNDLE " + mid + " " + dataMid
			}
		}
		out, marshalErr := parsed.Marshal()
		require.NoError(t, marshalErr)
		if isRejected {
			return SessionDescription{Type: SDPTypeOffer, SDP: rejectMids(t, string(out), map[string]bool{mid: true})}
		}

		return SessionDescription{Type: SDPTypeOffer, SDP: string(out)}
	}

	answerer, err := NewPeerConnection(Configuration{})
	require.NoError(t, err)
	defer closePairNow(t, answerer, answerer)
	answer := func(desc SessionDescription, beforeAnswer func()) *sdp.SessionDescription {
		require.NoError(t, answerer.SetRemoteDescription(desc))
		if beforeAnswer != nil {
			beforeAnswer()
		}
		answer, err := answerer.CreateAnswer(nil)
		require.NoError(t, err)
		require.NoError(t, answerer.SetLocalDescription(answer))
		parsed := &sdp.SessionDescription{}
		require.NoError(t, parsed.UnmarshalString(answer.SDP))

		return parsed
	}

	for i := range 5 {
		mid := fmt.Sprintf("video%d", i)
		track, err := NewTrackLocalStaticSample(RTPCodecCapability{MimeType: MimeTypeVP8}, mid, mid)
		require.NoError(t, err)
		requireRejected(t, answer(offer(mid, false), func() {
			_, err = answerer.AddTrack(track)
			require.NoError(t, err)
		}), nil)
		require.Len(t, answerer.GetTransceivers(), 1)
		assert.Equal(t, mid, answerer.GetTransceivers()[0].Mid())

		requireRejected(t, answer(offer(mid, true), nil), map[string]bool{mid: true})
		assert.Empty(t, answerer.GetTransceivers())
	}
}

// A rejected m-section does not take a local transceiver that waits for one.
func TestRejectedMediaSectionDoesNotTakeFreeTransceiver(t *testing.T) {
	offerer, err := NewPeerConnection(Configuration{})
	require.NoError(t, err)
	answerer, err := NewPeerConnection(Configuration{})
	require.NoError(t, err)
	defer closePairNow(t, offerer, answerer)

	stopped, err := offerer.AddTransceiverFromKind(RTPCodecTypeVideo, RTPTransceiverInit{Direction: RTPTransceiverDirectionRecvonly})
	require.NoError(t, err)
	wanted, err := offerer.AddTransceiverFromKind(RTPCodecTypeVideo, RTPTransceiverInit{Direction: RTPTransceiverDirectionRecvonly})
	require.NoError(t, err)
	offer, err := offerer.CreateOffer(nil)
	require.NoError(t, err)
	require.NoError(t, offerer.SetLocalDescription(offer))

	track, err := NewTrackLocalStaticSample(RTPCodecCapability{MimeType: MimeTypeVP8}, "video", "stream")
	require.NoError(t, err)
	sender, err := answerer.AddTrack(track)
	require.NoError(t, err)
	require.NoError(t, answerer.SetRemoteDescription(SessionDescription{
		Type: SDPTypeOffer, SDP: rejectMids(t, offer.SDP, map[string]bool{stopped.Mid(): true}),
	}))
	answer, err := answerer.CreateAnswer(nil)
	require.NoError(t, err)
	require.NoError(t, answerer.SetLocalDescription(answer))

	require.Len(t, answerer.GetTransceivers(), 1)
	assert.Equal(t, wanted.Mid(), answerer.GetTransceivers()[0].Mid())
	assert.Equal(t, sender, answerer.GetTransceivers()[0].Sender())
}

// Only stopped transceivers go: one of a rejected m-section that is not stopped stays.
func TestRemoveRejectedTransceiversKeepsUnstopped(t *testing.T) {
	pc, err := NewPeerConnection(Configuration{})
	require.NoError(t, err)
	defer closePairNow(t, pc, pc)

	stopped, err := pc.AddTransceiverFromKind(RTPCodecTypeVideo)
	require.NoError(t, err)
	require.NoError(t, stopped.SetMid("0"))
	require.NoError(t, stopped.Stop())
	active, err := pc.AddTransceiverFromKind(RTPCodecTypeAudio)
	require.NoError(t, err)
	require.NoError(t, active.SetMid("1"))

	rejected := func(kind, mid string) *sdp.MediaDescription {
		return &sdp.MediaDescription{
			MediaName:  sdp.MediaName{Media: kind, Port: sdp.RangedPort{Value: 0}},
			Attributes: []sdp.Attribute{{Key: sdp.AttrKeyMID, Value: mid}},
		}
	}
	pc.removeRejectedTransceivers(&sdp.SessionDescription{
		MediaDescriptions: []*sdp.MediaDescription{rejected("video", "0"), rejected("audio", "1")},
	})

	assert.Equal(t, []*RTPTransceiver{active}, pc.GetTransceivers())
}

func TestIsRejectedMediaSection(t *testing.T) {
	media := func(port int, attributes ...sdp.Attribute) *sdp.MediaDescription {
		return &sdp.MediaDescription{
			MediaName:  sdp.MediaName{Media: "video", Port: sdp.RangedPort{Value: port}},
			Attributes: attributes,
		}
	}

	assert.True(t, isRejectedMediaSection(media(0)))
	assert.True(t, isRejectedMediaSection(media(0, sdp.Attribute{Key: "inactive"})))
	assert.False(t, isRejectedMediaSection(media(9)))
	assert.False(t, isRejectedMediaSection(media(0, sdp.Attribute{Key: "bundle-only"})))
}
