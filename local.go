// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess

import "code.hybscloud.com/kont"

// Local is a fallible operation within a role. Use [kont.Perform] or
// [kont.ExprPerform] with an error runner such as [RunError] or [RunErrorExpr].
// Eval must be non-nil. It runs at dispatch and must return promptly.
// Right supplies the operation's reply to the continuation. Left raises E,
// even when its value is zero.
//
// The same operation can be used in roles with different final results.
// To tell the peer about a decision, send a value or select a branch.
type Local[E, A any] struct {
	kont.Phantom[A]
	Eval func() kont.Either[E, A]
}

// DispatchError evaluates the operation once and translates its result
// into a reply or a raised error for the enclosing handler.
func (op Local[E, A]) DispatchError(ctx *kont.ErrorContext[E]) (kont.Resumed, bool) {
	result := op.Eval()
	if reply, ok := result.GetRight(); ok {
		return reply, true
	}
	ctx.Err, ctx.HasErr = result.GetLeft()
	return nil, false
}
