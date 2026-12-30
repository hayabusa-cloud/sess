// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess

import (
	"code.hybscloud.com/kont"
)

// Step evaluates an Expr role to its first return or operation. It returns
// (result, nil) on completion or (zero, suspension) while pending.
// For a Cont role, [kont.Step] returns the same suspension type for [Advance].
func Step[R any](protocol kont.Expr[R]) (R, *kont.Suspension[R]) {
	return kont.StepExpr(protocol)
}

// Advance tries one session operation on ep without waiting for the peer.
// Give the live suspension one owner and serialize attempts with discard.
//
// On iox.ErrWouldBlock, Advance returns the same live suspension for retry
// after peer progress. On success, it consumes the suspension and returns
// the next suspension or the final result with a nil error.
//
// Never pass a resumed or discarded suspension to Advance. Dispatch can
// change the queue before [kont.Suspension.Resume] detects the second use.
func Advance[R any](ep *Endpoint, susp *kont.Suspension[R]) (R, *kont.Suspension[R], error) {
	sop, ok := susp.Op().(sessionDispatcher)
	if !ok {
		panic("sess: unhandled effect in Advance")
	}
	v, err := sop.DispatchSession(&ep.ctx)
	if err != nil {
		var zero R
		return zero, susp, err
	}
	result, next := susp.Resume(v)
	return result, next, nil
}
