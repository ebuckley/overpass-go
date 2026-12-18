#!/usr/bin/env bash
# Build release archives locally or in GitHub Actions. Does not publish.
set -Eeuo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
version="${1:?usage: bash scripts/release.sh VERSION [OUTPUT_DIRECTORY]}"
if ! [[ "$version" =~ ^v(0|1)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]]; then
    printf 'Invalid release version: %s\n' "$version" >&2
    exit 2
fi
if [[ "$version" == *-* ]]; then
    IFS='.' read -r -a identifiers <<< "${version#*-}"
    for identifier in "${identifiers[@]}"; do
        if [[ "$identifier" =~ ^0[0-9]+$ ]]; then
            printf 'Prerelease numbers must not have leading zeros: %s\n' "$version" >&2
            exit 2
        fi
    done
fi
# Refuse an existing directory so a build cannot mix old and new assets.
output="${2:-$ROOT/dist/$version}"
mkdir -p "$(dirname -- "$output")"
mkdir "$output"
output="$(cd "$output" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT

# Build from a source copy, including local changes but excluding local data.
git ls-files -z --cached --others --exclude-standard |
    while IFS= read -r -d '' file; do
        if [[ -e "$file" || -L "$file" ]]; then
            printf '%s\0' "$file"
        fi
    done | tar --null -T - -cf - | tar -xf - -C "$work"
cd "$work"
cp CHANGELOG.md "$output/"
go mod vendor
mkdir THIRD_PARTY_LICENSES
while IFS= read -r -d '' license; do
    dest="THIRD_PARTY_LICENSES/${license#vendor/}"
    mkdir -p "$(dirname "$dest")"
    cp "$license" "$dest"
done < <(find vendor -type f \( -iname 'license*' -o -iname 'notice*' \) -print0)
tar -czf "$output/overpass-go_${version}_source.tar.gz" .

for platform in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
    os="${platform%/*}"
    arch="${platform#*/}"
    name="overpass-go_${version}_${os}_${arch}"
    package="$work/packages/$name"
    mkdir -p "$package/cmd/overpass-diff"
    cp LICENSE NOTICE README.md CHANGELOG.md "$package/"
    if [[ "$os" == linux ]]; then cp scripts/update-overture-nz.sh "$package/"; fi
    cp -R THIRD_PARTY_LICENSES "$package/"
    cp cmd/overpass-diff/nz-manifest.json "$package/cmd/overpass-diff/"
    suffix=''
    if [[ "$os" == windows ]]; then suffix='.exe'; fi
    for command in overpass overpass-server overpass-diff; do
        printf 'Building %s for %s\n' "$command" "$platform"
        ldflags=()
        if [[ "$command" == overpass-server && -n "${OVERPASS_RELEASE_SOURCE_URL:-}" ]]; then
            ldflags=(-ldflags "-X main.releaseSourceURL=$OVERPASS_RELEASE_SOURCE_URL")
        fi
        CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -mod=vendor -trimpath -buildvcs=false \
            "${ldflags[@]}" -o "$package/$command$suffix" "./cmd/$command"
    done
    if [[ "$os" == windows ]]; then
        (cd "$work/packages" && zip -qr "$output/$name.zip" "$name")
    else
        tar -czf "$output/$name.tar.gz" -C "$work/packages" "$name"
    fi
done
(cd "$output" && if command -v sha256sum >/dev/null; then
    sha256sum ./*.tar.gz ./*.zip ./CHANGELOG.md > checksums.txt
else
    shasum -a 256 ./*.tar.gz ./*.zip ./CHANGELOG.md > checksums.txt
fi)
printf 'Release archives: %s\n' "$output"
