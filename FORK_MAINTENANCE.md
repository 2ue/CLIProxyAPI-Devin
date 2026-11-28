# 2ue fork maintenance

Default branch: `fork-main`. Upstream mirror: `main` -> `upstream/main`.

Release model: tag-only. Use `v<upstream-version>-2ue.<revision>`, after checking remote tags and published artifacts. The image tag preserves this full fork version; the app's embedded version remains the upstream version. No dependency versions are changed for releases.

The `Fork image release` workflow tests the fork and publishes `ghcr.io/2ue/cliproxyapi-devin`. Formal tags publish the version and `latest`; manual dispatch on `fork-main` publishes a SHA and `fork-main`. Default architecture is linux/amd64 (server 17); set `IMAGE_PLATFORMS` to enable additional supported platforms.

Docker Hub is opt-in: set `DOCKERHUB_NAMESPACE`, secrets `DOCKERHUB_USERNAME` / `DOCKERHUB_TOKEN`, then set `ENABLE_DOCKERHUB=true`. Without this explicit opt-in, Docker Hub login and push do not execute.

Inherited upstream publishing workflows are disabled at repository level; this keeps the mirror byte-for-byte upstream without accidentally publishing upstream tags. Only fork-release.yml should publish downstream containers. Never enable upstream publishing workflows in this fork.
