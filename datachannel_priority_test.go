// SPDX-FileCopyrightText: 2023 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

//go:build !js

package webrtc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SetSendPriority may be set before and after the channel opens; with
// the upstream pion/sctp it does nothing, and the channel still carries
// messages.
func TestDataChannelSetSendPriority(t *testing.T) {
	offer, answer, err := newPair()
	require.NoError(t, err)
	defer closePairNow(t, offer, answer)

	got := make(chan []byte, 1)
	answer.OnDataChannel(func(d *DataChannel) {
		d.SetSendPriority(1, 10)
		d.OnMessage(func(msg DataChannelMessage) { got <- msg.Data })
	})
	dc, err := offer.CreateDataChannel("data", nil)
	require.NoError(t, err)
	dc.SetSendPriority(0, 1) // before it opens
	opened := make(chan struct{})
	dc.OnOpen(func() {
		dc.SetSendPriority(1, 90) // and once open
		close(opened)
	})
	require.NoError(t, signalPair(offer, answer))

	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the channel did not open")
	}
	require.NoError(t, dc.SendText("hi"))
	select {
	case b := <-got:
		assert.Equal(t, "hi", string(b))
	case <-time.After(10 * time.Second):
		assert.Fail(t, "no message")
	}
	if SendPrioritySupported() {
		t.Log("pion/sctp sends by priority")
	}
}
