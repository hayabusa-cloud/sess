// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

// Package sess runs two-party protocols over bounded in-memory queues.
// Each role describes one peer's actions on an [Endpoint] as typed effects
// in [code.hybscloud.com/kont].
//
// # Roles
//
// Pair each [Send] with a [Recv] and each [SelectL] or [SelectR] with an
// [Offer]. The caller matches the order of operations on every branch.
// For each received value v, the type assertion v.(T) must succeed.
// An interface payload must carry a concrete dynamic type.
//
// Use [SendThen], [RecvBind] and [CloseDone] to compose a Cont role with
// Go functions. Expr constructors such as [ExprRecvBind] represent the
// remaining work as explicit frames. Build fused expressions afresh for
// each run, including any shared suffix. [Reify] and [Reflect] convert
// between representations. [Loop] and [ExprLoop] express repetition.
//
// # Execution
//
// [Run] and [RunExpr] create a pair and drive both roles on the calling
// goroutine. Once one role finishes, its peer can drain queued messages.
// The runner panics if every unfinished role waits on a queue for a full
// round without progress. For example, two initial receives cannot make
// progress. [Exec] and [ExecExpr] drive one endpoint and can wait for
// an independent peer.
//
// To schedule a role yourself, call [code.hybscloud.com/kont.Step] for
// Cont or [Step] for Expr. A nil suspension means the result is final.
// Otherwise, [Advance] tries one session operation. On success it consumes
// the suspension and returns the next suspension or the final result.
//
// Each direction has separate four-slot FIFO queues for payloads and
// choices. On [code.hybscloud.com/iox.ErrWouldBlock], keep the same
// suspension. Retry after the peer makes progress on the corresponding
// queue. For example, [Offer] can free space for a selection, while
// [Recv] can free space for a send. The transport never returns
// [code.hybscloud.com/iox.ErrMore].
//
// # Ownership
//
// Give each endpoint and each pending suspension one owner at a time.
// Serialize attempts with discard. [Close] is local. Retire that endpoint
// after closing it. Send an explicit end marker if the peer needs one.
//
// A successful send enqueues the value. Before reusing shared storage,
// wait for the peer to acknowledge its last use. To delegate an endpoint,
// send its pointer. The receiver takes ownership on dequeue.
//
// # Errors
//
// Use [Local] for a fallible operation within a role. Right resumes the
// role with the reply. Left raises a typed error. A custom DispatchError
// can also finish the role with a final Left or Right.
//
// To schedule these operations, use [StepError] with an Expr role or
// [Reify] a Cont role first. [AdvanceError] returns a final Left for a
// matching uncaught throw.
//
// [RunError] and [RunErrorExpr] stop at the first final Left. Check the
// third result first. A non-nil pointer holds the error, even when the
// error itself is nil. The runner keeps a completed peer's Right result.
// If the peer is still pending, the runner discards its suspension. The
// peer's zero-value [code.hybscloud.com/kont.Either] also reports Left.
package sess
