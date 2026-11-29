# Implementation status

Current Phase: execute-ready; Gemini CLI compatibility and sk reconfiguration
Last Landed: GHCR fork releases deployed to server 17, 2026-11-29
Next Target: publish compatibility patch, deploy one service at a time, rebuild sk Gemini accounts and test native calls
Active TODO:
- ACP: accept validated topK with explicit transport limitation; estimated native countTokens.
- CPA: return Gemini totalTokens for Devin count requests.
- Verify sk generation, streaming, tool continuation and Gemini CLI.
- Preserve sk groups and downstream API keys; remove unused external bridge.
Blocked By: none
Last Verified: local ACP HTTP contracts and CPA count regression/build passed, 2026-11-29
