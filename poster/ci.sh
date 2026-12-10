#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${REGISTRY_PASSWORD:-}" ]]; then
  printf 'REGISTRY_PASSWORD must be set in the environment.\n' >&2
  exit 1
fi

if [[ -z "${GITHUB_TOKEN:-}" ]]; then
  printf 'GITHUB_TOKEN must be set with read access to github.com/lpspriv/go-auth.\n' >&2
  exit 1
fi

script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(git -C "$script_dir/.." rev-parse --show-toplevel)"
build_context="$repo_root/poster"
chart_values_file="$repo_root/chart/values.yaml"
chart_file="$repo_root/chart/Chart.yaml"
image_repository="registry.lpspriv.com:5000"
image_name="${image_repository}/poster-api"
commit_sha="$(git -C "$repo_root" rev-parse HEAD)"

dirty_context="$(
  git -C "$repo_root" status --porcelain --untracked-files=all -- poster |
    awk '$NF != "poster/ci.sh"'
)"
if [[ -n "$dirty_context" ]]; then
  printf 'Commit all Poster image source changes before publishing:\n%s\n' "$dirty_context" >&2
  exit 1
fi

if ! command -v docker >/dev/null 2>&1 || ! docker buildx version >/dev/null 2>&1; then
  printf 'Docker with Buildx is required to build and publish the Poster image.\n' >&2
  exit 1
fi

if ! docker info >/dev/null 2>&1; then
  printf 'Docker is not running or the current user cannot access it.\n' >&2
  exit 1
fi

if ! printf '%s' "$REGISTRY_PASSWORD" |
  docker login registry.lpspriv.com:5000 \
    --username lps-publisher \
    --password-stdin; then
  printf 'Registry login failed. Check the lps-publisher credentials.\n' >&2
  exit 1
fi

repo_matches="$(grep -Ec "^[[:space:]]*repository:[[:space:]]*${image_repository//./\\.}[[:space:]]*$" "$chart_values_file" || true)"
tag_matches="$(grep -Ec '^[[:space:]]*tag:[[:space:]]*"[^"]+"[[:space:]]*$' "$chart_values_file" || true)"
chart_version_matches="$(grep -Ec '^version: [0-9]+\.[0-9]+\.[0-9]+$' "$chart_file" || true)"
chart_version="$(sed -nE 's/^version: ([0-9]+\.[0-9]+\.[0-9]+)$/\1/p' "$chart_file")"
if [[ "$repo_matches" != "1" || "$tag_matches" != "1" || "$chart_version_matches" != "1" ]]; then
  printf 'Expected one %s repository and quoted image tag in %s, and one semantic version in %s.\n' \
    "$image_repository" "$chart_values_file" "$chart_file" >&2
  exit 1
fi

IFS='.' read -r chart_major chart_minor chart_patch <<< "$chart_version"
next_chart_version="${chart_major}.${chart_minor}.$((chart_patch + 1))"

image_reference="${image_name}:${commit_sha}"
printf 'Building and pushing %s for linux/amd64...\n' "$image_reference"
docker buildx build \
  --platform linux/amd64 \
  --secret id=github_token,env=GITHUB_TOKEN \
  --tag "$image_reference" \
  --push \
  "$build_context"

printf 'Published %s\n' "$image_reference"

tmp_values_file="$(mktemp "${chart_values_file}.XXXXXX")"
tmp_chart_file="$(mktemp "${chart_file}.XXXXXX")"
trap 'rm -f "$tmp_values_file" "$tmp_chart_file"' EXIT
sed -E \
  -e "s#^([[:space:]]*repository:)[[:space:]]*[^[:space:]]+[[:space:]]*\$#\\1 ${image_repository}#" \
  -e "s#^([[:space:]]*tag:[[:space:]]*\")[^\"]+(\"[[:space:]]*)\$#\\1${commit_sha}\\2#" \
  "$chart_values_file" > "$tmp_values_file"
sed -E "s/^version: ${chart_version}\$/version: ${next_chart_version}/" \
  "$chart_file" > "$tmp_chart_file"
chmod --reference="$chart_values_file" "$tmp_values_file" 2>/dev/null || chmod 0644 "$tmp_values_file"
chmod --reference="$chart_file" "$tmp_chart_file" 2>/dev/null || chmod 0644 "$tmp_chart_file"
mv "$tmp_values_file" "$chart_values_file"
mv "$tmp_chart_file" "$chart_file"
trap - EXIT

printf 'Updated %s to use image.repository=%s and image.tag=%s\n' \
  "$chart_values_file" "$image_repository" "$commit_sha"
printf 'Bumped %s from %s to %s\n' "$chart_file" "$chart_version" "$next_chart_version"
printf 'Commit and push these chart changes; Flux will deploy the image from the Poster HelmRelease.\n'
