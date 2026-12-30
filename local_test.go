// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"fmt"
	"strconv"
	"testing"

	"code.hybscloud.com/kont"
	"code.hybscloud.com/sess"
)

// The lookup replies with a price. The seller returns a separate status.
func ExampleLocal() {
	prices := map[string]int{"tea": 3}
	for _, item := range []string{"tea", "coffee"} {
		lookup := sess.Local[string, int]{Eval: func() kont.Either[string, int] {
			price, ok := prices[item]
			if !ok {
				return kont.Left[string, int]("unknown item")
			}
			return kont.Right[string](price)
		}}
		seller := kont.Bind(kont.Perform(lookup), func(price int) kont.Eff[string] {
			return sess.SendThen(price, sess.CloseDone("quoted"))
		})
		buyer := sess.RecvBind(sess.CloseDone[int])
		value, status, cause := sess.RunError[string](buyer, seller)
		if cause != nil {
			fmt.Println(item, *cause)
			continue
		}
		price, _ := value.GetRight()
		result, _ := status.GetRight()
		fmt.Println(item, price, result)
	}
	// Output:
	// tea 3 quoted
	// coffee unknown item
}

func TestLocalReplyAcrossRoleTypes(t *testing.T) {
	ep, _ := sess.New()
	calls := 0
	read := sess.Local[string, int]{Eval: func() kont.Either[string, int] {
		calls++
		return kont.Right[string](41)
	}}
	_, pending := sess.StepError[string](kont.ExprMap(kont.ExprPerform(read), strconv.Itoa))
	if calls != 0 || pending == nil {
		t.Fatalf("StepError ran lookup %d times, pending = %p", calls, pending)
	}
	got, next, err := sess.AdvanceError(ep, pending)
	if got != kont.Right[string]("41") || next != nil || err != nil || calls != 1 {
		t.Fatalf("AdvanceError = (%v, %p, %v), calls = %d", got, next, err, calls)
	}
	incr := kont.Map(kont.Perform(read), func(v int) int { return v + 1 })
	if result := sess.ExecError[string](ep, incr); result != kont.Right[string](42) || calls != 2 {
		t.Fatalf("ExecError = %v, calls = %d", result, calls)
	}
}

func TestLocalNilReply(t *testing.T) {
	ep, _ := sess.New()
	check := sess.Local[string, error]{Eval: func() kont.Either[string, error] {
		return kont.Right[string, error](nil)
	}}
	role := kont.ExprMap(kont.ExprPerform(check), func(err error) bool { return err == nil })
	if got := sess.ExecErrorExpr[string](ep, role); got != kont.Right[string](true) {
		t.Fatalf("nil reply = %v, want Right(true)", got)
	}
}

func TestLocalRaiseAndRecovery(t *testing.T) {
	read := sess.Local[error, int]{Eval: func() kont.Either[error, int] {
		return kont.Left[error, int](nil)
	}}
	receiver := sess.ExprRecvBind(sess.ExprCloseDone[int])
	sender := kont.ExprThen(kont.ExprPerform(read), sess.ExprSendThen(1, sess.ExprCloseDone("sent")))
	_, result, cause := sess.RunErrorExpr[error](receiver, sender)
	if cause == nil || *cause != nil || !result.IsLeft() {
		t.Fatalf("nil raise = %v, cause = %v", result, cause)
	}

	// Catch locally before communicating the recovery value.
	recovered := kont.CatchError(kont.Perform(read), func(error) kont.Eff[int] { return kont.Pure(7) })
	send := kont.Bind(recovered, func(v int) kont.Eff[string] {
		return sess.SendThen(v, sess.CloseDone("sent"))
	})
	got, sent, cause := sess.RunError[error](sess.RecvBind(sess.CloseDone[int]), send)
	requireNoSessionThrow(t, cause)
	if got != kont.Right[error](7) || sent != kont.Right[error]("sent") {
		t.Fatalf("after recovery = %v, %v", got, sent)
	}
}
