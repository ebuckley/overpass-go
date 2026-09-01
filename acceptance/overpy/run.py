#!/usr/bin/env python3
"""Run the pinned Overpy acceptance cases against a local server."""

import argparse
from importlib.metadata import version

import overpy


EXPECTED_WAY_ID = 3
EXPECTED_WAY_TAGS = {"highway": "service"}
EXPECTED_NODE_IDS = [1, 2]
EXPECTED_NODE_COORDINATES = {
    1: (52.0, 13.0),
    2: (52.1, 13.1),
}
WAY_QUERY = """[out:json][timeout:25][maxsize:1048576];
way["highway"](51.9,12.9,52.2,13.2);
out body;
>;
out skel qt;
"""
NODE_QUERY = """[out:xml];
node(1);
out body;
"""


def check_way_result(result):
    """Check the JSON result that Overpy parsed from the local server."""
    if [way.id for way in result.ways] != [EXPECTED_WAY_ID]:
        raise AssertionError(f"way IDs are {[way.id for way in result.ways]}, want [{EXPECTED_WAY_ID}]")

    way = result.get_way(EXPECTED_WAY_ID)
    if way.tags != EXPECTED_WAY_TAGS:
        raise AssertionError(f"way tags are {way.tags!r}, want {EXPECTED_WAY_TAGS!r}")

    if [node.id for node in way.nodes] != EXPECTED_NODE_IDS:
        raise AssertionError(f"way node IDs are {[node.id for node in way.nodes]}, want {EXPECTED_NODE_IDS}")

    for node in way.nodes:
        expected = EXPECTED_NODE_COORDINATES[node.id]
        actual = (float(node.lat), float(node.lon))
        if actual != expected:
            raise AssertionError(f"node {node.id} coordinates are {actual!r}, want {expected!r}")


def check_node_result(result):
    """Check the XML result that Overpy parsed from the local server."""
    if [node.id for node in result.nodes] != [1]:
        raise AssertionError(f"node IDs are {[node.id for node in result.nodes]}, want [1]")

    node = result.get_node(1)
    if (float(node.lat), float(node.lon)) != EXPECTED_NODE_COORDINATES[1]:
        raise AssertionError(f"node 1 coordinates are {(float(node.lat), float(node.lon))!r}")
    if node.tags != {"name": "node"}:
        raise AssertionError(f"node 1 tags are {node.tags!r}, want {{'name': 'node'}}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--url",
        default="http://127.0.0.1:8080/api/interpreter",
        help="local interpreter URL (default: %(default)s)",
    )
    args = parser.parse_args()

    if version("overpy") != "0.7":
        raise RuntimeError("overpy must be version 0.7; install acceptance/overpy/requirements.txt")

    api = overpy.Overpass(url=args.url)
    check_way_result(api.query(WAY_QUERY))
    check_node_result(api.query(NODE_QUERY))
    print("Overpy 0.7 acceptance passed")


if __name__ == "__main__":
    main()
