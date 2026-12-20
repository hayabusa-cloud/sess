// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"fmt"
	"slices"
	"testing"
	"testing/quick"

	"code.hybscloud.com/iox"
	"code.hybscloud.com/kont"
	"code.hybscloud.com/sess"
)

func TestPropertyTransportFIFO(t *testing.T) {
	propertyFIFO := func(payload []int) bool {
		// Each left choice announces one payload. The right choice ends the stream.
		sender := sess.Loop(payload, func(s []int) kont.Eff[kont.Either[[]int, struct{}]] {
			if len(s) == 0 {
				return sess.SelectRThen(sess.CloseDone(kont.Right[[]int, struct{}](struct{}{})))
			}
			return sess.SelectLThen(
				sess.SendThen(s[0], kont.Pure(kont.Left[[]int, struct{}](s[1:]))),
			)
		})

		receiver := sess.Loop(make([]int, 0, len(payload)), func(acc []int) kont.Eff[kont.Either[[]int, []int]] {
			return sess.OfferBranch(
				func() kont.Eff[kont.Either[[]int, []int]] {
					return sess.RecvBind(func(n int) kont.Eff[kont.Either[[]int, []int]] {
						return kont.Pure(kont.Left[[]int, []int](append(acc, n)))
					})
				},
				func() kont.Eff[kont.Either[[]int, []int]] {
					return sess.CloseDone(kont.Right[[]int, []int](acc))
				},
			)
		})

		_, received := sess.Run(sender, receiver)
		return slices.Equal(payload, received)
	}

	if err := quick.Check(propertyFIFO, nil); err != nil {
		t.Error(err)
	}
}

func TestPropertyErrorShortCircuit(t *testing.T) {
	const capacity = 4

	// Cover an immediate throw, a full queue and repeated retries across wraparound.
	for n := uint(0); n <= 2*capacity+1; n++ {
		t.Run(fmt.Sprintf("sends=%d", n), func(t *testing.T) {
			cause := t.Name()
			throw := kont.ThrowError[string, string](cause)
			protocol := sess.ExprLoop(uint(0), func(i uint) kont.Expr[kont.Either[uint, string]] {
				if i == n {
					return sess.Reify(kont.Map(throw, func(value string) kont.Either[uint, string] {
						t.Fatal("resumed past Throw")
						return kont.Right[uint](value)
					}))
				}
				return sess.ExprSendThen(i, kont.ExprReturn(kont.Left[uint, string](i+1)))
			})

			sender, peer := sess.New()
			recv := kont.ExprPerform(sess.Recv[uint]{})
			var received uint
			receive := func() {
				t.Helper()
				if got := advanceOne(t, peer, recv); got != received {
					t.Fatalf("received %d, want %d", got, received)
				}
				received++
			}

			_, pending := sess.StepError[string](protocol)
			if pending == nil {
				t.Fatal("protocol returned before Throw")
			}
			for sent := range n {
				if sent-received == capacity {
					_, retry, err := sess.AdvanceError[string](sender, pending)
					if !iox.IsWouldBlock(err) || retry != pending {
						t.Fatalf("full queue returned (%p, %v), want original send and backpressure", retry, err)
					}
					receive()
				}
				_, next, err := sess.AdvanceError[string](sender, pending)
				if err != nil || next == nil {
					t.Fatalf("send %d returned (%p, %v), want another operation", sent, next, err)
				}
				pending = next
			}

			result, next, err := sess.AdvanceError[string](sender, pending)
			if msg, ok := result.GetLeft(); !ok || msg != cause || next != nil || err != nil {
				t.Fatalf("Throw returned (%v, %p, %v), want Left(%q) and completion", result, next, err, cause)
			}

			// A throw leaves earlier sends available to the peer.
			for received < n {
				receive()
			}
			requireEmptyPayloadQueue(t, peer)
		})
	}
}
