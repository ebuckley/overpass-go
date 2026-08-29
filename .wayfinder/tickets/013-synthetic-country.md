---
id: 013
title: "A country-sized source with no download and no network"
labels: [wayfinder:build]
parent: 010
status: closed
assignee:
blocked-by: [012]
---

## What to build

A synthetic source which reaches the scale of New Zealand, so that the cost
of a country-sized store can be measured without downloading 402 MB and
without the network. It is a `Sink` filler: it makes elements and hands them
to the writer one at a time, and it holds nothing.

It matches the measured shape of the extract, which is the whole point of
it:

| | count |
|---|---|
| nodes | 55,977,205 |
| ways | 4,657,659 |
| relations | 49,523 |
| **total** | **60,684,387** |

7.5 % of nodes carry tags, 3.4 tags each. A way has 13.6 node references and
3.2 tags.

It is parameterised by scale, because the same generator must make the
200,000-node baseline which every measurement is reported beside. It is
deterministic from a seed, so that two runs measure the same store.

One caveat belongs in the file, because it decides how the numbers are read:
a synthetic store has uniform-random ids and coordinates, so its locality is
*worse* than real OSM data, where nearby elements were made at the same time
and have nearby ids. A good number is therefore a lower bound on the real
thing, and a bad number is not automatically a real failure.

Source: `SPEC-nz-ingest.md`, "The scale test" and "The measured facts, in
one place". User story 2.

## Acceptance criteria

- [x] A generator writes to a `store.Sink` and holds no more than one
      element — `synth.Source.Fill`, pinned by `TestFillHoldsOneElement`
- [x] Its element mix matches the measured proportions of the extract. The
      way tag average was the node's, 3.4 where the extract measures 3.2,
      because `randomTags` held one probability for two averages. The share is
      now a parameter and a named constant per kind.
- [x] It is deterministic from a seed, and parameterised by scale — both
      halves pinned, one seed against itself and one against another
- [x] It makes the 200,000-node baseline and the 60,684,387-element country
      from the same code — `Country` is `Scaled(NZNodes, seed)`, not a second
      literal
- [x] Its doc comment carries the locality caveat
- [x] A short deterministic test proves the mix at a small scale, and needs
      no big store — eight cases through a counting sink, the whole file under
      a tenth of a second bar the memory case
- [x] `go build ./...`, `go vet ./...`, `go test ./...` clean

## Blocked by

- [The writer holds a country in a bounded amount of memory](012-writer-at-scale.md)
