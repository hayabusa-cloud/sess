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

// The sender can finish before the receiver rejects the message.
func ExampleResult() {
	sender := sess.SendThen(42, sess.CloseDone("sent"))
	receiver := sess.RecvBind(func(n int) kont.Eff[int] {
		if n > 10 {
			return kont.ThrowError[string, int]("over limit")
		}
		return sess.CloseDone(n)
	})

	result := sess.RunError[string](sender, receiver)
	if v, status := result.First(); status == sess.Succeeded {
		fmt.Println(v)
	}
	if _, status := result.Second(); status == sess.Failed {
		cause, _ := result.Cause()
		fmt.Println("receiver:", cause)
	}
	// Output:
	// sent
	// receiver: over limit
}

func TestResultZeroValues(t *testing.T) {
	var zero sess.Result[error, error, error]
	requireValues(t, zero, nil, nil)

	pair := sess.RunErrorExpr[error](kont.ExprReturn[error](nil), kont.ExprThrowError[error, error](nil))
	requireFailure(t, pair, nil, sess.Succeeded, sess.Failed)
	if value, _ := pair.First(); value != nil {
		t.Fatalf("completed peer = %v, want nil", value)
	}
}

func TestResultDispatchOrder(t *testing.T) {
	calls := 0
	lookup := sess.Local[string, int]{Eval: func() kont.Either[string, int] {
		calls++
		return kont.Right[string](42)
	}}
	fail := kont.ThrowError[string, int]("")
	pair := sess.RunError[string](fail, kont.Perform(lookup))
	requireFailure(t, pair, "", sess.Failed, sess.Discarded)
	if calls != 0 {
		t.Fatal("dispatched the lookup after the peer failed")
	}

	pair = sess.RunError[string](kont.Perform(lookup), fail)
	requireFailure(t, pair, "", sess.Succeeded, sess.Failed)
	if value, _ := pair.First(); value != 42 || calls != 1 {
		t.Fatalf("completed lookup = %v, calls = %d, want 42 and 1", value, calls)
	}
}

func requireValues[E, A, B comparable](t *testing.T, result sess.Result[E, A, B], first A, second B) {
	t.Helper()
	a, b, ok := result.Values()
	if !ok || a != first || b != second {
		t.Fatalf("Values = (%v, %v, %t), want (%v, %v, true)", a, b, ok, first, second)
	}
	var zero E
	if cause, failed := result.Cause(); failed || cause != zero {
		t.Fatalf("Cause = (%v, %t), want (%v, false)", cause, failed, zero)
	}
	if v, status := result.First(); status != sess.Succeeded || v != first {
		t.Fatalf("First = (%v, %v), want (%v, Succeeded)", v, status, first)
	}
	if v, status := result.Second(); status != sess.Succeeded || v != second {
		t.Fatalf("Second = (%v, %v), want (%v, Succeeded)", v, status, second)
	}
}

func requireFailure[E, A, B comparable](t *testing.T, result sess.Result[E, A, B], cause E, first, second sess.RoleStatus) {
	t.Helper()
	if got, failed := result.Cause(); !failed || got != cause {
		t.Fatalf("Cause = (%v, %t), want (%v, true)", got, failed, cause)
	}
	var zeroA A
	var zeroB B
	if a, b, ok := result.Values(); ok || a != zeroA || b != zeroB {
		t.Fatalf("Values = (%v, %v, %t), want (%v, %v, false)", a, b, ok, zeroA, zeroB)
	}
	v, a := result.First()
	w, b := result.Second()
	if a != sess.Succeeded && v != zeroA || b != sess.Succeeded && w != zeroB {
		t.Fatalf("nonzero value for an unfinished or failed role: (%v, %v)", v, w)
	}
	if a != first || b != second {
		t.Fatalf("role statuses = (%v, %v), want (%v, %v)", a, b, first, second)
	}
}
