# Transfer ownership

A successful send puts the value in the peer’s queue. Decide what the sender may still access and what event permits reuse.

## Shared storage

A sent slice still refers to the same backing array. Let the receiver finish using it or copy the bytes, then send an acknowledgment. Wait for that reply before overwriting the buffer. In [the buffer example](../example_test.go#L16), the receiver saves `"ping"` before the sender writes `"pong"`.

## Delegating another endpoint

Send a `*sess.Endpoint` over a separate session. Stop using the delegated endpoint before handing it off and arrange for its receiver to run.

| Event | Owner of the delegated endpoint |
|---|---|
| Send returns `iox.ErrWouldBlock` | The sender retains it and can retry the same suspension. |
| Send enqueues the pointer | The endpoint is in transit until dequeue. |
| Receive dequeues the pointer | The recipient can use it with its original peer. |

The recipient may dequeue before the sender’s `Advance` returns. Plan how to finish or recover an in-flight handoff if either role stops. Local `Close`, discard and paired abort leave prior queue actions intact.

[Follow the delegated endpoint](../deleg_test.go#L15) through its first message.

```sh
GOWORK=off go test -timeout=120s -run '^(ExampleRun|ExampleEndpoint_delegation|TestDelegStepping|TestDelegThreePartyChain)$' -v .
```
