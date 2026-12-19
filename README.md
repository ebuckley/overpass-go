# overpass-go

`overpass-go` is a Go implementation of the Overpass API query execution engine.
It provides a library and command-line tools for OpenStreetMap data.

## Install

Download an archive from [GitHub Releases](https://github.com/ebuckley/overpass-go/releases).
Each platform archive contains `overpass`, `overpass-server`, and `overpass-diff`.
Linux and macOS use `.tar.gz`; Windows uses `.zip`. Builds are available for
amd64 and arm64. Extract the archive, verify it against `checksums.txt`, and
put the commands on your PATH. No Go installation is required.
Run `overpass-diff` from the extracted directory or set `-manifest` to the
included `cmd/overpass-diff/nz-manifest.json` file.

To install from source with Go (see `go.mod` for the required version):

```sh
go install github.com/ebuckley/overpass-go/cmd/overpass@main
go install github.com/ebuckley/overpass-go/cmd/overpass-server@main
go install github.com/ebuckley/overpass-go/cmd/overpass-diff@main
```

Use a release tag instead of `main` to pin a version. After the first stable
release, `@latest` selects the latest stable version.

Run `nix develop` or `nix-shell` for a development shell with Go, OpenTofu,
and the Oracle Cloud CLI. See the [OCI stack](infra/oci/README.md) for the
Sydney deployment.

## Library

```sh
go get github.com/ebuckley/overpass-go@main
```

Import `github.com/ebuckley/overpass-go/engine` for `RunQL`, `RunXML`,
`PrepareQL`, and `PrepareXML`. The `store` package provides the storage
interfaces, and `store/boltstore` provides persistent storage. The root of
the module provides the embedded changelog. Import the package you need for
query execution or storage.

The library and commands use the same AGPL-3.0-or-later license.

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

## Explore the database

Open [Overpass Explorer](http://127.0.0.1:8080/) after starting the server.
The UI is embedded in the binary. The blue results come from your local
database. The browser loads visible background tiles directly from
OpenStreetMap and reuses cached tiles as you navigate. The tile service
receives the viewed tile coordinates and page origin. Query text and
results stay on your server and browser.

Use **+** to start a query. Use the **⋯** menu to rename, duplicate or close
the active tab. Closing a tab removes it from browser storage. With a
tab focused, use the arrow keys to switch tabs. The browser saves tab names,
query text and the active tab in local storage, separately for OpenStreetMap
and Overture. Switching tabs brings
back the last results and map position until you reload the page. After a
reload, select **Run query** to get results again. Opening a shared link
runs the linked query and keeps your other tabs.

- For offline use, pass `-tiles local` to `overpass-server`. This also disables
  all external tile requests. The local background uses up to 5,000 ways from
  the current database at street zoom levels. It is also the fallback when all
  visible tiles fail to load.
- For another OSM-compatible tile host use `-tiles https://tiles.example.org`.
  The browser appends `/{z}/{x}/{y}.png`. Before deploying publicly, review
  the [OpenStreetMap tile usage policy](https://operations.osmfoundation.org/policies/tiles/)
  and choose a provider suitable for the expected traffic and attribution.

Open **Query** to edit Overpass QL or choose **Examples**. Press Ctrl/⌘ + Enter
to run the query and return to the last result view. Switch between **Map**,
**Table** and **JSON** to review the results. Select a map feature, list item
or any cell in a table row to inspect all tags, attributes, nodes and members.
Following a member runs a separate query. Use Back in the browser to return.
The list filters also apply to the map and table. JSON and the download retain
the complete response. The examples target Christchurch, New Zealand. The editor shows the loaded
source and offers different examples for OpenStreetMap and Overture. To run
both, start a second server with a different `-listen` address and `-data` path.
Keep the server address in shared links so the query uses the right extract.

### Query the visible map

The opening example uses `{{bbox}}` in the query editor. **Map bounds** shows
the current coordinates and can insert the placeholder at the cursor.
For OpenStreetMap cafés, try this query.

```overpass
[out:json];
node({{bbox}})->.a;
node.a["amenity"="cafe"];
out geom 100;
```

The second line collects visible nodes. The third filters their tags. On an
Overture import use `node.a["overture:taxonomy"="coffee_shop"];` instead.
For cycleways containing a visible node use `way(bn.a)[highway=cycleway];`.
Ways and relation members can extend outside the box. The output limit caps
the number of records returned, so zoom in for more detail.

With **Search as map moves** enabled, the explorer refreshes after a pause
in panning or zooming. It pauses automatic searches while you edit and for
large areas. Turn the option off to run only on demand. A literal box or
radius stays fixed. The explorer expands the placeholder before calling
`/api/interpreter`. For direct API calls supply numeric coordinates in
south, west, north, east order, for example
`node(-43.54,172.62,-43.52,172.65)->.a;`.

### Links for agents

Read [the agent guide](http://127.0.0.1:8080/llms.txt) on the running server.
For example, to give someone an interactive map of a way and its nodes:

```python
from urllib.parse import urlencode

params = {
    "q": "[out:json];way(4830781);(._;>;);out geom;",
    "select": "way/4830781",
}
print("http://127.0.0.1:8080/?" + urlencode(params))
```

Use a server address the recipient can reach. Links default to the map and
results list. Optional parameters include `view=table`, `view=json`,
`map=latitude,longitude,zoom`, `type=node` and `filter=text`.
For viewport queries include `{{bbox}}` in `q` and supply `map` to set the
initial view. Use `live=0` for manual refresh. **Copy link** also captures
the last executed rectangle in `bbox` so another screen can reproduce the
same query, along with the current selection.
Links contain the query in plain text and rerun it against the loaded database.
Keep queries bounded and use IDs from that extract.

## Query Overture Places

Use the Overture Maps CLI to download Places as GeoJSONSeq. Import the extract
into its own database and run Overpass QL against it.
[Overture Maps CLI documentation](https://docs.overturemaps.org/getting-data/overturemaps-py/)

```sh
overturemaps download --bbox=172.60,-43.56,172.67,-43.51 \
  --type=place -f geojsonseq -o christchurch-places.geojsonseq
go run ./cmd/overpass -data-format overture-places \
  -data christchurch-places.geojsonseq -index christchurch-places.db
go run ./cmd/overpass -data christchurch-places.db \
  '[out:json];node(around:1000,-43.5320,172.6362)["overture:taxonomy"="coffee_shop"];out;'
```

You can also pass `christchurch-places.db` to `overpass-server` and run the same
query through `/api/interpreter`. Each place is a node. Its numeric ID is local
to the import. Use `overture:id` to identify the feature across imports. The
other tags are `name`, `overture:taxonomy` (the primary category),
`overture:basic_category`, and `overture:operating_status`, when present.
This import covers the Places theme and uses Overture categories in queries.
Follow Overture's attribution requirements when sharing the data or a map built
from it. [Overture attribution and licensing](https://docs.overturemaps.org/attribution/)

## Build the New Zealand Overture database

The Go `overpass` binary downloads GeoParquet directly from Overture and
indexes all 15 feature types across six themes. It selects features intersecting
New Zealand's land or territorial waters on either side of the antimeridian
and keeps their complete geometries. The host needs no Python, DuckDB, or Go
installation when using a prebuilt binary.

```sh
overpass -data-format overture-nz -index data.db -index-temp . -v
overpass-server -data data.db
```

The default release is `latest` from the Overture catalog. Pin the release and
keep the GeoJSON sequences for offline rebuilds with the following command.
This example also imports bus routes from an existing Geofabrik NZ database.

```sh
overpass -data-format overture-nz -overture-release 2026-11-18.0 \
  -data dist/overture-nz -bus-routes-from nz.osm.pbf.v4.db \
  -index data.db -index-temp . -v
```

With `-data DIR`, use a dedicated cache. Completed files in `DIR/<release>/`
are trusted and reused. Without it, downloads resume under `data.db.overture/<release>/`
and the command removes the sequences after successful publication. The indexer
atomically replaces the database after the build succeeds. Rerunning the same
release skips the build unless bus route inclusion changes or the route database
has a newer modification time. Use a fresh output path to force a rebuild.
To index retained files directly, use `-data-format overture -data DIR/<release>`
and specify the same `-overture-release` and optional bus database.

### Schedule updates on Linux

For the systemd host with user and group `overpass`, build for its architecture
and copy the two files to the host. For example, from the repository root
for the ARM64 instance, with `host=ubuntu@INSTANCE_IP` set in your shell, run

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o bin/overpass ./cmd/overpass
scp bin/overpass scripts/update-overture-nz.sh "$host:"
ssh "$host" 'sudo install -m 0755 overpass update-overture-nz.sh /usr/local/bin/'
```

Run `sudo /usr/local/bin/update-overture-nz.sh` once on the host and add this
daily check to root's crontab with `sudo crontab -e`.

```cron
17 3 * * * /usr/local/bin/update-overture-nz.sh
```

The wrapper uses `flock` to prevent overlapping jobs. It sets read permissions
on `/var/lib/overpass/data.db` and restarts `overpass-server` on first use
and after replacement. It retries failed restarts on the next run. For bus
routes, append `-bus-routes-from /var/lib/overpass/osm.db` to both invocations.
Keep that source separate from the served database. Allow space for both
databases during replacement (about 22 GiB each in November 2026), roughly
10 GiB of sequences, index sort files and any separate OSM source.

### Query the NZ database

- Roads are Overture segments. Query `way["overture:type"="segment"][highway]`
  with a spatial filter and `out geom;`.
- Building outlines are closed ways or multipolygon relations. Query
  `wr["overture:type"="building"]` with a spatial filter and `out geom;`.
- `rel[route=bus]["source:dataset"="osm"]` selects bus route relations from the
  OSM snapshot. Their member ways, stops, and other dependencies keep their
  OSM IDs. `out geom;` includes the route geometry. Omit `-bus-routes-from`
  for an Overture-only database.

Overture features keep their source IDs in `overture:id`. Their numeric
Overpass IDs are local to the import. Source properties are available as
`overture:*` tags, with structured values encoded as JSON. Transportation
connectors are imported as points and segment connector references remain in
the segment's Overture properties. Overpass way references describe segment
geometry. OSM bus routes use their own OSM member ways.
[Overture transportation model](https://docs.overturemaps.org/guides/transportation/segments-and-connectors/)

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

For a quick check while iterating, run the geometry tests from the repository root.

```sh
go test ./geometry
```

Replace `./geometry` with the relative path to the package you're working on.
This checks only that package and does not replace full CI.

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

GitHub Actions calls this same script on pull requests, pushes to `main`,
and version tag pushes. It saves `.ci/` logs even when a check fails. After
CI passes, it builds all release platforms, including on pull requests.

## Releases

Maintain [CHANGELOG.md](CHANGELOG.md) with each user-visible change. Add
entries to the newest unreleased version section in the same change as the
implementation. Before tagging a stable release, replace `Unreleased` in
that version's heading with its release date. Start a new unreleased version
section for subsequent changes and keep previous entries.

The server embeds this file at build time and renders it at `/changelog`.
Every release includes the same Markdown file in its source and binary
archives, as a separate download, and in the GitHub release notes alongside
the automatically generated notes. Deploy the new server binary to update
the website.

Each successful push or merge to `main` creates a tag and GitHub prerelease
named `v0.0.0-main.<commit-timestamp>.<run-number>`. These builds do not replace
the latest stable release. To publish a stable release, push a version tag:

```sh
git tag -a v0.1.0 -m 'Release v0.1.0'
git push origin v0.1.0
```

Tag the intended commit only after its changes are ready to release. Tags
must use `vMAJOR.MINOR.PATCH`, with an optional prerelease suffix. Keep major
versions below v2 until the module path is updated for Go's major-version
rules. A tag with a suffix publishes a prerelease.

Publishing runs only for pushes in `ebuckley/overpass-go`, after CI and all
builds pass. It uses the built-in GitHub token with `contents: write` in the
publish job. No personal access token is needed. Reruns leave existing
releases unchanged. A manual workflow run builds artifacts without publishing.

To build the same archives locally without publishing:

```sh
bash scripts/release.sh v0.1.0
```

This requires Bash, Go, Git, tar, and zip, plus `sha256sum` or `shasum`.
The output directory (`dist/v0.1.0` by default, or the second argument) must
not exist. Local builds include non-ignored working-tree changes. Each release
includes SHA-256 checksums, license notices, and a source archive with vendored
Go dependencies and the build scripts. The binaries use `CGO_ENABLED=0`.

## License and attribution

Copyright 2026 overpass-go contributors. Licensed under the
[GNU Affero General Public License, version 3 or later](LICENSE)
(`AGPL-3.0-or-later`).

This project is a Go rewrite based on the
[original Overpass API](https://github.com/drolbr/Overpass-API), by Roland
Olbricht and contributors. See [NOTICE](NOTICE) for attribution. This is an
independent project, not an official release of the original Overpass API.
