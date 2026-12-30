// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess

// RoleStatus describes how one role ended in a paired run.
type RoleStatus uint8

const (
	// Succeeded means the role returned a value.
	Succeeded RoleStatus = iota
	// Failed means the role supplied the cause that stopped the pair.
	Failed
	// Discarded means the peer failed while this role was still pending.
	Discarded
)

// Result records how [RunError] or [RunErrorExpr] ended.
// Either both roles succeeded, or one failed and the other succeeded
// or was discarded. The zero value represents two successful zero values.
type Result[E, A, B any] struct {
	first        A
	second       B
	cause        E
	firstStatus  RoleStatus
	secondStatus RoleStatus
}

// Values returns both values and true if both roles succeeded.
// On failure it returns two zero values and false. Use [Result.First] or
// [Result.Second] to retrieve a value returned before the failure.
func (r Result[E, A, B]) Values() (a A, b B, ok bool) {
	if r.firstStatus == Succeeded && r.secondStatus == Succeeded {
		return r.first, r.second, true
	}
	return a, b, false
}

// Cause returns the first failure and true, even for a nil or zero cause.
// If both roles succeeded it returns the zero value of E and false.
func (r Result[E, A, B]) Cause() (E, bool) {
	return r.cause, r.firstStatus == Failed || r.secondStatus == Failed
}

// First returns the first argument's value and status.
// The value is zero unless the role succeeded.
func (r Result[E, A, B]) First() (A, RoleStatus) {
	return r.first, r.firstStatus
}

// Second returns the second argument's value and status.
// The value is zero unless the role succeeded.
func (r Result[E, A, B]) Second() (B, RoleStatus) {
	return r.second, r.secondStatus
}
