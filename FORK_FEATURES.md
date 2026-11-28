# 2ue account onboarding

The preserved Devin SDK, thinking and model-prefix routes remain on fork-main. main mirrors upstream and is not a development branch.

Open /accounts-import.html for the built-in onboarding page, using the same native management secret as /management.html. This page has no independent account, password database or authentication proxy. It supports JSON/TXT file selection, pasted JSON/RT and existing manual OAuth flows.

For Antigravity accounts: POST /v8/management/oauth/import?provider=antigravity with the native management Bearer key. JSON envelope: {"format":"json|text","content":"file contents","proxy_url":"optional"}. text/plain is also accepted for one refresh token per line (blank lines and # comments allowed). JSON accepts refresh_token / refreshToken in objects, arrays and nested exports. The import is limited to 100 accounts and 2 MiB. Each token is validated, identity resolved and stored through the existing v8 credential pipeline. Existing account files are not overwritten. Per-account responses never contain tokens or upstream error bodies.

Other providers retain their native JSON credential upload at POST /v8/management/credentials, and the existing provider-specific manual OAuth routes. The new page offers Antigravity, Devin, Codex and Claude OAuth.

Release authority is the fork release tag. Production containers on server 17 are not replaced by publishing an image.
