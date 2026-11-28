# Fork account management and publishing

Status: In Progress

Scope: preserve existing 2ue Devin changes; mirror upstream on main, develop and release from fork-main; provide JSON, refresh-token text and OAuth account onboarding; publish owner-scoped GHCR images with Docker Hub disabled by default. Related repositories: 2ue/ACP-Ant (Gemini native API) and 2ue/Antigravity-Manager.

See [roadmap](roadmap.md) and [implementation status](implementation-status.md).

Acceptance: clean upstream mirror, preserved historical commits, working account persistence and validation, authenticated onboarding, protocol tests, verified published images, no production container replacement. Credentials must never enter commits or images.
