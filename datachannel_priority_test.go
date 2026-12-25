// SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

//go:build !js

package webrtc

import (
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// streamPriority is a call of SetStreamPriority.
type streamPriority struct {
	stream uint16
	level  uint8
	weight uint16
}

// recordingSetter stands for the association: it records the priorities
// set. The first call waits for hold, if there is one; others do not.
type recordingSetter struct {
	hold    chan struct{}
	entered chan struct{} // closed as the first call begins
	first   atomic.Bool   // the first call has begun

	mu  sync.Mutex
	got []streamPriority
}

func (s *recordingSetter) SetStreamPriority(stream uint16, level uint8, weight uint16) {
	if s.first.CompareAndSwap(false, true) && s.hold != nil {
		close(s.entered)
		<-s.hold
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, streamPriority{stream, level, weight})
}

func (s *recordingSetter) calls() []streamPriority {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]streamPriority(nil), s.got...)
}

// openWithSetter opens a DataChannel whose priorities go to setter; before
// is called on the channel before it opens.
func openWithSetter(t *testing.T, setter *recordingSetter, before func(*DataChannel)) (*DataChannel, chan struct{}) {
	t.Helper()
	offer, answer, err := newPair()
	require.NoError(t, err)
	t.Cleanup(func() { closePairNow(t, offer, answer) })
	offer.SCTP().testPrioritySetter = setter
	answer.OnDataChannel(func(*DataChannel) {}) // without it the answerer closes the channel

	dc, err := offer.CreateDataChannel("data", nil)
	require.NoError(t, err)
	before(dc)
	opened := make(chan struct{})
	dc.OnOpen(func() { close(opened) })
	require.NoError(t, signalPair(offer, answer))

	return dc, opened
}

func waitClosed(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "timeout", what)
	}
}

// The association gets a channel's priority as it opens, of those set
// before the last one, and each set while it is open; none once it closes.
func TestDataChannelSetSendPriority(t *testing.T) {
	setter := &recordingSetter{}
	channel, opened := openWithSetter(t, setter, func(dc *DataChannel) {
		dc.SetSendPriority(2, 5)
		dc.SetSendPriority(0, 1)
		assert.Empty(t, setter.calls(), "set before the channel had a stream")
	})
	waitClosed(t, opened, "the channel did not open")
	stream := *channel.ID()
	want := []streamPriority{{stream, 0, 1}}
	assert.Equal(t, want, setter.calls())

	channel.SetSendPriority(1, 90)
	want = append(want, streamPriority{stream, 1, 90})
	assert.Equal(t, want, setter.calls())

	require.NoError(t, channel.Close())
	channel.SetSendPriority(0, 7)
	assert.Equal(t, want, setter.calls(), "set on a closed channel")
}

// A channel without a priority sets none.
func TestDataChannelNoSendPriority(t *testing.T) {
	setter := &recordingSetter{}
	_, opened := openWithSetter(t, setter, func(*DataChannel) {})
	waitClosed(t, opened, "the channel did not open")
	assert.Empty(t, setter.calls())
}

// A priority set while the channel opens, with the one set before on its
// way to the association: the last one set is the last the association gets.
func TestDataChannelSetSendPriorityWhileOpening(t *testing.T) {
	setter := &recordingSetter{hold: make(chan struct{}), entered: make(chan struct{})}
	channel, opened := openWithSetter(t, setter, func(dc *DataChannel) { dc.SetSendPriority(1, 10) })
	waitClosed(t, setter.entered, "the channel's priority was not set as it opened")

	set := make(chan struct{})
	go func() {
		defer close(set)
		channel.SetSendPriority(0, 1)
	}()
	select { // time for it to overtake the first, if it can
	case <-set:
	case <-time.After(100 * time.Millisecond):
	}
	close(setter.hold)
	waitClosed(t, set, "SetSendPriority did not return")
	waitClosed(t, opened, "the channel did not open")

	stream := *channel.ID()
	assert.Equal(t, []streamPriority{{stream, 1, 10}, {stream, 0, 1}}, setter.calls())
}

// With the association itself, the channels carry messages whether it can
// send by priority or not. WEBRTC_SEND_PRIORITY is set where the
// aginetwork7 fork of pion/sctp is built in: it has to be found.
func TestDataChannelSendPriorityCarriesMessages(t *testing.T) {
	if os.Getenv("WEBRTC_SEND_PRIORITY") != "" {
		require.True(t, SendPrioritySupported(), "pion/sctp has no SetStreamPriority as this module calls it")
	}
	offer, answer, err := newPair()
	require.NoError(t, err)
	defer closePairNow(t, offer, answer)

	got := make(chan string, 1)
	answer.OnDataChannel(func(d *DataChannel) {
		d.SetSendPriority(1, 10)
		d.OnMessage(func(msg DataChannelMessage) { got <- string(msg.Data) })
	})
	dc, err := offer.CreateDataChannel("data", nil)
	require.NoError(t, err)
	dc.SetSendPriority(0, 1)
	dc.OnOpen(func() {
		dc.SetSendPriority(1, 90)
		assert.NoError(t, dc.SendText("hi"))
	})
	require.NoError(t, signalPair(offer, answer))
	select {
	case b := <-got:
		assert.Equal(t, "hi", b)
	case <-time.After(10 * time.Second):
		assert.Fail(t, "no message")
	}
}
