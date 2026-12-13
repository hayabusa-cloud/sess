---------------------------- MODULE Advance ----------------------------
EXTENDS Naturals, Sequences

\* Each left label introduces one payload. The final right label ends the stream.
Stream == <<"L", "1", "L", "2", "L", "3", "L", "4", "L", "5", "R">>
Roles == {"sender", "receiver"}
Lanes == {"choice", "data"}
Capacity == 4
Lane(x) == IF x \in {"L", "R"} THEN "choice" ELSE "data"
OnLane(s, k) == SelectSeq(s, LAMBDA x : Lane(x) = k)

VARIABLES queues, committed, resumed, resuming
vars == <<queues, committed, resumed, resuming>>

Init == /\ queues = [k \in Lanes |-> <<>>]
        /\ committed = [r \in Roles |-> <<>>]
        /\ resumed = [r \in Roles |-> 0]
        /\ resuming = [r \in Roles |-> FALSE]

\* The queue operation takes effect before the local continuation finishes.
Commit(r, x) ==
    /\ committed' = [committed EXCEPT ![r] = Append(@, x)]
    /\ resuming' = [resuming EXCEPT ![r] = TRUE]
    /\ UNCHANGED resumed

Dispatch(r) ==
    LET x == Stream[resumed[r] + 1]
        k == Lane(x)
    IN IF r = "sender"
       THEN IF Len(queues[k]) = Capacity
            THEN UNCHANGED vars
            ELSE /\ queues' = [queues EXCEPT ![k] = Append(@, x)]
                 /\ Commit(r, x)
       ELSE IF queues[k] = <<>>
            THEN UNCHANGED vars
            ELSE /\ queues' = [queues EXCEPT ![k] = Tail(@)]
                 /\ Commit(r, Head(queues[k]))

Resume(r) ==
    /\ resumed' = [resumed EXCEPT ![r] = @ + 1]
    /\ resuming' = [resuming EXCEPT ![r] = FALSE]
    /\ UNCHANGED <<queues, committed>>

Advance(r) ==
    /\ resumed[r] < Len(Stream)
    /\ IF resuming[r] THEN Resume(r) ELSE Dispatch(r)

Done == \A r \in Roles : resumed[r] = Len(Stream)
Next == (\E r \in Roles : Advance(r)) \/ (Done /\ UNCHANGED vars)
Spec == Init /\ [][Next]_vars /\ \A r \in Roles : WF_vars(Advance(r))

\* Only the current call may have committed without completing its resumption.
Once == \A r \in Roles :
    /\ Len(committed[r]) = resumed[r] + (IF resuming[r] THEN 1 ELSE 0)
    /\ committed[r] = SubSeq(Stream, 1, Len(committed[r]))

FIFO == \A k \in Lanes :
    /\ Len(queues[k]) <= Capacity
    /\ OnLane(committed.sender, k) = OnLane(committed.receiver, k) \o queues[k]

\* Dispatch and Resume take separate steps. Only a refusal leaves the phase unchanged.
Backpressure == \A r \in Roles :
    resumed[r] < Len(Stream) =>
        LET n == Len(queues[Lane(Stream[resumed[r] + 1])])
            ready == IF r = "sender" THEN n < Capacity ELSE n > 0
        IN /\ ENABLED Advance(r)
           /\ IF resuming[r] \/ ready
              THEN ~ENABLED (Advance(r) /\ UNCHANGED resuming[r])
              ELSE ~ENABLED <<Advance(r)>>_vars

Finished == <>Done
========================================================================
