---
id: 011
title: "A store can be written one element at a time"
labels: [wayfinder:build]
parent: 010
status: closed
assignee:
blocked-by: []
---

## What to build

`store` gains `Sink`, an interface of the three `Put` methods which
`MemTransaction` already has and which both existing loaders already call.
It is the write counterpart of `store.Transaction`: it sits above the
backend and below the readers, so that a reader writes to an in-memory store
or to a database with no special case.

`store/boltstore` gains an entry point which writes a database one element
at a time through that interface. The database it makes is the database
`Create` makes: no reader can tell which one wrote it. `Create` stays, and
becomes a thin caller of the new form, because it is the convenient shape
when the data is in memory, which is every test in the repository.
`LoadOSMXML` and `store.Load` keep their signatures and become one-line
callers as well, so that no test call site changes.

Two rules the doc comment must carry, in different sentences so that each
one can be tested alone:

- **Ascending order is a hint, not a requirement.** This is the rule of
  `store.Selection` from the other side: with `Selection`, "read too much"
  is always correct; here, "insert out of order" is always correct. Only the
  file size and the write time depend on the order.
- **Faults are deferred.** The three write methods return no error. The
  first fault is kept and is reported when the writer closes. The precedent
  is `boltstore.Tx`, which keeps a decode fault and reports it at `Err`, for
  the same reason: the interface has nowhere to put an error.

This ticket is about correctness alone. The batch constant and the index
buffers are ticket
[The writer at country scale](012-writer-at-scale.md), and they may change
only the size and the speed of what this ticket makes.

Source: `SPEC-nz-ingest.md`, "The streaming writer" and "The sink". User
stories 12, 14, 15, 16, 17, 18.

## Acceptance criteria

- [x] `store.Sink` names the three `Put` methods, and `MemTransaction`
      satisfies it with no change to its methods
- [x] `store/boltstore` writes a database through a `Sink` with no source
      held in memory
- [x] `Create`, `LoadOSMXML` and `store.Load` keep their signatures, and no
      existing test call site changes
- [x] `storetest.Run` passes over a database the streaming writer built
- [x] The 503 `engine` cases run a third time over a streaming-written
      database, copying `engine/boltstore_test.go` exactly; not one expected
      file moves
- [x] The same small extract, loaded sorted and loaded shuffled, gives two
      databases which are identical through the conformance suite — element
      for element, tag for tag. Size and time may differ
- [x] A deferred write fault is reported at close, and a test pins it
- [x] The doc comment states the ordering hint and the deferred fault, each
      in its own sentence
- [x] `go build ./...`, `go vet ./...`, `go test ./...` clean
- [x] A `PLAN.md` status entry, with every divergence written down

## Blocked by

None - can start immediately.

## Resolution

`store.Sink` is the three `Put` methods, and `boltstore.Writer` is its
second implementation. `Create` is now a `Writer` filled from a source
already in memory, and `LoadOSMXML` and `store.Load` are the new
`ReadOSMXML` and `ReadSnapshot` into a `MemTransaction`, so no test call
site changed. `engine/writer_test.go` runs the whole corpus a third time
over a database built with no `MemTransaction` anywhere in the chain, and
not one expected file moved.

The review of the work found two faults, both fixed here:

- `recBuf.add` accepted a record of the wrong size and corrupted every
  record after it silently, because the buffer has no delimiters. It panics
  now, and `writer.go`'s comment no longer claims a check which no code
  performed.
- A second `Close` worded the same fault differently from the first. Both
  are wrapped with the file name now.

The record is `PLAN.md`, "The streaming writer — `store.Sink` and
`boltstore.Writer`".
