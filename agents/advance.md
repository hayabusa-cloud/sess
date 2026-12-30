# Schedule one operation

Start a Cont role with `kont.Step(role)` or an Expr role with `sess.Step(role)`. A nil suspension means the result is final. Otherwise, `sess.Advance(ep, h)` tries the pending operation once.

| Outcome | Next action |
|---|---|
| `iox.ErrWouldBlock` | Keep `h`. Give the peer a turn on the same queue. |
| `err == nil` and `next != nil` | Continue with `next`. The old suspension is consumed. |
| `err == nil` and `next == nil` | Use the result. The role has finished. |

Each direction has separate payload and choice queues. A blocked `Recv` needs a peer `Send`. A blocked `Offer` needs a peer selection. When a queue fills, the peer must perform the matching receive or offer. Across several pairs, make sure that peer can reach the operation that frees space. [Follow the fifth item through both queues](../example_test.go#L33).

For typed errors, begin with `sess.StepError[E](expr)` or `sess.StepError[E](sess.Reify(role))`. Use `sess.AdvanceError[E]` for each attempt. Read the `Either` only when the suspension is nil. In the [receive and retry example](../example_test.go#L99), the receive succeeds with `err == nil` and leaves a pending `Throw`. The next call handles the throw and returns the final `Left`.

## Custom error operations

Use [`sess.Local[E, A]`](../local_test.go#L16) when the operation can supply a reply of type `A` or raise an error of type `E`. When the role starts with `Local`, `StepError` exposes the request without running `Eval`. `AdvanceError` calls `Eval` once. A `Right` resumes the continuation, which can [return a different type](../local_test.go#L45). A `Left` raises the error.

Implement `DispatchError` directly when the operation needs the error context or can end the role early. Return `(reply, true)` to resume with `A`. Return `(answer, false)` to finish with a `kont.Either[E, R]`, where `R` is the result type of the computation being handled. A nil answer means `Left` of the zero value of `E`. Setting `HasErr` takes precedence over either return.

For direct error dispatch, `AdvanceError`, `RunError` and `RunErrorExpr` use a fresh `kont.ErrorContext` per operation. `ExecError` and `ExecErrorExpr` use one per call. Keep state needed across operations in the role.

With `kont.CatchError`, the driver sees [one pending `kont.Catch`](../error_test.go#L886). `AdvanceError` runs the body and any recovery in one step. A terminal `Left` in the body starts recovery. Each branch runs under its own `kont.RunError` and shares one context across its direct operations. Keep a lookup outside the catch if the driver must check permission for that lookup separately.

## Integrate a driver

Call `Advance` directly when only queue availability matters. For socket input, let the adapter decode and send the value through the peer endpoint before retrying the receive. A backend completion alone leaves the session queue unchanged.

If permission depends on earlier events, import `code.hybscloud.com/cove/step`. Pair the latest `tempo` observation with the pending suspension using `v := step.Observe(ctx, h)`. Check `v.PendingIf(allowed)` before each attempt. On refusal, keep `h` for retry or discard. On success, call `Advance(ep, h)` while the condition holds through resumption. Refresh the observation on retry.

Serialize attempts and discard. To abandon a live suspension, call `h.Discard()` once. A queue operation takes effect before resumption. Discarding a successor leaves earlier transfers intact.

```sh
GOWORK=off go test -timeout=120s -run '^(ExampleAdvance|ExampleAdvance_backpressure|ExampleAdvanceError|TestAdvanceAffine|TestAdvanceError(WouldBlock|CatchStepping|CatchContexts)|TestStepErrorThrow|TestErrorContextLifetime|TestLocalReplyAcrossRoleTypes|TestLocalNilReply)$' -v .
```
