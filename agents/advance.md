# Schedule one operation

Start a Cont role with `kont.Step(role)` or an Expr role with `sess.Step(role)`. A nil suspension means the result is final. Otherwise, `sess.Advance(ep, h)` tries the pending operation once.

| Outcome | Next action |
|---|---|
| `iox.ErrWouldBlock` | Keep `h`. Give the peer a turn on the same queue. |
| `err == nil` and `next != nil` | Continue with `next`. The old suspension is consumed. |
| `err == nil` and `next == nil` | Use the result. The role has finished. |

Each direction has separate payload and choice queues. A blocked `Recv` needs a peer `Send`. A blocked `Offer` needs a peer selection. When a queue fills, the peer must perform the matching receive or offer. Across several pairs, make sure that peer can reach the operation that frees space. [Follow the fifth item through both queues](../example_test.go#L33).

For typed errors, begin with `sess.StepError[E](expr)` or `sess.StepError[E](sess.Reify(role))`. Use `sess.AdvanceError[E]` for each attempt. A matching uncaught throw finishes the role with `Left`. Interpret the `Either` only when the suspension is nil.

## Integrate a driver

Call `Advance` directly when only queue availability matters. For socket input, let the adapter decode and send the value through the peer endpoint before retrying the receive. A backend completion alone leaves the session queue unchanged.

If permission depends on earlier events, update the `tempo` state and use `cove.CheckSuspension` before each attempt. On refusal, retain the original suspension for retry or discard. On success, pass the view’s `Suspension` to `Advance` while the requirement holds through resumption. Recheck on retry.

Serialize attempts and discard. To abandon a live suspension, call `h.Discard()` once. A queue operation takes effect before resumption. Discarding a successor leaves earlier transfers intact.

```sh
GOWORK=off go test -timeout=120s -run '^(ExampleAdvance|ExampleAdvance_backpressure|TestAdvanceAffine|TestAdvanceErrorWouldBlock|TestStepErrorThrow)$' -v .
```
