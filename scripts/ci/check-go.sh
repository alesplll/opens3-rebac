#!/usr/bin/env bash
set -euo pipefail

module=${1:?Usage: check-go.sh services/<module>}
cd "$module"

# Check tracked Go sources, including files behind build tags.
unformatted=$(git ls-files -z -- '*.go' | xargs -0 -r gofmt -l)
if [[ -n "$unformatted" ]]; then
    printf 'Run gofmt on these files in %s:\n%s\n' "$module" "$unformatted" >&2
    exit 1
fi

go vet ./...
# Minimock emits nil checks followed by testing.T.Fatal, which Staticcheck
# cannot recognize as terminating through its generated tester interface.
checked_packages=$(go list ./... | sed '\|/pkg/mocks$|d')
mapfile -t packages <<< "$checked_packages"
go run honnef.co/go/tools/cmd/staticcheck@2025.1.1 "${packages[@]}"
