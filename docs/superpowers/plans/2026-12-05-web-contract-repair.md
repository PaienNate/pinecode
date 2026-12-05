# Web contract parity repairs

Reproduction: two createApi instances share transport; long SSE connections replay a handshake; admissions block until completion; tool results create assistant steps; descending history loses results; revert and compaction do not carry the facts the reducer needs. The read-only audit compared OpenCode 793fe4fd05, current Go registrations, live SSE and the actual adapter request bytes.

## Task 1: Transport isolation, tagged failures and cancellation
Interleave clients A and B; verify request URL, Authorization, fetch, signal and the tagged session ID. Verify adapter input types against generated operations.

## Task 2: Event connection and active snapshot
Test one handshake, keepalives without a business event, slow reader disconnect and live run snapshots.

## Task 3: Prompt admission
Test admission before completion, durable queue controls and payload delivery independently of the initiating HTTP request.

## Task 4: Step lifecycle and history
Test tools followed by another model response, ordered timestamps, descending pages and durable tool content.

## Task 5: Revert and compaction
Test timeline, pending membership and compaction completion across live and historical reads.

## Task 6: File transport and unsupported operations
Test real file bytes, scoped paths, non-successful unsupported mutations and UI fallback.

## Task 7: Integration
Verify Go and frontend checks, fresh generated artifacts, HTTP, SSE and browser behavior.
