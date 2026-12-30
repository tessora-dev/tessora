# Revision 3 transition catalog

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


The closed event body definitions are in contracts/history-event.schema.json. LIVE denotes an ACTIVE run. ANY includes terminal runs. SAME leaves the aggregate state unchanged. A task row starts BLOCKED on materialization. Each occurrence has its own event ID.

| Kind | Aggregate | From | To | Body fields | Commit requirement |
|---|---|---|---|---|---|
| RunStarted | run | NONE | ACTIVE | release input | Validate pinned lock and start receipt |
| TaskReady | task | BLOCKED | READY | task node generation | Consume unique dependencies and set overall clock once |
| TaskQueued | task | READY | QUEUED | task dispatch deadline | Reserve capacity and append work outbox |
| QueueExpired | task | QUEUED | READY | task dispatch | Close unclaimed dispatch and return holds before overall cutoff |
| AttemptClaimed | task | QUEUED | RUNNING | task dispatch epoch session leaseUntil deadline | Verify placement and claim once |
| AttemptLost | task | RUNNING | RETRY_WAIT | task epoch due reason | Fence retryable loss and arm timer |
| ResultAccepted | task | RUNNING | RESULT_PENDING | task epoch message content | Persist inbox and release execution capacity |
| RecoveryAccepted | task | INCIDENT | RESULT_PENDING | task epoch incident evidence output | Independent adoption of confirmed bytes |
| TaskSucceeded | task | RESULT_PENDING | SUCCEEDED | task epoch output | Commit verified output and emit outgoing tokens |
| RetryScheduled | task | RESULT_PENDING | RETRY_WAIT | task epoch due reason | Apply retryable failure once |
| RetryDue | task | RETRY_WAIT | READY | task epoch | Consume retry timer once |
| TaskBlocked | task | READY,QUEUED,RUNNING,RESULT_PENDING,RETRY_WAIT | INCIDENT | task reason loss? | Close dispatch and open incident on exhaustion |
| RecoveryScheduled | task | INCIDENT | RETRY_WAIT | task due incident | Authorized safe recovery with allowance |
| TaskCancelled | task | BLOCKED,READY,QUEUED,RUNNING,RESULT_PENDING,RETRY_WAIT,INCIDENT | CANCELLED | task | Fence outstanding work and release holds |
| TokenEmitted | graph | LIVE | SAME | source target generation content | Insert one successful edge token |
| JoinFired | graph | LIVE | SAME | node generation output | Consume frozen predecessor set atomically |
| MapFrozen | graph | LIVE | SAME | node generation content | Pin validated input manifest |
| ChildStarted | graph | LIVE | SAME | node generation child item | Persist one scoped child link |
| ChildCompleted | graph | LIVE | SAME | node generation child item output | Accept one verified child output |
| MapCompleted | graph | LIVE | SAME | node generation output | Commit ordered result manifest |
| TimerArmed | graph | LIVE | SAME | owner timer generation due | Persist one durable wakeup |
| TimerFired | graph | LIVE | SAME | owner timer generation | Consume current due row once |
| ContinuationQueued | graph | LIVE | SAME | owner generation | Persist immediate continuation timer |
| RunWaiting | run | ACTIVE | WAITING | reason | No runnable work remains |
| RunAwakened | run | WAITING | ACTIVE | reason | Matching durable wakeup |
| SuspendRequested | run | ACTIVE,WAITING | SUSPENDING | actor | Stop admission |
| RunSuspended | run | SUSPENDING | SUSPENDED | actor | All attempts drained |
| RunResumed | run | SUSPENDED | ACTIVE | actor | Authorized resume and recheck deadlines |
| RunCancelled | run | ACTIVE,WAITING,SUSPENDING,SUSPENDED | CANCELLED | actor | Cancel tasks and retain reconciliation obligations |
| RunFailed | run | ACTIVE | FAILED | reason | Irrecoverable execution failure after fencing |
| RunCompleted | run | ACTIVE | COMPLETED | output outcome | Commit end projection and terminal outcome |
| EffectObserved | audit | ANY | SAME | - | Import committed effect version |
| IncidentOpened | audit | ANY | SAME | - | Open scoped blocker |
| IncidentClaimed | audit | ANY | SAME | - | Assign eligible owner |
| IncidentResolved | audit | ANY | SAME | - | Store authority and decision |

The event catalog contains the closed reasons for every reason-bearing event. Use the matching enum in the history schema. All initial edges precede the first readiness event. Use acceptance/golden-matrix.json for trace selection and docs/conformance.md for external interventions.


## Frozen core addendum

RecoveryAccepted is exclusive to the 0.4.7 catalog. It moves INCIDENT to RESULT_PENDING under adoption authority, with task, original epoch, incident, evidence and output. Require IncidentResolved and any necessary RunAwakened first. The task may then succeed exactly once. See recovery.md for guards.
