# Stepping a session

[Advance.tla](Advance.tla) models two owners calling [`Advance`](../step.go#L27)
independently. It uses the protocol from [the FIFO test](../property_test.go#L18)
with five payloads. The sender repeats `SelectL` and `Send` five times, then
ends the stream with `SelectR`. The receiver calls `Offer` for each choice
and `Recv` on each left branch.

The [choice and data queues](../session.go#L120-L123) each hold
[four items](../session.go#L17). If the sender runs alone, both queues fill.
On the fifth `SelectL`, `Advance` returns `iox.ErrWouldBlock` and the same
suspension. One `Offer` frees a choice slot, so the retry succeeds. The
fifth `Send` still needs a `Recv` to free a data slot.

One successful call takes two model steps. [Dispatch](../step.go#L32)
changes the queue, then [resumption](../step.go#L37) runs the local
continuation. The peer can finish its `Offer` before the sender returns
from `Advance`.

TLC checks four properties.

- `Once` checks each role's committed operations against the stream. Only
  the current call may have committed without finishing its resumption.
- `FIFO` checks that each lane holds exactly the sent items the peer has
  yet to consume, in order and within capacity.
- `Backpressure` checks that either unfinished role can step while its
  peer pauses. A ready dispatch enters resumption. Resumption finishes
  regardless of queue availability. A refused dispatch leaves the entire
  state unchanged.
- `Finished` checks that both roles finish under weak fairness. Each role
  that remains able to make progress eventually takes a state-changing
  step. This assumes the owners retry and callbacks return.

The model treats queue operations as atomic and identifies each suspension
by role and position. Each owner can dispatch only its current live
suspension. A [Go test](../step_test.go#L378) checks that a successful
send consumes its suspension and a blocked receive leaves its suspension
available for discard. Other tests check suspension identity on retry for
[receives](../step_test.go#L201), [sends](../step_test.go#L258) and
[selections](../step_test.go#L309).

The model stops at the final offer. It omits local close, errors,
cancellation and the Go memory model. A separate [Go test](../property_test.go#L52)
checks that the peer can still receive queued payloads in order after
the sender throws.

## Run

From this directory, use Java and [TLA+ tools v1.7.x](https://github.com/tlaplus/tlaplus/releases).

```sh
java -cp /path/to/tla2tools.jar tlc2.TLC -config Advance.cfg Advance.tla
```

The [workflow](../.github/workflows/tla.yml) checks model, configuration
and workflow changes on pull requests to `main` and pushes to `main`.
It also supports manual runs.

To see why a refusal counts as a step, replace the sender's
`THEN UNCHANGED vars` with `THEN FALSE` in a scratch copy. The sender can
no longer return when the queue fills. TLC reports the violation even
though the receiver could make room and let the stream finish.
