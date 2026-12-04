// SPDX-FileCopyrightText: 2023 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

//go:build !js
// +build !js

package webrtc

import (
	"testing"
	"time"
)

// SetSendPriority may be set before and after the channel opens; with
// the upstream pion/sctp it does nothing, and the channel still carries
// messages.
func TestDataChannelSetSendPriority(t *testing.T) {
	offer, answer, err := newPair()
	if err != nil {
		t.Fatal(err)
	}
	defer closePairNow(t, offer, answer)

	got := make(chan []byte, 1)
	answer.OnDataChannel(func(d *DataChannel) {
		d.SetSendPriority(1, 10)
		d.OnMessage(func(msg DataChannelMessage) { got <- msg.Data })
	})
	dc, err := offer.CreateDataChannel("data", nil)
	if err != nil {
		t.Fatal(err)
	}
	dc.SetSendPriority(0, 1) // before it opens
	opened := make(chan struct{})
	dc.OnOpen(func() {
		dc.SetSendPriority(1, 90) // and once open
		close(opened)
	})
	if err := signalPair(offer, answer); err != nil {
		t.Fatal(err)
	}
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		t.Fatal("not open")
	}
	if err := dc.SendText("hi"); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-got:
		if string(b) != "hi" {
			t.Fatalf("got %q", b)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no message")
	}
	if SendPrioritySupported() {
		t.Log("pion/sctp sends by priority")
	}
}
