# Disabled upstream workflows

These files are retained for reference but are outside `.github/workflows`
and are therefore not active GitHub Actions workflows.

- `release-artifacts.yaml`: upstream binary, Docker and Helm publishing,
  including upstream GHCR destinations and forced updates to a release branch.
  Do not restore it before adapting and qualifying the RK publication pipeline.
- `rebase-renovate-prs.yaml`: upstream unattended branch updates using a
  write-capable PAT. Do not restore it without explicit review.

The existing RK development GHCR workflow is unchanged. The Nix build workflow
remains a read-only validation job. Release Please is manual and PR-only during
qualification; the repository-level manual disablement is not changed by this
PR. No version tag or release is created by these changes.

RP-09 will handle the changelog and deployment version/image references.
RP-10–RP-12 will qualify and authorize the first independent release.
