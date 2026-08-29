# The local-markdown tracker

This repository has no issue tracker, so wayfinder's map and its tickets live
here as files.

- `map-<id>-<slug>.md` — a map, labelled `wayfinder:map`.
- `tickets/<id>-<slug>.md` — a ticket, a child issue of the map named in its
  frontmatter.

Each file starts with a small frontmatter block. The fields are the tracker
operations:

| field | meaning |
|---|---|
| `id` | the identity, unique across maps and tickets |
| `title` | the **name**: refer to a map or a ticket by this, never by its id |
| `labels` | `wayfinder:map`, or one `wayfinder:<type>` for a ticket |
| `parent` | the map a ticket belongs to |
| `status` | `open` or `closed` |
| `assignee` | the claim; empty means unclaimed |
| `blocked-by` | ids of tickets that must close first; the native blocking edge |

**The frontier** is every ticket with `status: open`, an empty `assignee`, and
every id in `blocked-by` closed.

```sh
# the frontier, by hand
grep -l "status: open" .wayfinder/tickets/*.md
```

A ticket is resolved by appending a `## Resolution` section to its file,
setting `status: closed`, and adding one line to the map's Decisions so far.
