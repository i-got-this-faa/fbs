"""Select monorepo CI jobs from changed paths without blocking required checks."""

import os
import subprocess

SCOPES = ("fbs_core", "fbs_web", "fbs_cli", "fbs_landing", "docker")
ALL_SCOPES = set(SCOPES)
COMPONENT_DIRS = {"fbs-core", "fbs-web", "fbs-cli", "fbs-landing"}
WORKFLOW_SCOPES = {
    "ci.yml": ALL_SCOPES,
    "docker-publish.yml": {"docker"},
}


def affected_jobs(paths):
    jobs = set()
    for path in paths:
        parts = path.split("/")
        name = parts[-1]
        is_component_doc = (
            len(parts) == 2
            and parts[0] in COMPONENT_DIRS
            and name in {"README.md", "AGENTS.md"}
        )
        if is_component_doc or (len(parts) == 1 and name.endswith(".md")) or path == "LICENSE":
            continue

        if path.startswith("docs/"):
            if len(parts) == 2 and name.endswith(".md"):
                jobs.add("fbs_landing")
        elif path.startswith(".github/workflows/"):
            jobs.update(WORKFLOW_SCOPES.get(name, ALL_SCOPES))
        elif path.startswith(".github/scripts/"):
            jobs.update(ALL_SCOPES)
        elif path.startswith(".github/") or path.startswith("plan/"):
            continue
        elif path.startswith("fbs-core/"):
            jobs.add("fbs_core")
            if not name.endswith("_test.go") and not path.startswith("fbs-core/compat/"):
                jobs.add("docker")
        elif path.startswith("fbs-web/"):
            jobs.add("fbs_web")
            if not path.startswith("fbs-web/tests/") and not name.endswith((".test.ts", ".spec.ts")):
                jobs.add("docker")
        elif path.startswith("fbs-cli/"):
            jobs.add("fbs_cli")
        elif path.startswith("fbs-landing/"):
            jobs.add("fbs_landing")
        elif path in {"Dockerfile", ".dockerignore"}:
            jobs.add("docker")
        elif path in {"flake.nix", "flake.lock"}:
            jobs.add("fbs_core")
        else:
            # Unknown root files fail open so nothing slips past CI.
            return set(ALL_SCOPES)
    return jobs


def changed_paths(base, head, pull_request=False):
    if not base or not head or set(base) == {"0"}:
        return None
    try:
        comparison = [f"{base}...{head}"] if pull_request else [base, head]
        result = subprocess.run(
            ["git", "diff", "--name-only", "--no-renames", "-z", *comparison, "--"],
            check=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
    except subprocess.CalledProcessError:
        return None
    return result.stdout.decode("utf-8", errors="surrogateescape").split("\0")[:-1]


def main():
    paths = changed_paths(
        os.environ.get("BASE_SHA"),
        os.environ.get("HEAD_SHA"),
        os.environ.get("GITHUB_EVENT_NAME") == "pull_request",
    )
    jobs = set(ALL_SCOPES) if paths is None else affected_jobs(paths)
    outputs = "".join(f"{job}={str(job in jobs).lower()}\n" for job in SCOPES)
    # Keep ARM emulation off unrelated workflows and unknown root files, without
    # changing the existing fail-open behavior of the other CI jobs.
    image_inputs = (p for p in paths or () if p.startswith(("fbs-core/", "fbs-web/"))
                    or p in {"Dockerfile", ".dockerignore", ".github/workflows/ci.yml",
                             ".github/workflows/docker-publish.yml", ".github/scripts/ci_scope.py"})
    arm64 = paths is None or "docker" in affected_jobs(image_inputs)
    outputs += f"docker_arm64={str(arm64).lower()}\n"
    print(outputs, end="")
    github_output = os.environ.get("GITHUB_OUTPUT")
    if github_output:
        with open(github_output, "a", encoding="utf-8") as output:
            output.write(outputs)


if __name__ == "__main__":
    main()
