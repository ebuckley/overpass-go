#!/usr/bin/env python3
"""Download a release of all Overture feature types intersecting New Zealand."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from tempfile import NamedTemporaryFile

import orjson
import overturemaps.core
import shapely


THEMES = {
    "addresses": ("address",),
    "base": ("bathymetry", "infrastructure", "land", "land_cover", "land_use", "water"),
    "buildings": ("building", "building_part"),
    "divisions": ("division", "division_area", "division_boundary"),
    "places": ("place",),
    "transportation": ("segment", "connector"),
}


def batches(feature_type, bbox, release):
    return overturemaps.core.record_batch_reader(
        feature_type, bbox=bbox, release=release, connect_timeout=20, request_timeout=90
    )


def country_geometry(release):
    # Both the land and maritime country areas intersect central Christchurch.
    probe = (172.62, -43.55, 172.66, -43.51)
    areas = []
    for batch in batches("division_area", probe, release):
        for row in batch.select(["country", "subtype", "geometry"]).to_pylist():
            if row["country"] == "NZ" and row["subtype"] == "country":
                areas.append(shapely.from_wkb(row["geometry"]))
    if not areas:
        raise RuntimeError(f"Overture {release} has no New Zealand country area")
    country = shapely.union_all(areas)
    shapely.prepare(country)
    return country


def download_bounds(country):
    # Separate the two sides of the antimeridian to avoid a near-global scan.
    for west, east in [(0, 180), (-180, 0)]:
        half = shapely.intersection(country, shapely.box(west, -90, east, 90))
        if not shapely.is_empty(half):
            yield tuple(half.bounds)


def download(theme, feature_type, country, bounds, release, directory):
    path = directory / f"{feature_type}.geojsonseq"
    if path.exists():
        print(f"{feature_type}: already downloaded", flush=True)
        return
    with NamedTemporaryFile(dir=directory, prefix=f".{feature_type}-", suffix=".partial", delete=False) as file:
        staging = Path(file.name)
        try:
            count = write_features(file, theme, feature_type, country, bounds, release)
            file.close()
            staging.replace(path)
        finally:
            staging.unlink(missing_ok=True)
    print(f"{feature_type}: {count:,} features", flush=True)


def write_features(output, theme, feature_type, country, bounds, release):
    first_side_ids = set()
    count = 0
    for side, bbox in enumerate(bounds):
        for batch in batches(feature_type, bbox, release):
            geometries = shapely.from_wkb(batch.column("geometry").to_pylist())
            inside = shapely.intersects(country, geometries)
            rows = batch.drop_columns(["geometry"]).filter(inside).to_pylist()
            for row, geometry in zip(rows, shapely.to_geojson(geometries[inside]), strict=True):
                feature_id = row.pop("id")
                if side and feature_id in first_side_ids:
                    continue
                if not side:
                    first_side_ids.add(feature_id)
                props = {key: value for key, value in row.items() if value is not None}
                props.update(theme=theme, type=feature_type)
                output.write(
                    b'{"type":"Feature","id":' + orjson.dumps(feature_id)
                    + b',"geometry":' + geometry.encode()
                    + b',"properties":' + orjson.dumps(props) + b'}\n'
                )
                count += 1
    return count


def main():
    feature_types = {kind: theme for theme, kinds in THEMES.items() for kind in kinds}
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--release", required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--jobs", type=int, default=4)
    parser.add_argument("--type", choices=feature_types, action="append", dest="types")
    args = parser.parse_args()
    directory = args.output / args.release
    directory.mkdir(parents=True, exist_ok=True)
    country = country_geometry(args.release)
    bounds = list(download_bounds(country))
    kinds = dict.fromkeys(args.types or feature_types)
    with ThreadPoolExecutor(max_workers=args.jobs) as workers:
        for task in [
            workers.submit(download, feature_types[kind], kind, country, bounds, args.release, directory)
            for kind in kinds
        ]:
            task.result()


if __name__ == "__main__":
    main()
