# overpass-go

`overpass-go` is a Go implementation of the Overpass API query execution engine.
It provides a library and command-line tools for OpenStreetMap data.

## Quick start

```sh
# Load a PBF extract into a bbolt database.
go run ./cmd/overpass -data nz.osm.pbf -index nz.osm.pbf.db -v

# Start the local interpreter service.
go run ./cmd/overpass-server -data nz.osm.pbf.db

# Send an Overpass QL query.
curl -X POST \
  -d '[out:json][timeout:25];way(around:1000,-43.5320,172.6362)[highway];out geom;' \
  http://localhost:8080/api/interpreter
```

## Overpy acceptance

This manual acceptance check uses only the local server. It does not run from
Go tests. Build a database from the checked-in interpreter fixture, start the
server in a separate terminal, then run the pinned client:

```sh
go run ./cmd/overpass -data interpreter/testdata/small.osm -index /tmp/overpy-small.db
go run ./cmd/overpass-server -data /tmp/overpy-small.db -listen 127.0.0.1:8080

python3 -m venv /tmp/overpy-acceptance-venv
/tmp/overpy-acceptance-venv/bin/python -m pip install -r acceptance/overpy/requirements.txt
/tmp/overpy-acceptance-venv/bin/python acceptance/overpy/run.py
```

The final command sends JSON and XML queries to
`http://127.0.0.1:8080/api/interpreter`. Use `--url` to select another local
server address. Dependency installation can use a package cache or other
local package source; the runner contacts only the server URL.

## Live differential

Run the local server with the frozen database before this command. The command
contacts the public service only when you run it. It checks the PBF identity
before it sends semantic queries and saves artifacts for failures and known
absences.

```sh
# Use the frozen PBF that is named in the manifest.
go run ./cmd/overpass-diff \
  -data nz.osm.pbf \
  -local-url http://127.0.0.1:8080/api/interpreter \
  -public-url https://overpass-api.de/api/interpreter
```

## Continuous integration

Run the complete local CI gate with one command:

```sh
./ci.sh
```

The script builds, vets, lints, and tests all packages. It runs the pinned
golangci-lint v2.13.2 suite for duplication, function length, and
maintainability. Go downloads the pinned linter on the first run. The script
measures repository-wide statement coverage and requires
at least 85%. Successful steps produce one summary line. A failed step prints
the end of its log. Complete logs and the coverage profile are in `.ci/`.

Use `CI_COVERAGE_MIN` only to test a proposed coverage threshold. Do not lower
the normal gate to make a change pass.
