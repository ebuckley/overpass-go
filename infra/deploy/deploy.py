#!/usr/bin/env python3
"""Install successful main releases from the public GitHub repository."""

import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
import time
from urllib.parse import urlencode
from urllib.request import Request, urlopen


REPOSITORY = "ebuckley/overpass-go"
BINARY = Path("/usr/local/bin/overpass-server")
PREVIOUS = BINARY.with_name("overpass-server.previous")
CANDIDATE = BINARY.with_name(".overpass-server.candidate")
STATE_DIR = Path("/var/lib/overpass-deploy")
STATE_FILE = STATE_DIR / "release.json"
SERVICE = "overpass-server.service"
MAIN_TAG = re.compile(r"v0\.0\.0-main\.([0-9]+)\.([0-9]+)")


def fetch(url, timeout=60):
    request = Request(url, headers={"User-Agent": "overpass-go-release-updater"})
    return urlopen(request, timeout=timeout)


def newest_release():
    url = f"https://api.github.com/repos/{REPOSITORY}/releases?per_page=100"
    with fetch(url) as response:
        releases = json.load(response)
    candidates = []
    for release in releases:
        match = MAIN_TAG.fullmatch(release["tag_name"])
        if match and release["prerelease"] and not release["draft"]:
            # The workflow run number increases for each main push.
            candidates.append((int(match[2]), release))
    if not candidates:
        raise RuntimeError("No published main releases found")
    return max(candidates, key=lambda candidate: candidate[0])


def sync_directory(path):
    directory = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(directory)
    finally:
        os.close(directory)


def save_state(run, tag, status):
    staged = STATE_FILE.with_suffix(".tmp")
    with staged.open("w") as stream:
        json.dump({"run": run, "tag": tag, "status": status}, stream)
        stream.write("\n")
        stream.flush()
        os.fsync(stream.fileno())
    os.replace(staged, STATE_FILE)
    sync_directory(STATE_DIR)


def stage_binary(release):
    name = f"overpass-go_{release['tag_name']}_linux_arm64"
    assets = {asset["name"]: asset["browser_download_url"] for asset in release["assets"]}
    archive_name = f"{name}.tar.gz"
    with fetch(assets["checksums.txt"]) as response:
        checksums = {}
        for line in response.read().decode().splitlines():
            digest, filename = line.split(maxsplit=1)
            checksums[filename.removeprefix("./")] = digest
    with tempfile.TemporaryDirectory(dir=STATE_DIR) as temporary:
        archive = Path(temporary) / archive_name
        with fetch(assets[archive_name]) as response, archive.open("wb") as output:
            shutil.copyfileobj(response, output)
        with archive.open("rb") as stream:
            actual = hashlib.file_digest(stream, "sha256").hexdigest()
        if actual != checksums[archive_name]:
            raise RuntimeError(f"Checksum verification failed for {archive_name}")
        with tarfile.open(archive, "r:gz") as package:
            member = package.getmember(f"{name}/overpass-server")
            if not member.isfile():
                raise RuntimeError("Release server binary is not a regular file")
            with package.extractfile(member) as source, CANDIDATE.open("wb") as output:
                shutil.copyfileobj(source, output)
                output.flush()
                os.fsync(output.fileno())
        CANDIDATE.chmod(0o755)
    print(f"Verified SHA-256 and extracted {archive_name}")


def wait_for_health(port, process=None):
    base = f"http://127.0.0.1:{port}"
    query = urlencode({"data": "[out:json];node(id:36129452);out count;"})
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline:
        if process is not None and process.poll() is not None:
            raise RuntimeError(f"Candidate exited with status {process.returncode}")
        try:
            with fetch(base + "/", timeout=3) as response:
                response.read()
            with fetch(f"{base}/api/interpreter?{query}", timeout=5) as response:
                result = json.load(response)
            if (
                result.get("osm3s", {}).get("timestamp_osm_base")
                and not result.get("remark")
                and result.get("elements")
                and result["elements"][0].get("type") == "count"
            ):
                return
        except (OSError, ValueError):
            pass
        time.sleep(1)
    raise RuntimeError(f"Health check failed on port {port}")


def test_candidate():
    # Open the live database read-only as the service user on a second port.
    with subprocess.Popen(
        [
            str(CANDIDATE), "-data", "/var/lib/overpass/data.db",
            "-listen", "127.0.0.1:18080", "-max-query-time", "45s",
            "-max-concurrent", "2", "-max-queued", "4", "-queue-timeout", "5s",
        ],
        user="overpass", group="overpass", extra_groups=[],
    ) as process:
        try:
            wait_for_health(18080, process)
        finally:
            process.terminate()
            try:
                process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()


def restart_server():
    subprocess.run(["systemctl", "restart", SERVICE], check=True, timeout=120)
    wait_for_health(8080)


def restore_previous(state):
    print(f"Restoring the previous binary after {state['tag']}")
    # Keep the backup until the restored service passes its health check.
    CANDIDATE.unlink(missing_ok=True)
    os.link(PREVIOUS, CANDIDATE)
    os.replace(CANDIDATE, BINARY)
    sync_directory(BINARY.parent)
    restart_server()
    save_state(state["run"], state["tag"], "rejected")


def deploy(run, release):
    tag = release["tag_name"]
    try:
        stage_binary(release)
        try:
            test_candidate()
        except Exception:
            save_state(run, tag, "rejected")
            raise

        PREVIOUS.unlink(missing_ok=True)
        os.link(BINARY, PREVIOUS)
        sync_directory(BINARY.parent)
        # Record the recovery state before replacing the live binary.
        save_state(run, tag, "pending")
        try:
            os.replace(CANDIDATE, BINARY)
            sync_directory(BINARY.parent)
            restart_server()
            save_state(run, tag, "deployed")
        except Exception:
            restore_previous({"run": run, "tag": tag})
            raise
        print(f"Deployed {tag}")
    finally:
        CANDIDATE.unlink(missing_ok=True)


def main(initialize):
    if STATE_FILE.exists():
        state = json.loads(STATE_FILE.read_text())
        if state["status"] == "pending":
            restore_previous(state)
            state["status"] = "rejected"
        if initialize:
            print(f"Release updater already initialized at {state['tag']}")
            return
    else:
        if not initialize:
            raise RuntimeError("Initialize the release updater before deploying")
        run, release = newest_release()
        save_state(run, release["tag_name"], "baseline")
        print(f"Initialized at {release['tag_name']}; kept the current server binary")
        return

    run, release = newest_release()
    if run <= state["run"]:
        print(f"No new main release since {state['tag']} ({state['status']})")
        return
    deploy(run, release)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--initialize", action="store_true")
    arguments = parser.parse_args()
    with (STATE_DIR / "lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        main(arguments.initialize)
