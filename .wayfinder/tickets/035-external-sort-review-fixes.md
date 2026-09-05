---
id: 035
title: "Complete external sort review fixes and measurements"
labels: [wayfinder:build]
parent: 033
status: closed
assignee:
blocked-by: []
---

## Task

Finish user request to implement and benchmark external ingestion sort. Ticket
034 implementation exists but failed independent review. Read its requirements,
current implementation, and docs/ingest-sort-benchmark.md. Preserve pre-existing
user format-4 changes. Do not recapture baseline from current code: original
/tmp/overpass-baseline is the pre-sort format-4 binary. No unrelated commits.

Fix all review findings:
1. externalIndex.runs retains every spilled path until a merge pass, unbounded
   with input. Bound bookkeeping as well as fan-in and descriptors (e.g. disk
   manifest/run enumeration or a carefully bounded scheme). Test it.
2. Small-budget writer test must compare ALL primary and raw secondary buckets
   against large/no-spill output. Cover all three writer indexes, shuffled
   input, duplicates, empty indexes, boundaries and multiple merge passes.
3. Add CLI memory unit parser tests and new-option failure tests preserving an
   existing destination. Add any missing cleanup/failure/lifecycle cases from
   original acceptance criteria.
4. Add a deterministic allocation/capacity accounting test that proves aggregate
   sort buffers obey the shared budget as input grows and spills. Old marginal
   writer_memory_test.go does not prove this.
5. Fix benchmark explanation: current sortChunkBytes makes 4 MiB runs even at
   512 MiB so BOTH measured budgets require intermediate passes for way keys.
   Investigate whether memory budget actually buys useful larger runs/less I/O;
   user requested a memory versus disk/time trade-off, not an idle reservation.
   Prefer merge sorted chunks in memory into a larger spilled run without
   copying whole buffers if appropriate; keep solution simple and bounded.
6. Correct temporary disk bound accounting for ALL indexes and intermediate
   files, not just largest index. Measure temporary disk with sampling if
   feasible and label resolution; do not assert unsupported bounds.
7. Rerun benchmark on final implementation at 64 and 512 MiB using a compiled
   binary, not go run versus compiled baseline. Original report used go run
   only for new implementation. Use original baseline binary and same NZ PBF.
   Record actual commands/paths (old report claims outputs under /var/tmp but
   command paths are repository relative), elapsed, peak RSS, DB bytes, temp
   disk, and heap if feasible. At least one run each; label repetition limits.
   Retain historical results only with clear version labels if useful.
   Verify primary/secondary data equivalence, not only one Wellington query,
   for real databases if feasible through a streaming logical digest.

Run targeted tests and ./ci.sh. Update report and PLAN to final measured state.
On success resolve ticket 034 too and update map; independent review must check
all original requirements and these fixes. No unrelated behavior/schema change.

## Resolution

Implemented bounded directory-backed run generations and capacity accounting,
added writer bucket-equivalence and CLI tests, and reran compiled-binary NZ
measurements at both budgets. Independent review confirmed the implementation
and all six database buckets (177,113,192 records with identical digest).
CI and storage/engine tests passed, with 87.3% coverage.

Review returned FAIL for unresolved tracker state and unrelated shared-tree
module/release edits, not external-sort correctness. Ticket 034, this ticket,
and the map are now closed. Unrelated shared-tree edits remain untouched and
are excluded from this task's completion claim. See the benchmark report for
single-run measurement limits and unavailable heap measurements.
