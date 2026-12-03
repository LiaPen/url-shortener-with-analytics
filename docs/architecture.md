# Architecture

## The shape

Three packages, one direction of dependency: `cmd/app` → `internal/api` →
`internal/links`.

- `cmd/app` starts the process: opens the store on the data file, builds the
  handler, runs the HTTP server on :8080 and shuts it down cleanly on SIGTERM.
- `internal/api` is the HTTP layer. It decodes JSON, calls the store, and maps
  the result or error to the contract's status code and error shape
  (`writeStoreError` is the single place where errors become status codes).
- `internal/links` holds the data and the rules: validation, code generation,
  collision handling, visit counting, and writing every change to disk.

A redirect, from request to response: Go's `ServeMux` matches `GET /{code}`
(literal routes like `/health` and `/links` are more specific and win) →
`redirect` validates the code's format (malformed → 400) →
`Store.Resolve` takes the mutex, looks the code up in a map (missing → 404),
appends a `visit` line to the data file, increments `Visits`, sets
`LastVisitAt`, releases the mutex → `http.Redirect` writes `302` with the
`Location` header.

If it were too slow, the first thing to look at is the file write inside the
lock: every redirect waits for it, and all redirects queue on the same lock.

## The data

One `Link` per code: id, code, url, created_at, visits, last_visit_at. While
the program runs they live in a `map[string]*Link` keyed by code, guarded by
one `sync.Mutex`, plus a `nextID` counter.

On disk there is one append-only file, `/data/links.jsonl` in the container
(`DATA_FILE` overrides it; `data/links.jsonl` when run with `go run`). Each
line is one event: `create`, `delete` or `visit`. At startup the store reads
the file from the top and replays every event, which rebuilds the map, the
visit counts and `nextID`. **Links and visits survive a restart.** `/reset`
empties the map, empties the file and sets `nextID` back to 1.

A crash in the middle of a write leaves half a line at the end of the file;
that last line is ignored at startup. A bad line anywhere else stops the
start-up, because starting with half the data would hide the damage.

## Decisions

1. **One mutex around check-and-insert, not "check, then insert".** Looking up
   whether a code is free and storing the new link happen inside the same
   locked section, so two simultaneous requests for the same custom code give
   one `201` and one `409`; a test runs 50 at once to show it. Rejected: a
   `sync.Map` or a read-write lock, which make the lookup cheaper but leave a
   gap between the check and the insert unless I add the lock back anyway.

2. **Generated-code collisions are retried, not assumed away.** A generated
   code is 7 random characters from 64 (crypto/rand), about 4.4·10¹² values.
   If it is already taken, or is a reserved word like `version`, the store
   draws again, still under the lock, up to 10 times, then fails with `422`
   rather than looping forever. Rejected: deriving the code from a hash of the
   URL (same collisions, plus the same URL always gets the same code) and a
   counter encoded in base 64 (no collisions, but codes become guessable).

3. **The visit is counted and written to the file before the redirect is
   sent.** A client that received a `302` has been counted, and a stats read
   never counts. There is no `fsync` per click: the line reaches the
   operating system, so it survives the process dying, but a power cut can
   lose the last few clicks. Rejected: counting in a background goroutine
   through a channel, which is faster but loses the clicks still in the
   channel if the process dies; and an `fsync` on every redirect, which would
   put a disk flush in somebody else's page load.

4. **An append-only log file, not a database.** Rejected: SQLite, which is
   safer and supports queries but needs a cgo or third-party driver for a map
   that fits in memory anyway; and rewriting one JSON file of all links on
   every change, which makes each redirect cost proportional to the number of
   links.

5. **A deleted code is gone and can be taken again.** After `DELETE`, the code
   answers `404` exactly like one that was never created, and a new `POST`
   may claim it (with a new id and zero visits). Rejected: keeping deleted
   codes reserved, or answering `410 Gone`. That would stop an old short link
   from silently pointing somewhere new, but the contract has no `410` and
   defines `404` as "no such thing", which is what a deleted link is. The
   cost: someone who saved the old short link may land on a different site.

Also: the words `health`, `version`, `reset` and `links` are reserved and
refused as codes, because the router would never send them to the redirect.

## What is not built yet

- **Compacting the data file.** The file only grows, because every visit adds
  a line, so start-up gets slower over time. The fix is to rewrite the current
  state as a fresh file now and then; not needed at the size of this project.
- **Load measurement.** Redirect latency has not been measured, so the claim
  above about what to optimise first is reasoning, not a measurement.