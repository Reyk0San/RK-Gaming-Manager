#!/usr/bin/env bash
# Sourced by the stable publisher; only an explicit 404 permits a new tag.
require_absent_tag() {
  local registry="$1" token="$2" tag="$3" status
  status=$(curl --silent --show-error --max-time 30 --output /dev/null --write-out '%{http_code}' \
    -H "Authorization: Bearer $token" \
    -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.docker.distribution.manifest.list.v2+json' \
    "$registry/manifests/$tag") || return 1
  if [[ "$status" != 404 ]]; then
    echo "::error::Tag $tag check returned HTTP $status"
    return 1
  fi
}
