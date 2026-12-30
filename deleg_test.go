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

func ExampleEndpoint_delegation() {
	endpoint, peer := sess.New()
	delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
	acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
	_, received := sess.Run(delegator, acceptor)

	sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
	message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
	fmt.Println(message)
	// Output: hello
}

func TestDelegAcceptRoundtrip(t *testing.T) {
	skipRace(t)
	// A delegates a sub-session endpoint to B.
	// B uses the delegated endpoint to communicate with C.
	subA, subB := sess.New()

	// C: receives on subB, closes (separate goroutine — three-party protocol)
	done := make(chan string)
	go func() {
		result := sess.Exec(subB, sess.RecvBind(func(s string) kont.Eff[string] {
			return sess.CloseDone(s)
		}))
		done <- result
	}()

	// A delegates subA to B, then closes
	delegator := sess.SendThen(subA, sess.CloseDone("delegated"))

	// B accepts the endpoint, sends "hello" on it, then closes
	acceptor := sess.RecvBind(func(ep *sess.Endpoint) kont.Eff[string] {
		sess.Exec(ep, sess.SendThen("hello", sess.CloseDone("sent")))
		return sess.CloseDone("accepted")
	})

	aResult, bResult := sess.Run[string, string](delegator, acceptor)
	cResult := <-done

	if aResult != "delegated" {
		t.Fatalf("A got %q, want %q", aResult, "delegated")
	}
	if bResult != "accepted" {
		t.Fatalf("B got %q, want %q", bResult, "accepted")
	}
	if cResult != "hello" {
		t.Fatalf("C got %q, want %q", cResult, "hello")
	}
}

func TestDelegThreePartyChain(t *testing.T) {
	skipRace(t)
	// A delegates to B, B uses the delegated endpoint to talk to C
	// A ─(deleg)→ B ─(via delegated ep)→ C
	subA, subC := sess.New()

	// C: receives int, sends back doubled, closes
	cDone := make(chan int)
	go func() {
		result := sess.Exec(subC, sess.RecvBind(func(n int) kont.Eff[int] {
			return sess.SendThen(n*2, sess.CloseDone(n))
		}))
		cDone <- result
	}()

	// A: delegates subA, then closes
	delegator := sess.SendThen(subA, sess.CloseDone("done"))

	// B: accepts endpoint, sends 21 on it, receives doubled, closes
	acceptor := sess.RecvBind(func(ep *sess.Endpoint) kont.Eff[int] {
		result := sess.Exec(ep, sess.SendThen(21,
			sess.RecvBind(func(doubled int) kont.Eff[int] {
				return sess.CloseDone(doubled)
			}),
		))
		return sess.CloseDone(result)
	})

	aResult, bResult := sess.Run[string, int](delegator, acceptor)
	cResult := <-cDone

	if aResult != "done" {
		t.Fatalf("A got %q, want %q", aResult, "done")
	}
	if bResult != 42 {
		t.Fatalf("B got %d, want 42", bResult)
	}
	if cResult != 21 {
		t.Fatalf("C got %d, want 21", cResult)
	}
}

func TestExprDelegAcceptRoundtrip(t *testing.T) {
	skipRace(t)
	// Expr-world delegation roundtrip
	subA, subB := sess.New()

	done := make(chan string)
	go func() {
		result := sess.ExecExpr(subB, sess.ExprRecvBind(func(s string) kont.Expr[string] {
			return sess.ExprCloseDone(s)
		}))
		done <- result
	}()

	delegator := sess.ExprSendThen(subA, sess.ExprCloseDone("delegated"))

	acceptor := sess.ExprRecvBind(func(ep *sess.Endpoint) kont.Expr[string] {
		sess.ExecExpr(ep, sess.ExprSendThen("hello", sess.ExprCloseDone[struct{}](struct{}{})))
		return sess.ExprCloseDone("accepted")
	})

	aResult, bResult := sess.RunExpr[string, string](delegator, acceptor)
	cResult := <-done

	if aResult != "delegated" {
		t.Fatalf("A got %q, want %q", aResult, "delegated")
	}
	if bResult != "accepted" {
		t.Fatalf("B got %q, want %q", bResult, "accepted")
	}
	if cResult != "hello" {
		t.Fatalf("C got %q, want %q", cResult, "hello")
	}
}

func TestDelegStepping(t *testing.T) {
	sender, receiver := sess.New()
	endpoint, peer := sess.New()
	accept := sess.ExprRecvBind(func(got *sess.Endpoint) kont.Expr[string] {
		if got != endpoint {
			t.Fatalf("received endpoint %p, want %p", got, endpoint)
		}
		advanceOne(t, got, kont.ExprPerform(sess.Send[int]{Value: 99}))
		advanceOne(t, got, kont.ExprPerform(sess.Close{}))
		return sess.ExprCloseDone("accepted")
	})

	// The receiver runs first. Only a sender turn can enable its retry.
	_, receive := sess.Step(accept)
	retry := requireBlocked(t, receiver, receive)
	_, send := sess.Step(sess.ExprSendThen(endpoint, sess.ExprCloseDone("delegated")))
	_, closing, err := sess.Advance(sender, send)
	if err != nil {
		t.Fatal(err)
	}
	requireCloseResult(t, sender, closing, "delegated")

	// The queued endpoint is still available after the sender closes.
	_, closing, err = sess.Advance(receiver, retry)
	if err != nil {
		t.Fatal(err)
	}
	requireCloseResult(t, receiver, closing, "accepted")
	if got := advanceOne(t, peer, kont.ExprPerform(sess.Recv[int]{})); got != 99 {
		t.Fatalf("delegated message = %d, want 99", got)
	}
	advanceOne(t, peer, kont.ExprPerform(sess.Close{}))
}
