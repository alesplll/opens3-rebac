#!/usr/bin/env bash
set -euo pipefail

service=${1:?Usage: scan-image.sh <service>}
image="grask-ci/$service:local"

docker build --file "services/$service/Dockerfile" --tag "$image" .
trivy image --image-src docker --scanners vuln --severity CRITICAL --exit-code 1 "$image"
