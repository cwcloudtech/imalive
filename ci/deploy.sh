#!/usr/bin/env bash
# Upgrade the deployments (ci/upgrades/<branch>.json) to the version just
# delivered: sets imalive_api_version in each infrastructure repository.

cd "$(dirname "$0")/.." || exit 1

export VERSION="$(cat VERSION)"

python3 ./ci/upgrade-version.py
