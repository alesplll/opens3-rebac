"""Select CI jobs from repository-relative names, including both sides of renames."""
import json
import os
import subprocess

GO = {"auth", "users", "metadata", "storage", "gateway"}
SERVICES = GO | {"authz", "quota"}
ALL = SERVICES | {"proto"}
# Direct clients of each versioned wire contract.
CONSUMERS = {
    "auth": {"auth", "gateway"},
    "user": {"users", "auth", "gateway"},
    "authz": {"authz", "gateway"},
    "metadata": {"metadata", "gateway", "authz"},
    "storage": {"storage", "gateway"},
    "quota": {"quota", "gateway"},
}


def select(paths, *, main=False):
    checks, images = set(), set()
    for path in paths:
        if path.startswith(("docs/", "presentation/")) or path.endswith((".md", ".rst")):
            continue
        if main:
            return ALL, SERVICES
        parts = path.split("/")
        if path.startswith("services/") and parts[1] in SERVICES:
            service = parts[1]
            if service in GO and parts[-1] in ("go.mod", "go.sum"):
                # Workspace version selection is shared by all Go modules.
                checks.update(GO)
                images.update(GO)
                continue
            checks.add(service)
            if not (path.endswith("_test.go") or "tests" in parts or
                    path.endswith("/requirements-ci.txt")):
                images.add(service)
        elif path.startswith(("shared/api/", "shared/pkg/go/", "shared/pkg/py/")):
            checks.add("proto")
            contract = parts[2] if parts[1] == "api" else parts[3]
            if contract == "buf.yaml":
                continue
            affected = CONSUMERS.get(contract, SERVICES)
            checks.update(affected)
            images.update(affected)
        elif path.startswith(("go.work", "shared/go.", "shared/pkg/go-kit/")):
            checks.update(GO)
            images.update(GO)
            if path.startswith("go.work"):
                checks.add("proto")
        elif path.startswith("shared/pkg/py_kit/"):
            checks.add("authz")
            images.add("authz")
        elif path.startswith(("shared/pkg/rust-kit/", "Cargo.")):
            checks.add("quota")
            images.add("quota")
        elif path.startswith("e2e/"):
            checks.add("metadata")
            if path.endswith(("go.mod", "go.sum")):
                checks.update(GO)
                images.update(GO)
        elif path.startswith("examples/"):
            checks.add("gateway")
        elif path.startswith("scripts/ci/proto"):
            checks.add("proto")
        elif path == "scripts/ci/check-go.sh":
            checks.update(GO)
        elif path == "scripts/ci/scan-image.sh" or path == ".github/workflows/images-ci.yml":
            images.update(SERVICES)
        elif path.startswith(".github/workflows/") and parts[-1].removesuffix("-ci.yml") in ALL:
            checks.add(parts[-1].removesuffix("-ci.yml"))
        else:
            # A change in orchestration or an unknown path must not silently skip CI.
            return ALL, SERVICES
    return checks, images


def plan():
    base = os.environ.get("BASE")
    if not base or not base.strip("0"):
        return ALL, SERVICES
    # Compare against checkout's merge tree on PRs. --no-renames includes deletions.
    names = subprocess.check_output(
        ["git", "diff", "--name-only", "--no-renames", "-z", base, "HEAD"]
    )
    return select((os.fsdecode(p) for p in names.split(b"\0") if p),
                  main=os.environ["GITHUB_EVENT_NAME"] == "push")


if __name__ == "__main__":
    checks, images = plan()
    print("checks=" + json.dumps(sorted(checks)))
    print("images=" + json.dumps(sorted(images)))
