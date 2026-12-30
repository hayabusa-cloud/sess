// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"fmt"
	"testing"

	"code.hybscloud.com/kont"
	"code.hybscloud.com/sess"
)

func ExampleStep_protocol() {
	// Each scripted peer fits in the queues before the receiver starts.
	check := func(peer kont.Eff[struct{}], script ...kont.Operation) bool {
		sender, receiver := sess.New()
		sess.Exec(sender, peer)
		role := sess.ExprOfferBranch(
			func() kont.Expr[bool] { return sess.ExprRecvBind(sess.ExprCloseDone[bool]) },
			func() kont.Expr[bool] { return sess.ExprCloseDone(false) },
		)
		value, h := sess.Step(role)
		for _, want := range script {
			if h == nil {
				panic("early return")
			}
			if h.Op() != want {
				h.Discard()
				panic("unexpected operation")
			}
			var err error
			value, h, err = sess.Advance(receiver, h)
			if err != nil {
				h.Discard()
				panic(err)
			}
		}
		if h != nil {
			h.Discard()
			panic("extra operation")
		}
		return value
	}

	for _, bit := range []bool{true, false} {
		left := sess.SelectLThen(sess.SendThen(bit, sess.CloseDone(struct{}{})))
		fmt.Println(check(left, sess.Offer{}, sess.Recv[bool]{}, sess.Close{}))
	}
	right := sess.SelectRThen(sess.CloseDone(struct{}{}))
	fmt.Println(check(right, sess.Offer{}, sess.Close{}))
	// Output:
	// true
	// false
	// false
}

func TestProtocolOrder(t *testing.T) {
	ordered := sess.SelectLThen(sess.SendThen(true, sess.CloseDone("ok")))
	swapped := sess.SendThen(true, sess.SelectLThen(sess.CloseDone("ok")))
	receiver := sess.OfferBranch(
		func() kont.Eff[bool] { return sess.RecvBind(sess.CloseDone[bool]) },
		func() kont.Eff[bool] { return sess.CloseDone(false) },
	)
	// The paired runner can finish either exchange with identical answers.
	for _, role := range []kont.Eff[string]{ordered, swapped} {
		if a, b := sess.Run(role, receiver); a != "ok" || !b {
			t.Fatalf("paired answers = (%q, %t)", a, b)
		}
	}

	// Check the expected order and payload before each dispatch.
	send := sess.Send[bool]{Value: true}
	check := func(sender *sess.Endpoint, role kont.Eff[string]) (int, kont.Operation) {
		t.Helper()
		answer, h := kont.Step(role)
		for i, want := range []kont.Operation{sess.SelectL{}, send, sess.Close{}} {
			if h == nil {
				t.Fatalf("sender returned before operation %d", i)
			}
			if got := h.Op(); got != want {
				h.Discard()
				return i, got
			}
			var err error
			answer, h, err = sess.Advance(sender, h)
			if err != nil {
				h.Discard()
				t.Fatal(err)
			}
		}
		if h != nil {
			h.Discard()
			t.Fatal("sender still pending after close")
		}
		if answer != "ok" {
			t.Fatalf("sender returned %q, want ok", answer)
		}
		return -1, nil
	}
	// The first request was rejected, so the pair is still fresh.
	sender, peer := sess.New()
	if i, got := check(sender, swapped); i != 0 || got != send {
		t.Fatalf("first mismatch = (%d, %#v), want Send(true) at 0", i, got)
	}
	requireEmptyPayloadQueue(t, peer)
	if i, got := check(sender, ordered); i != -1 {
		t.Fatalf("ordered sender rejected at %d with %#v", i, got)
	}
	label := advanceOne(t, peer, kont.ExprPerform(sess.Offer{}))
	value := advanceOne(t, peer, kont.ExprPerform(sess.Recv[bool]{}))
	if !label.IsLeft() || !value {
		t.Fatalf("checked delivery = (%t, %t), want left and true", label.IsLeft(), value)
	}
	advanceOne(t, peer, kont.ExprPerform(sess.Close{}))

	// Rejecting the payload leaves the earlier choice in the peer's queue.
	sender, peer = sess.New()
	wrong := sess.SelectLThen(sess.SendThen(false, sess.CloseDone("ok")))
	if i, got := check(sender, wrong); i != 1 || got != (sess.Send[bool]{Value: false}) {
		t.Fatalf("first mismatch = (%d, %#v), want Send(false) at 1", i, got)
	}
	if !advanceOne(t, peer, kont.ExprPerform(sess.Offer{})).IsLeft() {
		t.Fatal("expected the committed left choice")
	}
	requireEmptyPayloadQueue(t, peer)
}

func TestDelegationBeforeAdvanceReturns(t *testing.T) {
	sender, receiver := sess.New()
	endpoint, peer := sess.New()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	role := kont.ExprBind(kont.ExprPerform(sess.Send[*sess.Endpoint]{Value: endpoint}),
		func(struct{}) kont.Expr[bool] {
			close(entered)
			<-release
			return kont.ExprReturn(true)
		})
	_, send := sess.Step(role)
	go func() {
		defer close(done)
		ok, next, err := sess.Advance(sender, send)
		if next != nil {
			next.Discard()
		}
		if !ok || next != nil || err != nil {
			t.Errorf("send returned (%v, %p, %v)", ok, next, err)
		}
	}()
	defer func() {
		close(release)
		<-done
		requireEmptyPayloadQueue(t, receiver)
	}()
	select {
	case <-done:
		t.Fatal("send returned without resuming")
	case <-entered:
	}
	// The channels order the queue accesses even under the race detector.
	received := advanceOne(t, receiver, kont.ExprPerform(sess.Recv[*sess.Endpoint]{}))
	if received != endpoint {
		t.Fatalf("received endpoint %p, want %p", received, endpoint)
	}
	advanceOne(t, received, kont.ExprPerform(sess.Send[int]{Value: 42}))
	if got := advanceOne(t, peer, kont.ExprPerform(sess.Recv[int]{})); got != 42 {
		t.Fatalf("delegated message = %d, want 42", got)
	}
}
