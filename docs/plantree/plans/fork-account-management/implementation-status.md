# Implementation status

Current Phase: completed
Last Landed: Gemini compatibility patches released and deployed to server 17; sk Gemini accounts recreated, 2026-11-29
Next Target: ordinary maintenance; exact upstream sampling/tokenization remains unavailable
Active TODO: none
Blocked By: none
Last Verified: native count/generate/SSE across all three services passed via sk. Gemini CLI 0.36.0 read_file tests passed for all three (2 requests, 0 errors, 1 tool success each). Original key values/IDs/group bindings preserved. Evidence: local Desktop/17新镜像部署-2026-11-29/sk-rebuild/ and remote /root/docker-compose/sub2api-kiro/gemini-rebuild-20261129/.
Releases: ACP v1.5.10-2ue.4 (a21b031); CPA v8.1.9-2ue.2 (6955e296).
